package worker

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sruckh/minmaxmusic3-web/internal/ace"
	"github.com/sruckh/minmaxmusic3-web/internal/store"
)

func flashWorker(t *testing.T, h http.HandlerFunc) (*Worker, *store.Job) {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	w := New(st, nil, slog.Default(), filepath.Join(dir, "audio"), 2)
	w.Flash = &Flash{Client: &ace.Client{BaseURL: server.URL, Key: "application", RunPodKey: "pod"}}
	j := &store.Job{ID: "take", UserID: "owner", Engine: store.EngineAce, Mode: "score/generate", AceInput: `{"request_id":"take","caption":"Piano"}`, CreatedAt: time.Now()}
	return w, j
}
func TestFlashRecoveryAndSplitPreview(t *testing.T) {
	var calls atomic.Int32
	w, j := flashWorker(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer pod" {
			t.Error("missing RunPod authorization")
		}
		if r.URL.Path == "/ping" {
			return
		}
		if r.Header.Get("X-ACE-Key") != "application" || len(r.Header.Get("X-ACE-Owner")) != 64 {
			t.Error("bad worker credentials")
		}
		switch r.URL.Path {
		case "/v1/stream":
			calls.Add(1)
			ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer ws.Close()
			var req struct {
				Op    string
				Input map[string]any
			}
			if ws.ReadJSON(&req) != nil || req.Op != "generate" || req.Input["request_id"] != "take" {
				t.Error("wrong opening frame")
			}
			ws.WriteJSON(map[string]string{"event": "accepted", "request_id": "take"})
			ws.WriteJSON(map[string]any{"event": "audio", "start": 80, "end": 83, "sample_rate": 48000})
			ws.WriteMessage(websocket.BinaryMessage, make([]byte, 8))
			ws.WriteMessage(websocket.BinaryMessage, make([]byte, 16))
			// Disconnect before delivering result. No abc_final either.
		case "/v1/jobs/take/result":
			io.WriteString(w, `{"request_id":"take","status":"completed","abc":"X:1\nK:C","seed":0,"checkpoint_available":true}`)
		default:
			t.Error("unexpected route", r.URL.Path)
			w.WriteHeader(404)
		}
	})
	j.Mode = "generate"
	if err := w.st.CreateJob(j); err != nil {
		t.Fatal(err)
	}
	w.submitQueued(t.Context())
	w.submitQueued(t.Context())
	w.Flash.wg.Wait()
	p, frames := w.Flash.Snapshot(j.ID, 0, "")
	if p.Take != "take" || len(frames) != 2 || frames[0].Start != 80 || frames[1].Start != 81 {
		t.Fatal("split preview offsets", p, frames)
	}
	if _, again := w.Flash.Snapshot(j.ID, 83, "take"); len(again) != 0 {
		t.Fatal("duplicate audio")
	}
	g, err := w.st.SongForJob(j.ID)
	if err != nil || g == nil || g.Seed == nil || *g.Seed != 0 || g.ScoreABC != "X:1\nK:C" || !g.Checkpoint || calls.Load() != 1 {
		t.Fatal(err, g, calls.Load())
	}
}
func TestFlashPreviewWindowAndResponseCap(t *testing.T) {
	f := &Flash{job: "j", live: Preview{Take: "j"}}
	const chunkFrames = 4800 // 0.1 s
	for i := int64(0); i < 700; i++ { // 70 s of audio
		f.event(ace.Event{Event: "pcm", Start: i * chunkFrames, End: (i + 1) * chunkFrames, PCM: make([]byte, chunkFrames*8)})
	}
	if len(f.chunks) > previewMaxChunks || f.size > previewKeepFrames*previewFrameBytes {
		t.Fatalf("rolling buffer exceeded bounds: %d chunks, %d bytes", len(f.chunks), f.size)
	}
	_, out := f.Snapshot("j", 0, "j")
	var frames int64
	for _, c := range out {
		frames += int64(len(c.PCM) / previewFrameBytes)
	}
	if frames == 0 || frames > previewResponseFrames+chunkFrames {
		t.Fatalf("Snapshot returned %d frames, want <= %d", frames, previewResponseFrames+chunkFrames)
	}
	// The next request continues from where the capped response ended.
	cursor := out[0].Start + frames
	_, rest := f.Snapshot("j", cursor, "j")
	if len(rest) == 0 || rest[0].Start < cursor {
		t.Fatalf("continuation did not follow cursor %d: %+v", cursor, rest[:1])
	}
}

