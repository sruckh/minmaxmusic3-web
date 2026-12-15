package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	notation "github.com/sruckh/minmaxmusic3-web/internal/abc"
	"github.com/sruckh/minmaxmusic3-web/internal/llm"
	"github.com/sruckh/minmaxmusic3-web/internal/store"
	"github.com/sruckh/minmaxmusic3-web/internal/worker"
)

// Blueprint §3.8 abuse limits.
const (
	genLimitPerHour   = 6
	assistLimitPerDay = 20
)

func (s *Server) registerFeatures(rt *router) {
	s.genLimiter = newLimiter(genLimitPerHour, time.Hour)
	s.assistLimiter = newLimiter(assistLimitPerDay, 24*time.Hour)
	s.lyricsLimiter = newLimiter(20, 24*time.Hour)
	rt.handleFunc("POST /lyrics/lookup", s.handleLyricsLookup)

	rt.handleFunc("POST /assistant", s.handleAssistant)
	rt.handleFunc("POST /assistant/style", s.handleStyleAssistant)
	rt.handleFunc("POST /jobs", s.handleCreateJob)
	rt.handleFunc("GET /songs/{id}/file/{format}", s.aceDownload)
	if s.cfg.AceEnabled() {
		rt.handleFunc("POST /flash/score", s.aceScore)
		rt.handleFunc("GET /flash/active", s.aceJobs)
		rt.handleFunc("GET /flash/jobs/{id}", s.aceJob)
		rt.handleFunc("POST /flash/jobs/{id}", s.aceJob)
	}
	rt.handleFunc("GET /jobs/{id}", s.handleJobFragment)
	rt.handleFunc("GET /audio/{id}", s.handleAudio)
	rt.handleFunc("GET /history", s.handleHistory)
	rt.handleFunc("GET /history/personal", s.handleHistoryPersonal)
	rt.handleFunc("GET /history/public", s.handleHistoryPublic)
	rt.handleFunc("GET /songs/{id}", s.handleSongDetail)
	rt.handleFunc("DELETE /songs/{id}", s.handleDeleteSong)
	rt.handleFunc("POST /songs/{id}/title", s.handleUpdateSongTitle)
	rt.handleFunc("POST /songs/{id}/toggle-public", s.handleToggleSongPublic)
	// Editing spends GPU time, so it is rate-limited with generation — but it
	// is its own route rather than a `mode` on POST /jobs, because the source
	// song is what the score and the defaults come from, and a form post that
	// can silently become an edit is a form post that can edit the wrong song.
	rt.handleFunc("POST /songs/{id}/edit", s.handleEditSong)
	// The public half of the cover flow. Public because the RunPod worker has
	// no session; the path token is the entire authorisation. See cover.go.
	rt.handleFunc("GET /signed/{token}", s.handleSignedSource)
	rt.handleFunc("POST /songs/{id}/cover", s.handleCoverSong)
}

