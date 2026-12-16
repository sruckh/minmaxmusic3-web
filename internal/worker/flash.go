package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/sruckh/minmaxmusic3-web/internal/ace"
	"github.com/sruckh/minmaxmusic3-web/internal/store"
)

// Preview retention and response limits. Audio arrives from the worker in
// bursts while the browser polls periodically, so keep enough history that a
// burst never leaves the rolling window before the browser can fetch it, and
// cap each response so one poll stays reasonably sized.
const (
	previewSampleRate     = 48000
	previewFrameBytes     = 8
	previewKeepFrames     = 60 * previewSampleRate
	previewMaxChunks      = 512
	previewResponseFrames = 4 * previewSampleRate
)

// One Flash slot. Browser reads are snapshots, never backpressure on inference.
type Flash struct {
	Client *ace.Client
	wg     sync.WaitGroup
	mu     sync.Mutex
	job    string
	live   Preview
	chunks []Chunk
	size   int
}
type Chunk struct {
	Start int64
	PCM   []byte
}
type Preview struct {
	Take, Stage, ABC string
	Current, Total   float64
	Controllable     bool
}

func (f *Flash) Snapshot(id string, after int64, take string) (Preview, []Chunk) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id != f.job {
		return Preview{}, nil
	}
	var out []Chunk
	if take != f.live.Take {
		after = 0
	}
	var frames int64
	for _, p := range f.chunks {
		chunkFrames := int64(len(p.PCM) / previewFrameBytes)
		if p.Start+chunkFrames <= after {
			continue
		}
		if len(out) > 0 && frames >= previewResponseFrames {
			break
		}
		out = append(out, p)
		frames += chunkFrames
	}
	return f.live, out
}
func (f *Flash) reset(id, stage string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.job = id
	f.live = Preview{Stage: stage}
	f.chunks = nil
	f.size = 0
}
func (f *Flash) event(e ace.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := &f.live
	switch e.Event {
	case "accepted":
		*p = Preview{Stage: "Preparing", Take: e.ID, Controllable: true}
		f.chunks = nil
		f.size = 0
	case "transcribing", "plan", "first_pcm", "encoding", "uploading", "publishing", "running":
		p.Stage = map[string]string{"transcribing": "Transcribing", "plan": "Planning", "first_pcm": "Rendering", "encoding": "Encoding", "uploading": "Uploading", "publishing": "Publishing", "running": "Rendering"}[e.Event]
		p.Total = 0
		p.Controllable = e.Event != "encoding" && e.Event != "uploading" && e.Event != "publishing"
	case "abc", "abc_final":
		if e.Text != "" {
			p.ABC = e.Text
		}
	case "generation_progress":
		p.Stage = e.Stage
		p.Current = e.Current
		p.Total = e.Total
	case "pcm":
		f.chunks = append(f.chunks, Chunk{e.Start, e.PCM})
		f.size += len(e.PCM)
		for f.size > previewKeepFrames*previewFrameBytes || len(f.chunks) > previewMaxChunks {
			f.size -= len(f.chunks[0].PCM)
			f.chunks[0] = Chunk{}
			f.chunks = f.chunks[1:]
		}
	}
}

func (w *Worker) startFlash(ctx context.Context, j *store.Job, recovering bool) {
	f := w.Flash
	if f == nil {
		w.recordFailure(j, "Flash is not configured.")
		return
	}
	if !recovering {
		if err := w.st.TransitionJob(j.ID, store.StateQueued, store.StateRunning, func(m map[string]any) { m["started_at"] = time.Now().UTC(); m["error"] = "" }); err != nil {
			return
		}
	}
	f.reset(j.ID, "Connecting")
	f.wg.Go(func() {
		run, cancel := context.WithTimeout(ctx, 90*time.Minute)
		defer cancel()
		state, msg := w.runFlash(run, j, recovering)
		if ctx.Err() != nil {
			return
		} // restart reconciles the same durable ID
		if err := w.st.TransitionJob(j.ID, store.StateRunning, state, func(m map[string]any) {
			m["error"] = msg
			m["ace_action"] = ""
			m["ace_cursor"] = j.AceCursor
			m["abc"] = j.ABC
		}); err != nil {
			w.log.Warn("Flash job state not saved", "job", j.ID, "err", err)
		}
	})
}

func backoff(ctx context.Context, n int) bool {
	delay := time.Duration(min(15, 1<<min(n, 4)))*time.Second + time.Duration(rand.IntN(1000))*time.Millisecond
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}

// Reconciliation is read-only. In particular a disconnect or gateway error
// never creates a new ID or repeats a potentially billable request.
func (w *Worker) reconcile(ctx context.Context, j *store.Job) (ace.Result, error) {
	f := w.Flash
	id := j.TakeID(j.AceCursor)
	for attempt := 0; ; attempt++ {
		r, err := f.Client.Job(ctx, j.UserID, id, "result")
		if err == nil {
			switch r.Status {
			case "running", "transcribing", "publishing":
				f.event(ace.Event{Event: "accepted", ID: id})
				f.event(ace.Event{Event: r.Status})
				attempt = 2
			default:
				return r, nil
			}
		} else if attempt >= 5 || err == ace.StatusError(401) || err == ace.StatusError(403) {
			return r, err
		}
		if !backoff(ctx, attempt) {
			return r, ace.StatusError(0)
		}
	}
}

