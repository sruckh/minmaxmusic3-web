package server

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/sruckh/minmaxmusic3-web/internal/store"
)

const pageSize = 20

// maxPage bounds deep paging. The offset reaches SQL, so an unbounded page
// number is a way to make the database walk the whole table on demand.
const maxPage = 10000

// pageParam reads a 1-based page number and clamps it. Anything unparseable,
// zero, negative, or absurd becomes a valid page rather than being trusted —
// a non-numeric value must not silently become an offset of 0 in a way the
// caller can steer.
func pageParam(r *http.Request, key string) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return 1
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 1
	}
	if n > maxPage {
		return maxPage
	}
	return n
}

// songCard is one row as the templates see it. CanEdit is per song because
// the community section mixes other people's songs with the viewer's own.
type songCard struct {
	*store.Song
	CanEdit bool
}

// songSection is one half of the partitioned library.
type songSection struct {
	Kind     string // "personal" | "public" — drives ids and the fragment URL
	Heading  string
	Songs    []songCard
	Page     int
	PrevPage int
	NextPage int
	HasPrev  bool
	HasNext  bool
	Empty    string
	// ShowOwnerColumns is false for the community section, which deliberately
	// renders less about each song than the owner's own view does.
	ShowOwnerColumns bool
}

// Endpoint is the fragment URL this section pages against.
func (sec songSection) Endpoint() string { return "/history/" + sec.Kind }

// personalSection loads the caller's own songs.
//
// It reads the user id from the session rather than passing an Access, so an
// administrator's "My Songs" is their own library and not every song in the
// system. An admin who wants the whole catalogue has the admin dashboard.
func (s *Server) personalSection(r *http.Request, page int) (songSection, error) {
	uc, ok := userFrom(r.Context())
	if !ok {
		// Unreachable behind the middleware; fail closed rather than assume.
		return songSection{}, errors.New("history: no user in context")
	}
	songs, err := s.st.PersonalSongs(uc.UserID, pageSize+1, (page-1)*pageSize)
	if err != nil {
		return songSection{}, err
	}
	sec := newSection("personal", "My Songs", page, songs,
		"No songs in your library yet — describe a sound on the console and press Generate.")
	sec.ShowOwnerColumns = true
	for i := range sec.Songs {
		sec.Songs[i].CanEdit = true // by construction: these are the caller's
	}
	return sec, nil
}

// publicSection loads every shared song, whoever owns it.
func (s *Server) publicSection(r *http.Request, page int) (songSection, error) {
	songs, err := s.st.PublicSongs(pageSize+1, (page-1)*pageSize)
	if err != nil {
		return songSection{}, err
	}
	sec := newSection("public", "Community Songs", page, songs,
		"Nothing has been shared yet. Publish one of your own songs to start the community library.")
	for i := range sec.Songs {
		sec.Songs[i].CanEdit = s.owns(r, sec.Songs[i].Song)
	}
	return sec, nil
}

// newSection trims the lookahead row and fills in the paging state. The query
// asks for one row more than a page so HasNext is exact — no phantom "Older"
// link on a boundary page, and no separate COUNT.
func newSection(kind, heading string, page int, songs []*store.Song, empty string) songSection {
	hasNext := len(songs) > pageSize
	if hasNext {
		songs = songs[:pageSize]
	}
	cards := make([]songCard, len(songs))
	for i, g := range songs {
		cards[i] = songCard{Song: g}
	}
	return songSection{
		Kind: kind, Heading: heading, Songs: cards, Empty: empty,
		Page: page, PrevPage: page - 1, NextPage: page + 1,
		HasPrev: page > 1, HasNext: hasNext,
	}
}

// handleHistory renders both halves of the partitioned library. Each section
// pages independently via its own query parameter, and thereafter via its own
// htmx fragment.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	personal, err := s.personalSection(r, pageParam(r, "mine"))
	if err != nil {
		s.log.Error("history personal", "err", err)
		http.Error(w, "Could not load the library.", http.StatusInternalServerError)
		return
	}
	public, err := s.publicSection(r, pageParam(r, "public"))
	if err != nil {
		s.log.Error("history public", "err", err)
		http.Error(w, "Could not load the library.", http.StatusInternalServerError)
		return
	}
	s.execute(w, "history.html", s.pageData(r, map[string]any{
		"Page": "history", "Personal": personal, "Public": public, "AceEnabled": s.cfg.AceEnabled(),
	}))
}