// handleAssistant proxies the LLM and returns the parsed draft as JSON for
// the Alpine panel to prefill the form (never auto-submit).
func (s *Server) handleAssistant(w http.ResponseWriter, r *http.Request) {
	if !s.genAllowed(w, r, s.assistLimiter, "assistant") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), llm.CallTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	if !parseAssistantForm(w, r) {
		return
	}
	idea := strings.TrimSpace(r.FormValue("idea"))
	var draft *llm.Draft
	var err error
	switch r.FormValue("action") {
	case "fit_cover":
		if s.engineOf(r) == store.EngineMiniMax || r.FormValue("mode") != "cover" || r.FormValue("reference_confirmed") != "1" {
			writeAssistantError(w, http.StatusBadRequest, "assistant-cover-reference")
			return
		}
		draft, err = s.llm.FitCover(r.Context(), llm.CoverRequest{
			Idea: idea, Lyrics: r.FormValue("lyrics"),
			Reference: r.FormValue("reference_lyrics"), Style: r.FormValue("style"),
		})
	case "":
		if idea == "" {
			writeAssistantError(w, http.StatusBadRequest, "empty-idea")
			return
		}
		// Legacy drafting keeps the selected engine's prompt and reply format.
		draft, err = s.llm.Draft(r.Context(), idea, s.engineOf(r))
	default:
		writeAssistantError(w, http.StatusBadRequest, "assistant-bad-form")
		return
	}
	if err != nil {
		s.log.Warn("assistant", "engine", s.engineOf(r), "input_bytes", len(idea), "err", err)
		s.assistantError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

// handleStyleAssistant rewrites a style and nothing else, for the "Rewrite with
// AI" helper under every style box. It answers with the new style as JSON; the
// page puts it in the box and keeps the old one for Undo, and nothing is
// submitted. It shares the assistant's daily limit, being the same model.
//
// The engine picks the editor: YuE2's returns one line, MiniMax's a
// three-heading caption, each checked before it is returned. The song-page
// panels send "yue2"; the generate form sends its selected engine.
func (s *Server) handleStyleAssistant(w http.ResponseWriter, r *http.Request) {
	if !s.genAllowed(w, r, s.assistLimiter, "assistant") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), llm.CallTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	if !parseAssistantForm(w, r) {
		return
	}
	change := strings.TrimSpace(r.FormValue("change"))
	if change == "" {
		writeAssistantError(w, http.StatusBadRequest, "empty-change")
		return
	}
	style, err := s.llm.RewriteStyle(r.Context(), s.engineOf(r), llm.StyleRequest{
		Style:  r.FormValue("style"),
		Change: change,
		Lyrics: r.FormValue("lyrics"),
	})
	if err != nil {
		s.log.Warn("style assistant", "engine", s.engineOf(r), "lyrics_bytes", len(r.FormValue("lyrics")), "err", err)
		s.assistantError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"style": style})
}

func (s *Server) assistantError(w http.ResponseWriter, err error) {
	code, key := http.StatusBadGateway, "assistant-unparseable"
	switch {
	case errors.Is(err, llm.ErrCoverContext):
		code, key = http.StatusBadRequest, "assistant-cover-reference"
	case errors.Is(err, llm.ErrInputLimit):
		code, key = http.StatusRequestEntityTooLarge, "assistant-input-limit"
	case errors.Is(err, llm.ErrOutputLimit):
		key = "assistant-output-limit"
	case errors.Is(err, llm.ErrRefused):
		code, key = http.StatusUnprocessableEntity, "assistant-refused"
	case errors.Is(err, llm.ErrRateLimited):
		code, key = http.StatusTooManyRequests, "assistant-rate-limited"
		w.Header().Set("Retry-After", "60")
	case errors.Is(err, llm.ErrTimeout):
		code, key = http.StatusGatewayTimeout, "assistant-timeout"
	case errors.Is(err, llm.ErrUnavailable), errors.Is(err, llm.ErrNoConfig):
		code, key = http.StatusServiceUnavailable, "assistant-unavailable"
	}
	writeAssistantError(w, code, key)
}

func writeAssistantError(w http.ResponseWriter, code int, key string) {
	writeJSON(w, code, map[string]any{"error": key, "max_input_bytes": llm.MaxInputBytes})
}

func parseAssistantForm(w http.ResponseWriter, r *http.Request) bool {
	// Enough for percent-encoded full-song text, but not an unbounded body.
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	if err := r.ParseForm(); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			writeAssistantError(w, http.StatusRequestEntityTooLarge, "assistant-input-limit")
		} else {
			writeAssistantError(w, http.StatusBadRequest, "assistant-bad-form")
		}
		return false
	}
	return true
}

type jobForm struct {
	Lyrics   string
	Caption  string
	Title    string
	Idea     string
	Duration float64
	Seed     *int64
	// Engine is which model runs the song. The zero value is the original
	// engine, so a submission from a page older than the selector still works.
	Engine string
	// Cot is YuE2's planning depth. Empty means the engine's own default.
	Cot string
	// Instrumental is the user asking for no vocals.
	Instrumental bool
}

