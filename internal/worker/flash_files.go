package worker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sruckh/minmaxmusic3-web/internal/ace"
	"github.com/sruckh/minmaxmusic3-web/internal/store"
)

// B2 uses path-style, signed HTTPS URLs. Never forward the worker headers or
// follow a redirect. Stream large masters to disk instead of buffering in RAM.
var b2Client = &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func downloadFlash(ctx context.Context, raw string, dst io.Writer, limit int64) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.HasSuffix(u.Hostname(), ".backblazeb2.com") || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return false
	}
	resp, err := b2Client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength > limit {
		return false
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	return err == nil && n > 0 && n <= limit
}
func (w *Worker) saveFlash(ctx context.Context, j *store.Job, r ace.Result) (string, bool) {
	const failure = "Could not save the Flash result. Check status to retry delivery."
	existing, err := w.st.SongForJob(r.ID)
	if err != nil {
		return failure, false
	}
	if existing != nil {
		return "", true
	}
	g := &store.Song{ID: newID(), JobID: r.ID, UserID: j.UserID, Title: titleOf(j), Lyrics: j.Lyrics, Caption: j.Caption, Idea: j.Idea, Duration: r.Duration, Seed: r.Seed, Engine: store.EngineAce, Mode: j.Mode, Delivery: "s3", ScoreABC: r.ABC, Checkpoint: r.Checkpoint, SourceSongID: j.SourceSongID, Truncated: r.Status == "stopped", CreatedAt: time.Now().UTC()}
	if j.Mode == "variations" {
		g.Title += fmt.Sprintf(" · %d", j.AceCursor+1)
	}
	if err := os.MkdirAll(w.audioDir, 0750); err != nil {
		return failure, false
	}
	var missing []string
	for attempt := 0; attempt < 2; attempt++ {
		missing = nil
		if g.ScoreABC == "" && r.Score != "" {
			var score bytes.Buffer
			if downloadFlash(ctx, r.Score, &score, 1<<20) {
				g.ScoreABC = score.String()
			} else {
				missing = append(missing, "score")
			}
		}
		for _, a := range []struct {
			raw, ext string
			path     *string
			limit    int64
		}{
			{r.Audio, "mp3", &g.AudioPath, 64 << 20}, {r.Master, "flac", &g.MasterPath, 256 << 20}, {r.Metadata, "json", &g.MetadataPath, 2 << 20},
		} {
			if a.raw == "" || *a.path != "" {
				continue
			}
			path := filepath.Join(w.audioDir, g.ID+"."+a.ext)
			f, err := os.CreateTemp(w.audioDir, ".flash-*")
			if err == nil {
				ok := downloadFlash(ctx, a.raw, f, a.limit)
				if f.Close() == nil && ok && os.Rename(f.Name(), path) == nil {
					*a.path = path
					continue
				}
				os.Remove(f.Name())
			}
			missing = append(missing, a.ext)
		}
		if len(missing) == 0 || attempt == 1 {
			break
		}
		fresh, err := w.Flash.Client.Job(ctx, j.UserID, r.ID, "result")
		if err != nil || fresh.ID != r.ID {
			break
		}
		r = fresh
	}
	if g.AudioPath == "" && g.MasterPath == "" && g.ScoreABC == "" {
		if g.MetadataPath != "" {
			os.Remove(g.MetadataPath)
		}
		if g.Truncated && len(missing) == 0 {
			return "Stopped before there was a playable recording or score.", true
		}
		return failure, false
	}
	if err := w.st.CreateSong(g); err != nil {
		for _, path := range []string{g.AudioPath, g.MasterPath, g.MetadataPath} {
			if path != "" {
				os.Remove(path)
			}
		}
		return failure, false
	}
	if len(missing) > 0 {
		return "Saved available files. Missing: " + strings.Join(missing, ", ") + ".", true
	}
	return "", true
}