// handleHistoryPersonal is the htmx fragment for the caller's own songs. It is
// a real route carrying the same authorisation as the page: it is not in the
// public allowlist, so Stage 03's default-deny requires an approved session,
// and the query itself is scoped to the session user.
func (s *Server) handleHistoryPersonal(w http.ResponseWriter, r *http.Request) {
	s.sectionFragment(w, r, s.personalSection, "history personal", "Could not load your songs.")
}

// handleHistoryPublic is the htmx fragment for the community library.
func (s *Server) handleHistoryPublic(w http.ResponseWriter, r *http.Request) {
	s.sectionFragment(w, r, s.publicSection, "history public", "Could not load the community library.")
}

// sectionFragment renders one page of one section, for the fragment routes.
func (s *Server) sectionFragment(w http.ResponseWriter, r *http.Request,
	load func(*http.Request, int) (songSection, error), what, msg string) {
	sec, err := load(r, pageParam(r, "page"))
	if err != nil {
		s.log.Error(what, "err", err)
		http.Error(w, msg, http.StatusInternalServerError)
		return
	}
	s.execute(w, "songs-section.html", sec)
}

// handleSongDetail renders one song with full lyrics + caption + player.
// A store failure is a 500; only a clean miss is a 404.
func (s *Server) handleSongDetail(w http.ResponseWriter, r *http.Request) {
	g, err := s.readableSong(r, r.PathValue("id"))
	if err != nil {
		s.log.Error("song detail", "err", err)
		http.Error(w, "Could not load that song.", http.StatusInternalServerError)
		return
	}
	if g == nil {
		http.NotFound(w, r)
		return
	}
	// CanEdit drives the owner-only controls. It is presentation only — every
	// mutating endpoint re-derives ownership in its own SQL, so hiding a
	// control is never what stops a non-owner.
	canEdit := s.owns(r, g)
	data := map[string]any{"Page": "history", "Song": g, "CanEdit": canEdit}
	// What the score's headers say about the music. Read from the stored score
	// rather than from any column, because the score is the only place these
	// are recorded — and it is what an edit would re-render from, so the two
	// can never disagree. Empty for a MiniMax song, which has no score.
	if g.ScoreABC != "" {
		data["Score"] = scoreMetaOf(g.ScoreABC)
	}
	data["IsAce"] = g.Engine == store.EngineAce
	data["AceEnabled"] = s.cfg.AceEnabled() && s.caller(r).UserID == g.UserID
	if canEdit {
		data["Draft"] = songDraft(g)
	}
	// The inline cover panel speaks YuE2. Flash reuses the Generate workspace.
	data["CanCover"] = g.Engine == store.EngineYue2 && s.cfg.Yue2Enabled()
	s.execute(w, "song.html", s.pageData(r, data))
}

// songDraft reduces a song to the fields the generate form can take back, for
// the "Edit in generator" control. Only the owner may rework a song, so it is
// rendered only for them; the template emits it as JSON.
func songDraft(g *store.Song) map[string]any {
	return map[string]any{
		"engine": g.Engine, "abc": g.ScoreABC, "id": g.ID,
		"title":   g.Title,
		"lyrics":  g.Lyrics,
		"caption": g.Caption,
		"idea":    g.Idea,
		"dur":     int(g.Duration),
		"seed":    g.Seed,
	}
}

// owns reports whether the caller may mutate this song.
func (s *Server) owns(r *http.Request, g *store.Song) bool {
	a := s.caller(r)
	return a.Admin || (a.UserID != "" && a.UserID == g.UserID)
}