func TestFlashBatchResume(t *testing.T) {
	var calls atomic.Int32
	w, j := flashWorker(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ping" {
			return
		}
		if r.URL.Path == "/v1/jobs/take-v1/result" || r.URL.Path == "/v1/jobs/take-v2/result" {
			json.NewEncoder(w).Encode(ace.Result{ID: strings.Split(r.URL.Path, "/")[3], Status: "completed"})
			return
		}
		if r.URL.Path != "/v1/stream" {
			t.Error("unexpected parent poll", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		var req struct {
			Op    string
			Input map[string]any
		}
		if ws.ReadJSON(&req) != nil {
			t.Error("no request")
			return
		}
		child := func(id, status string) ace.Result {
			return ace.Result{ID: "take-v" + id, Status: status, ABC: "K:C", Checkpoint: true}
		}
		var result ace.Result
		switch calls.Add(1) {
		case 1:
			if req.Op != "variations" {
				t.Error(req.Op)
			}
			first := child("1", "completed")
			ws.WriteJSON(ace.Event{Event: "variation", Result: first})
			result = ace.Result{Status: "partial", Variations: []ace.Result{first, child("2", "paused")}}
		case 2:
			if req.Op != "resume" || len(req.Input) != 1 || req.Input["request_id"] != "take-v2" {
				t.Error("bad resume", req)
			}
			result = child("2", "completed")
		case 3:
			if req.Op != "variations" || req.Input["request_id"] != "take" {
				t.Error("changed batch")
			}
			result = ace.Result{Status: "completed", Variations: []ace.Result{child("1", "completed"), child("2", "completed"), child("3", "completed")}}
		default:
			t.Error("duplicate batch")
		}
		ws.WriteJSON(ace.Event{Event: "result", Result: result})
	})
	j.Mode = "variations"
	j.AceInput = `{"request_id":"take","caption":"Piano","count":3}`
	if err := w.st.CreateJob(j); err != nil {
		t.Fatal(err)
	}
	w.submitQueued(t.Context())
	w.Flash.wg.Wait()
	a := store.UserAccess(j.UserID)
	paused, err := w.st.Job(j.ID, a)
	if err != nil || paused.State != "paused" || paused.AceCursor != 1 {
		t.Fatal(err, paused)
	}
	if err := w.st.TransitionJob(j.ID, "paused", "queued", func(m map[string]any) { m["ace_action"] = "resume" }); err != nil {
		t.Fatal(err)
	}
	w.submitQueued(t.Context())
	w.Flash.wg.Wait()
	songs, err := w.st.AceSongs(a, j.ID)
	if err != nil || len(songs) != 3 || calls.Load() != 3 {
		t.Fatal(err, len(songs), calls.Load())
	}
}

type flashTransport func(*http.Request) (*http.Response, error)

func (fn flashTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestFlashArtifactDelivery(t *testing.T) {
	w, j := flashWorker(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/jobs/take/result" {
			t.Error("unexpected path", r.URL.Path)
		}
		json.NewEncoder(w).Encode(ace.Result{ID: "take", Status: "completed", Audio: "https://s3.test.backblazeb2.com/audio?signature=fresh"})
	})
	old := b2Client
	b2Client = &http.Client{Transport: flashTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-ACE-Key") != "" {
			t.Error("credential leak")
		}
		code := 200
		if r.URL.Query().Get("signature") == "expired" {
			code = 403
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(r.URL.Path))}, nil
	})}
	defer func() { b2Client = old }()
	const base = "https://s3.test.backblazeb2.com/"
	r := ace.Result{ID: "take", Status: "completed", Audio: base + "audio?signature=expired", Master: base + "master", Metadata: base + "metadata", Score: base + "score"}
	if msg, ok := w.saveFlash(t.Context(), j, r); !ok || msg != "" {
		t.Fatal(msg)
	}
	g, err := w.st.SongForJob("take")
	if err != nil || g == nil || g.ScoreABC != "/score" {
		t.Fatal(g, err)
	}
	for file, want := range map[string]string{g.MasterPath: "/master", g.AudioPath: "/audio", g.MetadataPath: "/metadata"} {
		if b, err := os.ReadFile(file); err != nil || string(b) != want {
			t.Fatal(want, err)
		}
	}
	if downloadFlash(context.Background(), "https://example.invalid/not-b2", io.Discard, 100) {
		t.Fatal("untrusted host accepted")
	}
}