// There are deliberately no Key, Meter or Tempo controls here.
//
// They look like inputs and are not: YuE2's protocol has seven fields and none
// of them is one of these, and folding them into the style string does not work
// either. Measured — six jobs, three seeds per group, same lyrics:
//
//	control   tempo [71, 72, 75]   keys {Eb, Bb}   meters {4/4}
//	tempo90   tempo [71, 72, 85]   keys {Eb, Bb}   meters {4/4}
//
// Two of the three seeds returned identical tempos with and without the hint,
// and key and meter were ignored outright. The spread on the third was matched
// by the control's own spread. Three controls that accept input, return a song,
// and do nothing are worse than no controls, because a user would trust them.
//
// Evidence and the decision: the brain's "Key, Meter and Tempo — not inputs,
// and the prompt hint does nothing". Read it before proposing them again.

// ScoreMeta is what a score's headers say about the music. Every field is a
// string because all of them are optional: a MiniMax song has no score at all,
// and a partial one would still be worth showing.
type ScoreMeta struct {
	Key   string
	Meter string
	Tempo string
}

// Any reports whether there is anything worth rendering.
func (m ScoreMeta) Any() bool { return m.Key != "" || m.Meter != "" || m.Tempo != "" }

// BPM is the tempo as a number, 0 when it is not a plain integer. It is what
// goes into the edit panel's script: Tempo is text from the score, and text in
// a script expression runs as code.
func (m ScoreMeta) BPM() int {
	n, err := strconv.Atoi(m.Tempo)
	if err != nil {
		return 0
	}
	return n
}

// maxKeyShift bounds the edit panel's key picker: six semitones either way
// reaches every key, and the direction matters because it decides whether the
// melody is sung higher or lower.
const maxKeyShift = 6

// KeyOption is one entry in the edit panel's key picker: the key a song lands
// in and how far the melody moves to get there.
type KeyOption struct {
	Shift int
	Label string
}

// KeyOptions lists the keys this song can be moved to, highest first, with
// the current key in the middle. Empty when the score's key is not one the
// transposer can move — the panel then shows the key without a picker.
func (m ScoreMeta) KeyOptions() []KeyOption {
	if _, err := notation.TransposeKey(m.Key, 1); err != nil {
		return nil
	}
	var opts []KeyOption
	for n := maxKeyShift; n >= -maxKeyShift; n-- {
		name := m.Key
		if n != 0 {
			name, _ = notation.TransposeKey(m.Key, n)
		}
		opts = append(opts, KeyOption{Shift: n, Label: keyName(name) + " — " + shiftWords(n)})
	}
	return opts
}

// keyName spells a score key for people: "D#m" is "D♯ minor".
func keyName(k string) string {
	mode := " major"
	if strings.HasSuffix(k, "m") {
		k, mode = k[:len(k)-1], " minor"
	}
	return strings.NewReplacer("#", "♯", "b", "♭").Replace(k) + mode
}

func shiftWords(n int) string {
	switch {
	case n == 0:
		return "as it is"
	case n == 1:
		return "1 semitone up"
	case n == -1:
		return "1 semitone down"
	case n > 0:
		return fmt.Sprintf("%d semitones up", n)
	default:
		return fmt.Sprintf("%d semitones down", -n)
	}
}

// scoreMetaOf reads the properties the ABC headers carry, for display.
//
// Display only, and that is the whole point: key, meter and tempo are things the
// model *decides* when it writes a score, not things a caller sets. Putting them
// in the style string does not control them (see the note on jobForm), and there
// is no request field for them. So the only honest place to show them is here —
// read back out of the score that was actually produced, the same way the
// authors' own demo does it.
func scoreMetaOf(abc string) ScoreMeta {
	var m ScoreMeta
	for _, line := range strings.Split(abc, "\n") {
		// Comment ("%") and voice ("V:") lines need no skipping: once trimmed,
		// neither can start with a header this reads.
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "K:"):
			firstHeader(&m.Key, line[2:])
		case strings.HasPrefix(line, "M:"):
			firstHeader(&m.Meter, line[2:])
		case strings.HasPrefix(line, "Q:"):
			// Q:1/4=145 — the beat note and the value, of which only the value
			// is worth showing. With no "=" the value is "", which firstHeader
			// leaves unset, so a later Q: can still supply it.
			_, v, _ := strings.Cut(line, "=")
			firstHeader(&m.Tempo, v)
		}
	}
	return m
}