// handleToggleSongPublic shares or unshares a song.
//
// Despite the route name it sets an explicit target rather than flipping:
// the caller sends public=1 or public=0. A blind flip makes the outcome depend
// on the order two tabs happen to arrive in, so a user pressing the control
// twice cannot say what state their song ended in. Setting a target is
// idempotent — two clients sharing the same song both succeed and it is
// shared — and the write itself is one ownership-scoped statement.
func (s *Server) handleToggleSongPublic(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Could not read that form.", http.StatusBadRequest)
		return
	}
	public, ok := parseBoolField(r.FormValue("public"))
	if !ok {
		http.Error(w,
			"Send public=1 to share this song or public=0 to make it private.",
			http.StatusBadRequest)
		return
	}

	id := r.PathValue("id")
	g, err := s.st.SetSongPublic(id, public, s.caller(r))
	if err != nil {
		s.log.Error("toggle public", "id", id, "err", err)
		http.Error(w, "Could not update sharing.", http.StatusInternalServerError)
		return
	}
	// No such song, or not this caller's: answer exactly as for a song that
	// does not exist, so the endpoint cannot confirm an id belongs to someone.
	if g == nil {
		http.NotFound(w, r)
		return
	}
	s.log.Info("song sharing changed", "id", g.ID, "public", g.IsPublic)

	if isHTMX(r) {
		s.execute(w, "share-toggle.html", map[string]any{"Song": g, "CanEdit": true})
		return
	}
	http.Redirect(w, r, "/songs/"+g.ID, http.StatusSeeOther)
}

// parseBoolField reads an explicit boolean form value. An absent or unreadable
// value is rejected rather than guessed at.
func parseBoolField(v string) (value, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes":
		return true, true
	case "0", "false", "off", "no":
		return false, true
	}
	return false, false
}

// handleDeleteSong removes a song and its audio file on disk, returning 200 for HTMX row removal.
func (s *Server) handleDeleteSong(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, err := s.st.DeleteSong(id, s.caller(r))
	if err != nil {
		s.log.Error("delete song", "id", id, "err", err)
		http.Error(w, "Could not delete that song.", http.StatusInternalServerError)
		return
	}
	if g == nil {
		// Stale and forbidden IDs remain identical 404s. Refresh the browser's
		// library rather than leaving a stale detail page or Delete button.
		s.log.Warn("delete song unavailable", "id", id, "user_id", s.caller(r).UserID)
		if isHTMX(r) {
			w.Header().Set("HX-Redirect", "/history")
		}
		http.NotFound(w, r)
		return
	}
	for _, path := range []string{g.AudioPath, g.MasterPath, g.MetadataPath} {
		if path == "" {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			s.log.Warn("delete song file", "path", path, "err", err)
		}
	}
	answerDelete(w, r)
}

// answerDelete says where the browser goes once a song is gone. An htmx
// delete from a list refreshes both partitions, while one from the song's own
// page must leave it, since that page now 404s. A plain browser always lands on
// the library.
func answerDelete(w http.ResponseWriter, r *http.Request) {
	// Only a path on this site: the same check as the post-login redirect, so
	// a crafted link cannot turn a delete into a hop to somebody else's page.
	target := safeNext(r.URL.Query().Get("redirect"))
	if !isHTMX(r) {
		http.Redirect(w, r, cmp.Or(target, "/history"), http.StatusSeeOther)
		return
	}
	if target == "" && strings.Contains(r.Header.Get("HX-Current-URL"), "/songs/") {
		target = "/history"
	}
	if target != "" {
		w.Header().Set("HX-Redirect", target)
	} else {
		// A shared song appears in both sections. Removing only the clicked
		// row leaves its other Delete button stale; reload both and their counts.
		w.Header().Set("HX-Refresh", "true")
	}
	w.WriteHeader(http.StatusOK)
}

// handleUpdateSongTitle updates the title of a song.
func (s *Server) handleUpdateSongTitle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		http.Error(w, "Title cannot be empty.", http.StatusBadRequest)
		return
	}
	if len(title) > 100 {
		title = title[:100]
	}
	if err := s.st.UpdateSongTitle(id, title, s.caller(r)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		s.log.Error("update song title", "id", id, "err", err)
		http.Error(w, "Could not update title.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, title)
}
