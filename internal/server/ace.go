package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sruckh/minmaxmusic3-web/internal/store"
	"github.com/sruckh/minmaxmusic3-web/internal/worker"
)

// Explicit allowlists ensure hidden controls, client credentials and stale
// settings for other engines never enter a Flash request.
type aceBound struct {
	min, max float64
	integer  bool
}

var aceBounds = map[string]aceBound{
	"duration": {.08, 600, false}, "max_duration": {.08, 600, false}, "bpm": {.08, 300, false}, "timesignature": {1, 32, true}, "steps": {1, 100, true}, "cfg_scale": {1, 20, false}, "redo": {12, 32, true}, "score_batch": {4, 8, true},
}
var sampleBounds = map[string]aceBound{"temperature": {.05, 2, false}, "top_k": {1, 1000, true}, "top_p": {.01, 1, false}, "penalty": {1, 2, false}, "window": {0, 100, true}}

func aceNumber(raw, key string, b aceBound, out map[string]any) error {
	if raw == "" {
		return nil
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || n < b.min || n > b.max || b.integer && n != math.Trunc(n) || key == "redo" && n != 12 && n != 16 && n != 32 || key == "score_batch" && n != 4 && n != 8 {
		return fmt.Errorf("Check the value for %s.", key)
	}
	if b.integer {
		out[key] = int64(n)
	} else {
		out[key] = n
	}
	return nil
}
func aceOptions(r *http.Request, in map[string]any) error {
	for k, b := range aceBounds {
		if err := aceNumber(r.FormValue(k), k, b, in); err != nil {
			return err
		}
	}
	if v := strings.TrimSpace(r.FormValue("keyscale")); v != "" {
		if utf8.RuneCountInString(v) > 40 {
			return errors.New("Keep the key under 41 characters.")
		}
		in["keyscale"] = v
	}
	switch v := r.FormValue("sampler"); v {
	case "":
	case "ab3", "euler", "euler50", "euler16", "midpoint":
		in["sampler"] = v
	default:
		return errors.New("Choose a Flash sampler.")
	}
	if r.FormValue("streaming") == "false" {
		in["streaming"] = false
	}
	sampling := map[string]any{}
	for _, stage := range []string{"plan", "abc", "music"} {
		opts := map[string]any{}
		for key, b := range sampleBounds {
			if err := aceNumber(r.FormValue(stage+"_"+key), key, b, opts); err != nil {
				return err
			}
		}
		if len(opts) > 0 {
			sampling[stage] = opts
		}
	}
	if len(sampling) > 0 {
		in["sampling"] = sampling
	}
	return nil
}
func scoreText(raw string) string { return strings.ReplaceAll(raw, "\r\n", "\n") }
func validScore(v string) bool {
	return strings.TrimSpace(v) != "" && utf8.RuneCountInString(v) <= 65536
}
func (s *Server) queueAce(w http.ResponseWriter, r *http.Request) {
	fail := func(msg string) { s.renderJobError(w, 400, msg) }
	if !s.cfg.AceEnabled() {
		fail("ACE Music V1 Flash is unavailable.")
		return
	}
	op := r.FormValue("mode")
	if op == "create" || op == "" {
		op = "generate"
	}
	j := &store.Job{
		ID: worker.NewJobID(), State: store.StateQueued, UserID: s.caller(r).UserID,
		Engine: store.EngineAce, Mode: op, CreatedAt: time.Now().UTC(),
		Title: strings.TrimSpace(r.FormValue("title")),
	}
	// Scope a browser retry token to the authenticated owner. A lost response
	// must not mint a second, billable take (or a different signed source URL).
	if token := r.FormValue("submission"); token != "" {
		if len(token) > 80 {
			fail("Invalid submission token.")
			return
		}
		j.ID = fmt.Sprintf("%x", sha256.Sum256([]byte(j.UserID+"\x00"+token)))
		if prior, _ := s.st.Job(j.ID, store.UserAccess(j.UserID)); prior != nil {
			s.renderJob(w, prior)
			return
		}
	}
	if utf8.RuneCountInString(j.Title) > maxTitle {
		fail("Keep the title under 121 characters.")
		return
	}
	in := map[string]any{"request_id": j.ID}
	if op != "score/transcribe" {
		if err := aceNumber(r.FormValue("seed"), "seed", aceBound{0, 4294967295, true}, in); err != nil {
			fail(err.Error())
			return
		}
		if seed, ok := in["seed"].(int64); ok {
			j.Seed = &seed
		}
	}
	var source *store.Song
	if id := r.FormValue("ace_source"); id != "" {
		source, _ = s.st.Song(id, store.UserAccess(j.UserID))
		if source == nil {
			http.NotFound(w, r)
			return
		}
		j.SourceSongID = id
	}
	recording := op == "cover" || op == "score/transcribe"
	uploaded := r.MultipartForm != nil && len(r.MultipartForm.File["source_upload"]) > 0
	if r.FormValue("source_url") != "" || r.FormValue("source_audio") != "" || uploaded && !recording {
		fail("Choose one recording from this app or upload a file.")
		return
	}
	switch op {
	case "retake":
		var id, abc string
		if source != nil && source.Engine == store.EngineAce && source.Checkpoint {
			id, abc = source.JobID, source.ScoreABC
			j.Caption, j.Lyrics, j.Title = source.Caption, source.Lyrics, source.Title
		} else if paused := r.FormValue("paused_job"); paused != "" && source == nil {
			p, _ := s.st.Job(paused, store.UserAccess(j.UserID))
			if p != nil && p.Engine == store.EngineAce && p.State == "paused" {
				id, abc = p.TakeID(p.AceCursor), p.ABC
				j.Caption, j.Lyrics, j.Title = p.Caption, p.Lyrics, p.Title
			}
		}
		if id == "" {
			http.NotFound(w, r)
			return
		}
		in["source_id"] = id
		seconds, prefix := r.FormValue("seconds"), scoreText(r.FormValue("abc_prefix"))
		if (seconds == "") == (prefix == "") {
			fail("Choose one cut point: audio seconds or the opening of the score.")
			return
		}
		if prefix != "" {
			if !validScore(prefix) || !strings.HasPrefix(scoreText(abc), prefix) {
				fail("Keep an exact opening section of the original score.")
				return
			}
			in["abc_prefix"] = prefix
		} else if err := aceNumber(seconds, "seconds", aceBound{0, 600, false}, in); err != nil || source != nil && (source.AudioPath == "" || in["seconds"].(float64) > source.Duration) {
			fail("Choose a cut within the existing audio.")
			return
		}
	case "score/transcribe":
	case "generate", "score/generate", "score/render", "cover", "variations":
		j.Caption = strings.TrimSpace(r.FormValue("instructions"))
		j.Idea = strings.TrimSpace(r.FormValue("idea"))
		if len(j.Idea) > maxIdea {
			j.Idea = ""
		}
		j.Instrumental = r.FormValue("instrumental") != ""
		if j.Instrumental {
			in["instrumental"] = true
		} else {
			j.Lyrics = strings.TrimSpace(scoreText(r.FormValue("input")))
			if j.Lyrics != "" {
				in["lyrics"] = j.Lyrics
			}
		}
		if op == "cover" && !j.Instrumental && j.Lyrics == "" {
			fail("Supply the words or choose Instrumental. Flash transcribes music, not lyrics.")
			return
		}
		if j.Caption == "" || utf8.RuneCountInString(j.Lyrics)+utf8.RuneCountInString(j.Caption) > 4096 {
			fail("Add a style and keep style plus lyrics within 4,096 characters.")
			return
		}
		in["caption"] = j.Caption
		if err := aceOptions(r, in); err != nil {
			fail(err.Error())
			return
		}
		if d, ok := in["duration"].(float64); ok {
			j.Duration = d
		}
		abc := scoreText(r.FormValue("abc"))
		if abc != "" || op == "score/render" {
			if recording || op == "score/generate" || !validScore(abc) {
				fail("Supply a score of up to 65,536 characters only when rendering or creating from notation.")
				return
			}
			in["abc"] = abc
		}
		if op == "variations" {
			if r.FormValue("count") == "" || aceNumber(r.FormValue("count"), "count", aceBound{2, 8, true}, in) != nil {
				fail("Choose 2 to 8 variations.")
				return
			}
		}
	default:
		fail("Choose a Flash operation.")
		return
	}
	if recording {
		base, err := url.Parse(s.cfg.PublicURL)
		if err != nil || base.Scheme != "https" || base.Hostname() == "" || (base.Port() != "" && base.Port() != "443") || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
			fail("Recordings require an approved HTTPS app address on port 443.")
			return
		}
		if (source != nil) == uploaded || uploaded && len(r.MultipartForm.File["source_upload"]) != 1 || source != nil && (source.AudioPath == "" || source.Duration > 600) {
			fail("Choose one recording up to 10 minutes long.")
			return
		}
		switch p := r.FormValue("preserve"); p {
		case "":
		case "melody_only", "melody_and_chords":
			in["preserve"] = p
		default:
			fail("Choose what to preserve.")
			return
		}
		link, _, err := s.resolveCoverSource(r, j.SourceSongID)
		if err != nil || len(link) > 8192 {
			fail("Could not prepare the recording. Choose one file up to 64 MiB.")
			return
		}
		in["source_audio"] = link
	}
	b, err := json.Marshal(in)
	if err != nil || len(b) > 500<<10 {
		fail("The Flash request is too large.")
		return
	}
	j.AceInput = string(b)
	if s.st.CreateJob(j) != nil {
		if prior, _ := s.st.Job(j.ID, store.UserAccess(j.UserID)); prior != nil {
			s.renderJob(w, prior)
			return
		}
		s.renderJobError(w, 500, "Could not save the Flash job.")
		return
	}
	s.renderJob(w, j)
}

func (s *Server) aceScore(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.AceEnabled() {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	abc := scoreText(r.FormValue("abc"))
	if !validScore(abc) {
		http.Error(w, "Enter up to 65,536 characters of ABC.", 400)
		return
	}
	if r.FormValue("action") == "edit" {
		score, msg := editScoreOf(r, abc)
		if msg != "" {
			http.Error(w, msg, 400)
			return
		}
		writeJSON(w, 200, map[string]any{"abc": score})
		return
	}
	if !s.genAllowed(w, r, s.genLimiter, "score") {
		return
	}
	result, err := s.wk.Flash.Client.Validate(r.Context(), s.caller(r).UserID, worker.NewJobID(), abc)
	if err != nil {
		http.Error(w, err.Error(), 422)
		return
	}
	if !result.Valid || !validScore(result.ABC) {
		http.Error(w, "No usable complete bars were returned.", 422)
		return
	}
	writeJSON(w, 200, map[string]any{"abc": result.ABC, "trimmed": result.Trimmed})
}