// firstHeader sets a header field unless an earlier line already did. The
// header comes before the music, so a later "K:", "M:" or "Q:" is a change
// inside the tune rather than what the song is in — the same rule the worker's
// live probe applies.
func firstHeader(dst *string, v string) {
	if *dst == "" {
		*dst = strings.TrimSpace(v)
	}
}

// maxTitle bounds a song title. Naming is optional, so this is only here to
// keep a pasted essay out of the history list; the worker's caption-derived
// fallback truncates at 60, and a deliberate title is allowed more room.
const maxTitle = 120

// maxIdea bounds the saved assistant prompt. It plays no role in generation
// — RunPod never sees it — so an oversized value is silently truncated
// rather than rejected; the assistant round trip already worked before this
// point, and a saved idea is a courtesy, not a requirement.
const maxIdea = 4000

// handleCreateJob validates the form and enqueues a job; returns the job
// fragment (htmx swap) in well under a second — no RunPod in this path.
func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	defer removeMultipart(r)
	if err := parseCoverForm(w, r); err != nil {
		s.formError(w, err)
		return
	}
	if !s.genAllowed(w, r, s.genLimiter, "generation") {
		return
	}
	if strings.TrimSpace(r.FormValue("engine")) == store.EngineAce {
		s.queueAce(w, r)
		return
	}
	switch r.FormValue("mode") {
	case "cover":
		if r.FormValue("engine") != store.EngineYue2 || !s.cfg.Yue2Enabled() {
			s.renderJobError(w, http.StatusBadRequest, "Select an available YuE2 model to make a cover.")
			return
		}
		s.queueCover(w, r, nil)
		return
	case "", "create":
	default:
		s.renderJobError(w, http.StatusBadRequest, "Choose New song or Cover a recording.")
		return
	}

	f := s.jobFormOf(r)
	if msg := validate(f); msg != "" {
		s.renderJobError(w, http.StatusBadRequest, msg)
		return
	}

	s.queueJob(w, r, "job", &store.Job{
		Lyrics: f.Lyrics, Caption: f.Caption, Title: f.Title, Idea: f.Idea,
		Duration: f.Duration, Seed: f.Seed,
		Engine: f.Engine, Cot: f.Cot, Instrumental: f.Instrumental,
	})
}

// queueJob files j as a new queued job for the caller and answers with its
// fragment. what names the job in the failure message: job, edit or cover.
func (s *Server) queueJob(w http.ResponseWriter, r *http.Request, what string, j *store.Job) {
	j.ID, j.State = worker.NewJobID(), store.StateQueued
	j.UserID = s.caller(r).UserID
	j.CreatedAt = time.Now().UTC()
	if err := s.st.CreateJob(j); err != nil {
		s.renderJobError(w, http.StatusInternalServerError, "Could not queue the "+what+" — try again.")
		return
	}
	s.renderJob(w, j)
}

// jobFormOf reads a generation form, normalising rather than rejecting: an
// unparseable number keeps its default, and a field the chosen engine does not
// take is cleared. Rejection is validate's job.
func (s *Server) jobFormOf(r *http.Request) jobForm {
	var f jobForm
	f.Lyrics = strings.TrimSpace(r.FormValue("input"))
	f.Caption = strings.TrimSpace(r.FormValue("instructions"))
	f.Title = strings.TrimSpace(r.FormValue("title"))
	f.Idea = strings.TrimSpace(r.FormValue("idea"))
	f.Idea = f.Idea[:min(len(f.Idea), maxIdea)]
	f.Duration = floatOr(r.FormValue("audio_duration"), 30)
	f.Seed = seedOf(r)
	f.Engine = s.engineOf(r)
	// Only YuE2 plans symbolically. Any other value is normalised away rather
	// than rejected: the parameter has a working default, and the engine that
	// ignores it is the one that would receive it.
	f.Cot = strings.TrimSpace(r.FormValue("cot"))
	if f.Engine != store.EngineYue2 {
		f.Cot = ""
	}
	// Instrumental is YuE2's alone — MiniMax has no such parameter and would
	// ignore the flag while still singing whatever lyrics it was given, which
	// is the worst of both. A checkbox reaches us only when ticked, so absence
	// is the false case and needs no parsing.
	f.Instrumental = f.Engine == store.EngineYue2 && r.FormValue("instrumental") != ""
	return f
}

