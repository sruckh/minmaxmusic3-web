package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sruckh/minmaxmusic3-web/internal/config"
	"github.com/sruckh/minmaxmusic3-web/internal/store"
)

// No background worker: inspect exactly the request that would leave the app.
func flashEnv(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{WebDir: "../../web", DBPath: filepath.Join(dir, "test.db"), AudioDir: filepath.Join(dir, "audio"), AceEndpoint: "fixture", AceRunPodKey: "fixture-runpod", AceKey: strings.Repeat("k", 32), PublicURL: "https://example.invalid"}
	s, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, signedIn(t, s.Routes(), s)
}
func TestFlashDuplicateSubmission(t *testing.T) {
	s, h := flashEnv(t)
	form := url.Values{"engine": {store.EngineAce}, "instructions": {"Piano"}, "submission": {"browser-retry"}}
	for range 2 {
		if r := postFormCookie(h, "/jobs", form); r.Code != 200 {
			t.Fatal(r.Code)
		}
	}
	jobs, err := s.st.DequeueQueued(2)
	if err != nil || len(jobs) != 1 {
		t.Fatal("duplicate", err, len(jobs))
	}
}

func TestFlashForm(t *testing.T) {
	s, h := flashEnv(t)
	body := get(h, "/").Body.String()
	if !strings.Contains(body, `<option value="ace_music_v1_flash">`) || strings.Contains(body+s.cfg.Summary(), s.cfg.AceKey) || strings.Contains(body+s.cfg.Summary(), s.cfg.AceRunPodKey) {
		t.Fatal("wrong Flash configuration exposure")
	}
	form := url.Values{"engine": {store.EngineAce}, "mode": {"score/render"}, "instructions": {"Strings"}, "input": {"hidden words"}, "instrumental": {"on"}, "seed": {"0"}, "duration": {"0.08"}, "bpm": {"123.5"}, "music_window": {"0"}, "abc": {"X:1\r\nK:C\r\nC D|"}, "cot": {"off"}, "owner": {"forged"}}
	res := postFormCookie(h, "/jobs", form)
	if res.Code != 200 {
		t.Fatal(res.Code, res.Body.String())
	}
	jobs, err := s.st.DequeueQueued(2)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	j := jobs[0]
	var in map[string]any
	if err = json.Unmarshal([]byte(j.AceInput), &in); err != nil {
		t.Fatal(err)
	}
	if j.Lyrics != "" || in["lyrics"] != nil || in["abc"] != "X:1\nK:C\nC D|" || in["seed"] != float64(0) || in["duration"] != .08 || in["instrumental"] != true || in["cot"] != nil || in["owner"] != nil || in["request_id"] != j.ID || !strings.Contains(j.AceInput, `"music":{"window":0}`) {
		t.Fatalf("bad Flash fields: %v", in)
	}
	if !strings.Contains(res.Body.String(), `data-id="`+j.ID+`"`) {
		t.Fatal("missing live monitor")
	}
	for key, value := range map[string]string{"seed": "4294967296", "duration": "NaN", "timesignature": "4/4", "instructions": strings.Repeat("界", 4097), "music_window": "101"} {
		old := form.Get(key)
		form.Set(key, value)
		if got := postFormCookie(h, "/jobs", form); got.Code != 400 {
			t.Errorf("%s accepted: %d", key, got.Code)
		}
		form.Set(key, old)
	}
}
func TestFlashRecordingAndRetake(t *testing.T) {
	s, h := flashEnv(t)
	u, _ := s.st.GetUserByUsername("harness-user")
	src := &store.Song{ID: "source", JobID: "batch-v2", Engine: store.EngineAce, Checkpoint: true, UserID: u.ID, AudioPath: "track.mp3", ScoreABC: "X:1\nK:C\nC D| E F|", Duration: 20, Title: "Take", CreatedAt: time.Now()}
	if err := s.st.CreateSong(src); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"engine": {store.EngineAce}, "mode": {"cover"}, "instructions": {"Jazz"}, "ace_source": {"source"}}
	if res := postFormCookie(h, "/jobs", form); res.Code != 400 {
		t.Fatal("silent instrumental cover")
	}
	form.Set("input", "Words")
	form.Set("source_url", "https://example.invalid/file")
	if res := postFormCookie(h, "/jobs", form); res.Code != 400 {
		t.Fatal("accepted arbitrary source")
	}
	form.Del("source_url")
	for _, op := range []string{"cover", "score/transcribe", "retake", "retake"} {
		form.Set("mode", op)
		if op == "retake" {
			if form.Get("seconds") == "" {
				form.Set("seconds", "0")
			} else {
				form.Del("seconds")
				form.Set("abc_prefix", "X:1\nK:C\nC D|")
			}
		}
		res := postFormCookie(h, "/jobs", form)
		if res.Code != 200 || strings.Contains(res.Body.String(), "/signed/") {
			t.Fatal(op, res.Code)
		}
	}
	jobs, _ := s.st.DequeueQueued(5)
	if len(jobs) != 4 {
		t.Fatal(len(jobs))
	}
	for _, j := range jobs {
		var in map[string]any
		json.Unmarshal([]byte(j.AceInput), &in)
		if j.Mode == "retake" {
			if len(in) != 3 || in["source_id"] != "batch-v2" {
				t.Error("retake did not inherit source")
			}
		} else if !strings.HasPrefix(in["source_audio"].(string), "https://example.invalid/signed/") || j.Mode == "score/transcribe" && len(in) != 2 {
			t.Error("bad recording request")
		}
	}
	if res := get(h, "/songs/source"); res.Code != 200 || !strings.Contains(res.Body.String(), "Regenerate ending") {
		t.Error("missing retake panel", res.Code)
	}
}
func TestFlashScopeAndScoreOnly(t *testing.T) {
	s, h := flashEnv(t)
	u, _ := s.st.GetUserByUsername("harness-user")
	for _, user := range []string{"other", u.ID} {
		j := &store.Job{ID: user, Engine: store.EngineAce, UserID: user, Mode: "score/generate", CreatedAt: time.Now()}
		if err := s.st.CreateJob(j); err != nil {
			t.Fatal(err)
		}
		if err := s.st.CreateSong(&store.Song{ID: user, JobID: j.ID, Engine: j.Engine, UserID: user, ScoreABC: "K:C\n<script>alert(1)</script>", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"other", "missing"} {
		for _, path := range []string{"/flash/jobs/" + id, "/songs/" + id + "/file/abc"} {
			if get(h, path).Code != 404 {
				t.Fatal("disclosed", path)
			}
		}
		if postFormCookie(h, "/flash/jobs/"+id, url.Values{"action": {"cancel"}}).Code != 404 {
			t.Fatal("control not scoped")
		}
	}
	if res := get(h, "/songs/"+u.ID); res.Code != 200 || strings.Contains(res.Body.String(), "<audio ") || strings.Contains(res.Body.String(), "<script>alert") || !strings.Contains(res.Body.String(), "Edit and render score") {
		t.Fatal("bad score-only detail", res.Code)
	}
	if get(h, "/songs/"+u.ID+"/file/abc").Code != 200 || get(h, "/audio/"+u.ID).Code != 404 {
		t.Fatal("wrong score-only links")
	}
	if err := s.st.TransitionJob(u.ID, "queued", "paused", nil); err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{202, 409} {
		if res := postFormCookie(h, "/flash/jobs/"+u.ID, url.Values{"action": {"resume"}}); res.Code != code {
			t.Fatal("duplicate resume", res.Code)
		}
	}
}
func TestFlashDeleteStuckJobs(t *testing.T) {
	s, h := flashEnv(t)
	u, _ := s.st.GetUserByUsername("harness-user")
	dir := t.TempDir()
	for _, state := range []string{"uncertain", "partial", "interrupted", "paused", "failed"} {
		j := &store.Job{ID: "delete-" + state, Engine: store.EngineAce, UserID: u.ID, Mode: "generate", CreatedAt: time.Now()}
		if err := s.st.CreateJob(j); err != nil {
			t.Fatal(err)
		}
		if err := s.st.TransitionJob(j.ID, store.StateQueued, state, nil); err != nil {
			t.Fatal(err)
		}
		// A saved take belonging to the run must go with it, including its files.
		audio := filepath.Join(dir, j.ID+".mp3")
		if err := os.WriteFile(audio, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.st.CreateSong(&store.Song{ID: "song-" + state, JobID: j.ID, Engine: store.EngineAce, UserID: u.ID, AudioPath: audio, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if res := postFormCookie(h, "/flash/jobs/"+j.ID, url.Values{"action": {"delete"}}); res.Code != 202 {
			t.Fatalf("delete %s: %d %s", state, res.Code, res.Body.String())
		}
		if got, _ := s.st.Job(j.ID, store.UserAccess(u.ID)); got != nil {
			t.Fatalf("%s still present after delete", state)
		}
		if got, _ := s.st.Song("song-"+state, store.UserAccess(u.ID)); got != nil {
			t.Fatalf("%s song still present after delete", state)
		}
		if _, err := os.Stat(audio); !os.IsNotExist(err) {
			t.Fatalf("%s audio file still present after delete", state)
		}
	}
	// Running and queued jobs cannot be deleted through this control.
	for _, state := range []string{"running", "queued"} {
		j := &store.Job{ID: "keep-" + state, Engine: store.EngineAce, UserID: u.ID, Mode: "generate", CreatedAt: time.Now()}
		if err := s.st.CreateJob(j); err != nil {
			t.Fatal(err)
		}
		if state == "running" {
			if err := s.st.TransitionJob(j.ID, store.StateQueued, state, nil); err != nil {
				t.Fatal(err)
			}
		}
		if res := postFormCookie(h, "/flash/jobs/"+j.ID, url.Values{"action": {"delete"}}); res.Code != 409 {
			t.Fatalf("delete %s should be refused: %d", state, res.Code)
		}
	}
	// Another user's job answers the same 404 as a missing id.
	other := &store.Job{ID: "other-stuck", Engine: store.EngineAce, UserID: "other", Mode: "generate", CreatedAt: time.Now()}
	if err := s.st.CreateJob(other); err != nil {
		t.Fatal(err)
	}
	if get(h, "/flash/jobs/other-stuck").Code != 404 {
		t.Fatal("disclosed other user's job")
	}
}

func TestFlashValidation(t *testing.T) {
	s, h := flashEnv(t)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/score/validate" || r.Header.Get("X-ACE-Key") != s.cfg.AceKey || len(r.Header.Get("X-ACE-Owner")) != 64 || r.Header.Get("Authorization") != "Bearer "+s.cfg.AceRunPodKey {
			t.Error("incorrect validation request")
		}
		io.WriteString(w, `{"valid":true,"trimmed":true,"abc":"K:C\nC D|"}`)
	}))
	defer remote.Close()
	s.wk.Flash.Client.BaseURL = remote.URL
	res := postFormCookie(h, "/flash/score", url.Values{"abc": {"K:C\nC D| E"}})
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"trimmed":true`) {
		t.Fatal(res.Code, res.Body.String())
	}
	if jobs, _ := s.st.DequeueQueued(1); len(jobs) != 0 {
		t.Fatal("validation queued a song")
	}
}