// Ingest variations while the next child renders, without blocking PCM reads.
func (w *Worker) saveVariations(ctx context.Context, j *store.Job, results <-chan ace.Result) string {
	var warning string
	for v := range results {
		if v.ID != j.TakeID(j.AceCursor) || v.Status != "completed" {
			continue
		}
		msg, ok := w.saveFlash(ctx, j, v)
		if !ok {
			break
		} // retry from the final result or a status read
		if msg != "" {
			warning = msg
		}
		j.AceCursor++
		if w.st.TransitionJob(j.ID, "running", "running", func(m map[string]any) { m["ace_cursor"] = j.AceCursor }) != nil {
			break
		}
	}
	return warning
}

func (w *Worker) runFlash(ctx context.Context, j *store.Job, recovering bool) (string, string) {
	f := w.Flash
	c := f.Client
	count := j.AceCount()
	if count < 1 || count > 8 {
		return "failed", "Invalid take count."
	}
	var warning string
	for j.AceCursor < count {
		var r ace.Result
		var err error
		id := j.TakeID(j.AceCursor)
		switch {
		case recovering || j.AceAction == "check":
			r, err = w.reconcile(ctx, j)
		case j.AceAction == "stop" || j.AceAction == "cancel":
			r, err = c.Job(ctx, j.UserID, id, j.AceAction)
			if err != nil || r.Status == "requested" {
				r, err = w.reconcile(ctx, j)
			}
		default:
			op, input := j.Mode, j.AceInput
			if j.AceAction == "resume" {
				op = "resume"
				b, _ := json.Marshal(map[string]string{"request_id": id})
				input = string(b)
			}
			// Flash replays the entire batch to continue it. If a completed child
			// has expired, that replay would charge for rendering it again.
			if op == "variations" {
				for i := range j.AceCursor {
					prior, checkErr := c.Job(ctx, j.UserID, j.TakeID(i), "result")
					if checkErr != nil || prior.ID != j.TakeID(i) || prior.Status != "completed" {
						return "partial", "Could not verify all earlier takes. No new renders were started."
					}
				}
			}
			// Only the variation consumer advances the cursor until the reader joins it.
			results := make(chan ace.Result, 8)
			var downloads sync.WaitGroup
			if op == "variations" {
				downloads.Go(func() { warning = w.saveVariations(ctx, j, results) })
			}
			for n := 0; ; n++ {
				err = c.Ready(ctx, j.UserID)
				if err != nil {
					if err != ace.StatusError(401) && err != ace.StatusError(403) && n < 40 && backoff(ctx, n) {
						continue
					}
					// No request was sent. Keep a pre-existing checkpoint recoverable.
					if op == "resume" {
						err = ace.StatusError(0)
					} else if err == ace.StatusError(0) {
						err = ace.StatusError(503)
					}
					break
				}
				if op == "retake" {
					var src struct {
						ID string `json:"source_id"`
					}
					json.Unmarshal([]byte(input), &src)
					previous, checkErr := c.Job(ctx, j.UserID, src.ID, "result")
					if checkErr != nil || !previous.Checkpoint || (previous.Status != "completed" && previous.Status != "paused" && previous.Status != "stopped") {
						// Retakes have no variation consumer.
						return "failed", "The source checkpoint is unavailable. Render its saved score instead."
					}
				}
				r, err = c.Stream(ctx, j.UserID, op, input, func(e ace.Event) {
					if e.Event == "variation" && op == "variations" {
						select {
						case results <- e.Result:
						default:
						}
						return
					}
					f.event(e)
				})
				if err != ace.StatusError(503) || n >= 40 || !backoff(ctx, n) { // definitive busy refusal only
					break
				}
			}
			close(results)
			downloads.Wait()
			if j.AceCursor == count {
				return "succeeded", warning
			}
			if err != nil {
				switch err {
				case ace.StatusError(400), ace.StatusError(401), ace.StatusError(403), ace.StatusError(413), ace.StatusError(422), ace.StatusError(503):
					if op == "resume" {
						return "uncertain", err.Error()
					}
					return "failed", err.Error()
				}
				r, err = w.reconcile(ctx, j)
				recovering = true
			}
		}
		if err != nil {
			if j.AceCursor > 0 && errors.Is(err, ace.StatusError(404)) {
				return "partial", "Some variations finished. Continue only if the remaining takes were not generated."
			}
			return "uncertain", err.Error()
		}
		batch := r.Variations
		if len(batch) == 0 {
			batch = []ace.Result{r}
		}
		before := j.AceCursor
		for _, v := range batch {
			if v.ID != j.TakeID(j.AceCursor) {
				continue
			}
			switch v.Status {
			case "completed", "stopped":
				msg, ok := w.saveFlash(ctx, j, v)
				if !ok {
					return "uncertain", msg
				}
				if msg != "" {
					warning = msg
				}
				if v.Status == "stopped" {
					return "stopped", warning
				}
				j.AceCursor++
			case "paused", "interrupted", "failed":
				if v.Checkpoint {
					j.ABC = v.ABC
					if v.Status == "paused" {
						return "paused", ""
					}
					return "interrupted", "A checkpoint is available."
				}
				return "failed", "Flash stopped without a usable checkpoint. Start a new take."
			case "cancelled":
				return "cancelled", ""
			default:
				return "uncertain", "Check the take status before starting again."
			}
		}
		if j.AceCursor == count {
			return "succeeded", warning
		}
		if recovering || j.AceAction == "check" {
			if before == j.AceCursor {
				return "uncertain", "Flash returned an unexpected take ID."
			}
			continue
		}
		if j.AceAction == "resume" && j.AceCursor > before {
			j.AceAction = ""
			continue
		}
		return "partial", fmt.Sprintf("%d of %d variations saved.", j.AceCursor, count)
	}
	return "succeeded", warning
}