// engineOf is the form's engine, or the original one when this deployment does
// not hold clients for it. The engine selector is rendered from the configured
// set, so an unknown value means a stale page or an edited form, and refusing
// the request over it would be a worse answer than running it on the engine
// that has always been there — MiniMax is what every client meant before YuE2
// existed.
func (s *Server) engineOf(r *http.Request) string {
	engine := strings.TrimSpace(r.FormValue("engine"))
	if engine == store.EngineAce && s.cfg.AceEnabled() {
		return engine
	}
	if _, ok := s.rps[engine]; !ok {
		return store.EngineMiniMax
	}
	return engine
}

// floatOr parses v, keeping def when it is blank or not a finite number.
// ParseFloat accepts "nan" and "inf" without error, and NaN compares false
// against every bound, so it would slip past validate's range check.
func floatOr(v string, def float64) float64 {
	if d, err := strconv.ParseFloat(v, 64); err == nil && !math.IsNaN(d) && !math.IsInf(d, 0) {
		return d
	}
	return def
}

// seedOf is the form's seed, nil when it is blank or not an integer.
func seedOf(r *http.Request) *int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("seed")), 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// maxTempo bounds the tempo control. The worker's own validator accepts any
// integer in a Q: header, so this is a UI bound rather than a contract one —
// it exists to keep a mistyped 9999 out of a score that would then be rejected
// by the pipeline after a full model load.
const (
	minTempo = 20
	maxTempo = 400
)

// styleStrengths are the guidance presets cover and edit offer, sent to YuE2
// as cfg_scale. Named presets rather than a number, because the usable range
// is narrow and was found by listening, not derived:
//
//   - off sends nothing, so the worker runs one unguided branch. A cover of a
//     rock ballad asked for 80s synth-pop came back sounding like the original.
//   - balanced (3) took on the synth sound with every word intact.
//   - strong (4.5) sits between the two measured points. At 6 the same cover
//     slurred, dropped words and finished 12 s short, so the preset stops
//     well below that — and the form says it may slur.
var styleStrengths = map[string]*float64{
	"off":      nil,
	"balanced": ptrTo(3.0),
	"strong":   ptrTo(4.5),
}

func ptrTo[T any](v T) *T { return &v }

// styleStrengthOf reads the form's style strength, falling back to the mode's
// default when the field is absent. An unrecognised value is an error rather
// than a silent default: it means an edited form, and guessing would queue a
// paid job the user did not ask for.
func styleStrengthOf(r *http.Request, fallback string) (*float64, error) {
	v := strings.TrimSpace(r.FormValue("style_strength"))
	if v == "" {
		v = fallback
	}
	scale, ok := styleStrengths[v]
	if !ok {
		return nil, errors.New("Pick a style strength: off, balanced or strong.")
	}
	return scale, nil
}

// seedFor is the source song's seed, unless the form asked for a new one.
//
// Copying the seed is the default because it is what keeps a derived song a
// variation of its source. But with the melody locked too, a copied seed
// leaves the user no way to ask for a different take, which is what the
// checkbox is for. The range is the worker's: [0, 2**63).
func seedFor(r *http.Request, src *store.Song) *int64 {
	if r.FormValue("new_seed") == "" {
		return src.Seed
	}
	return ptrTo(rand.Int64())
}

// handleEditSong re-renders an existing song from its stored score.
//
// The design follows what an edit can actually do. Editing re-renders the whole
// song — YuE2 does not preserve the waveform outside the edited region. Tempo
// and key are the two performance changes, and the server makes both, so the
// user never touches the score. Key is a transposition (abc.Transpose), not an
// edit of the K: line: an ABC note letter is an absolute pitch, so changing K:
// alone bends the melody into another mode. Measured 2026-09-27: a K:-only edit
// moved a song by −1 or −2 semitones note by note, while the transposed score
// came back exactly +2. Meter stays read-only: changing M: makes the bars the
// wrong length, and nothing catches it, because the worker validates score
// *format* only and defers per-measure arithmetic to a tokenizer that cannot
// run without a GPU.
//
// So the score travels from the stored copy, not from a text box, and the form
// offers a new arrangement, tempo, key, and words.
func (s *Server) handleEditSong(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	src := s.sourceSong(w, r)
	if src == nil {
		return
	}
	// Only a score-bearing song can be edited. A MiniMax song has no score, and
	// an edit of nothing is not a request that can be honoured — saying so is
	// better than queueing a job that would fail at the worker.
	if src.Engine == store.EngineAce {
		s.renderJobError(w, 400, "Open this score in the Flash editor.")
		return
	}
	if strings.TrimSpace(src.ScoreABC) == "" {
		s.renderJobError(w, http.StatusBadRequest,
			"This song was not generated from a score, so there is nothing to edit. Generate a new version instead.")
		return
	}

	score, msg := editScoreOf(r, src.ScoreABC)
	if msg != "" {
		s.renderJobError(w, http.StatusBadRequest, msg)
		return
	}
	// Off unless asked: guidance on an edit has not been listened to yet, and
	// an edit's point is usually new words or tempo rather than a new sound.
	scale, err := styleStrengthOf(r, "off")
	if err != nil {
		s.renderJobError(w, http.StatusBadRequest, err.Error())
		return
	}

	style, lyrics, msg := editWordsOf(r, src)
	if msg != "" {
		s.renderJobError(w, http.StatusBadRequest, msg)
		return
	}

	s.queueJob(w, r, "edit", &store.Job{
		Lyrics: lyrics, Caption: style,
		// The source's title is kept so the derived song is recognisable in the
		// library without the user having to name it again.
		Title: src.Title,
		// The engine is the source's, not the form's: the score was written by
		// that model, and offering it to another would be a mismatch the user
		// never asked for.
		Engine: src.Engine,
		Mode:   store.ModeEdit,
		// cot is left empty, which lets the worker's default ("full") apply.
		// That is precisely what an edit means — full keeps the supplied
		// harmony, where "off" plans nothing for the score to hang off.
		ABC:          score,
		SourceSongID: src.ID,
		Duration:     src.Duration,
		Seed:         seedFor(r, src),
		CfgScale:     scale,
	})
}

// sourceSong is the rate-limit and ownership gate shared by edit and cover,
// run once the form is parsed. It returns nil after answering the request
// itself.
func (s *Server) sourceSong(w http.ResponseWriter, r *http.Request) *store.Song {
	if !s.genAllowed(w, r, s.genLimiter, "generation") {
		return nil
	}
	src, err := s.st.Song(r.PathValue("id"), s.caller(r))
	if err != nil {
		http.Error(w, "Could not load that song.", http.StatusInternalServerError)
		return nil
	}
	// A song the caller cannot see must be indistinguishable from one that does
	// not exist, or the route becomes a probe for other tenants' ids.
	if src == nil || !s.owns(r, src) {
		http.NotFound(w, r)
		return nil
	}
	return src
}

// editWordsOf is the edit's style and lyrics, or a message for the user.
// Everything the form left blank falls back to what the song already has, so
// an edit that only changes the tempo does not silently blank the words.
func editWordsOf(r *http.Request, src *store.Song) (style, lyrics, msg string) {
	style = cmp.Or(strings.TrimSpace(r.FormValue("instructions")), src.Caption)
	lyrics = cmp.Or(strings.TrimSpace(r.FormValue("input")), src.Lyrics)
	if style == "" {
		return "", "", "Add a style describing the arrangement you want."
	}
	// The worker requires words for an edit; only a cover may omit them. So an
	// empty lyric block here is a mistake rather than an instrumental request,
	// and it is caught before a job is queued for it.
	if lyrics == "" {
		// A cover whose words were transcribed stores none: the worker
		// transcribes them but does not send them back. Say that, rather than
		// the generate form's message, which names a checkbox this form lacks.
		if src.Mode == store.ModeCover {
			return "", "", "This cover's words came from the recording and weren't kept. Type the lyrics in to edit it."
		}
		return "", "", "An edit needs lyrics — untick Instrumental, or write some."
	}
	return style, lyrics, ""
}

// editScoreOf is the stored score with the form's key and tempo applied, or a
// message for the user. A blank or zero field leaves that part as it is.
func editScoreOf(r *http.Request, abc string) (string, string) {
	if v := strings.TrimSpace(r.FormValue("transpose")); v != "" && v != "0" {
		n, err := strconv.Atoi(v)
		if err != nil || n < -maxKeyShift || n > maxKeyShift {
			return "", "Pick a key from the list."
		}
		moved, err := notation.Transpose(abc, n)
		if err != nil {
			return "", "This song's key can't be changed automatically. Try another edit instead."
		}
		abc = moved
	}
	v := strings.TrimSpace(r.FormValue("tempo"))
	if v == "" {
		return abc, ""
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < minTempo || n > maxTempo {
		return "", fmt.Sprintf("Pick a tempo between %d and %d BPM.", minTempo, maxTempo)
	}
	score, ok := rewriteTempo(abc, n)
	if !ok {
		// A stored score the worker produced always carries Q:, so this
		// means the row was edited by hand or predates the format. Better to
		// say so than to queue an edit whose tempo silently did not apply.
		return "", "That song's score has no tempo to change. Try regenerating it."
	}
	return score, ""
}

// rewriteTempo replaces the Q: header, returning false when there is none.
//
// Only the tempo line is touched, byte for byte otherwise: the score is the
// score, and an edit that quietly rewrote anything else would not be the edit
// that was asked for.
func rewriteTempo(abc string, bpm int) (string, bool) {
	lines := strings.Split(abc, "\n")
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "Q:") {
			lines[i] = fmt.Sprintf("Q:1/4=%d", bpm)
			return strings.Join(lines, "\n"), true
		}
	}
	return abc, false
}

// validate enforces blueprint §3.1–3.2. Field-level messages, no jargon.
//
// The two engines do not share a contract, so two rules are engine-dependent.
// The original engine requires lyrics and a length; YuE2 has no duration
// parameter at all, and permits an empty lyrics block to mean instrumental.
// Applying either engine's rules to the other would reject valid input.
func validate(f jobForm) string {
	if msg := lyricsProblem(f); msg != "" {
		return msg
	}
	if f.Caption == "" {
		return "Add a style caption describing the music."
	}
	// Checked only for the engine that has the parameter: YuE2 derives length
	// from the lyrics and the score it plans, so a duration bound would be a
	// rule about a number YuE2 never receives.
	if f.Engine != store.EngineYue2 && (f.Duration < 10 || f.Duration > 300) {
		return "Pick a length between 10 and 300 seconds."
	}
	// A title is optional — left blank, the song is filed under a name taken
	// from the caption, the way every song was before this field existed.
	if len([]rune(f.Title)) > maxTitle {
		return "That title is too long — keep it under 120 characters."
	}
	if len(f.Caption) > 20000 { // ~5,000-token advisory, hard stop far above
		return "That caption is too long for the model — trim it."
	}
	return ""
}

// lyricsProblem is validate's rules for the lyric block, "" when it passes.
func lyricsProblem(f jobForm) string {
	// Lyrics are required unless the request is for an instrumental — and only
	// YuE2 can be asked for one. MiniMax has no instrumental path at all, so a
	// blank lyric box there is always a mistake rather than a choice.
	if f.Lyrics == "" && !(f.Engine == store.EngineYue2 && f.Instrumental) {
		return "Add some lyrics first — or ask the assistant to draft them."
	}
	// Instrumental and lyrics are mutually exclusive: the worker refuses the
	// flag alongside words rather than guessing which was meant, and a rejected
	// job costs a round trip to say so. Caught here, in the form, where the
	// user can still see which control to change.
	if f.Instrumental && f.Lyrics != "" {
		return "Instrumental is ticked, so the lyrics need to be empty — untick it to use your words."
	}
	if badTagLine(f.Lyrics) {
		return "Every section tag like [Verse] needs its own line — the model drops text sharing a tag's line."
	}
	return ""
}

var tagWords = []string{"[intro", "[verse", "[pre-chorus", "[chorus",
	"[post-chorus", "[bridge", "[interlude", "[hook", "[build up", "[break",
	"[transition", "[instrumental", "[inst", "[solo", "[outro"}

func badTagLine(lyrics string) bool {
	for _, line := range strings.Split(lyrics, "\n") {
		trim := strings.TrimSpace(strings.ToLower(line))
		_, after, closed := strings.Cut(trim, "]")
		isTag := slices.ContainsFunc(tagWords, func(t string) bool { return strings.HasPrefix(trim, t) })
		if isTag && closed && strings.TrimSpace(after) != "" {
			return true // text after the tag on the same line
		}
	}
	return false
}

// handleJobFragment is the htmx poll target. Terminal states stop polling
// by answering 286 (htmx: stop polling).
func (s *Server) handleJobFragment(w http.ResponseWriter, r *http.Request) {
	j, err := s.st.Job(r.PathValue("id"), s.caller(r))
	if err != nil {
		s.log.Warn("job fragment", "job", r.PathValue("id"), "err", err)
	}
	if err != nil || j == nil {
		http.NotFound(w, r)
		return
	}
	if j.Engine == store.EngineAce {
		s.renderJob(w, j)
		return
	}
	if j.State == store.StateSucceeded || j.State == store.StateFailed ||
		j.State == store.StateCancelled {
		// fetch the song for the player; without it the fragment still shows
		// the job as done, just with no player
		var g *store.Song
		if j.State == store.StateSucceeded {
			var err error
			if g, err = s.songForJob(j.ID); err != nil {
				s.log.Warn("song for job", "job", j.ID, "err", err)
			}
		}
		s.renderJobDone(w, j, g)
		return
	}
	s.renderJob(w, j)
}

// handleAudio streams the bytes, so it is the sharpest authorisation edge in
// the app: owner, administrator, or an explicitly shared song and nothing
// else. A refusal is a plain 404 — identical to a song that does not exist —
// so the endpoint cannot be used to probe which ids are real.
func (s *Server) handleAudio(w http.ResponseWriter, r *http.Request) {
	g, err := s.readableSong(r, r.PathValue("id"))
	if err != nil {
		s.log.Warn("audio", "song", r.PathValue("id"), "err", err)
	}
	if err != nil || g == nil {
		http.NotFound(w, r)
		return
	}
	if g.AudioPath == "" {
		http.NotFound(w, r)
		return
	}
	contentType := "audio/mp4"
	ext := ".m4a"
	if g.Engine == store.EngineAce {
		contentType = "audio/mpeg"
		ext = ".mp3"
	}
	if strings.HasSuffix(strings.ToLower(g.AudioPath), ".wav") {
		contentType = "audio/wav"
		ext = ".wav"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("inline; filename=%q%s", g.ID, ext))
	http.ServeFile(w, r, g.AudioPath)
}

func (s *Server) genAllowed(w http.ResponseWriter, r *http.Request, l *limiter, what string) bool {
	if l.allow(s.clientIP(r)) {
		return true
	}
	w.Header().Set("Retry-After", "3600")
	http.Error(w, "Rate limit reached — try again in a little while.", http.StatusTooManyRequests)
	s.log.Warn("rate limited", "what", what, "ip", s.clientIP(r))
	return false
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = fmt.Fprint(w, mustJSON(v))
}
