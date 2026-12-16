package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/sruckh/minmaxmusic3-web/internal/store"
)

func (s *Server) aceJobs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ids, err := s.st.AceJobs(store.UserAccess(s.caller(r).UserID))
	if err != nil {
		http.Error(w, "Could not load takes.", 500)
		return
	}
	writeJSON(w, 200, ids)
}
func (s *Server) aceJob(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a := store.UserAccess(s.caller(r).UserID)
	j, err := s.st.Job(r.PathValue("id"), a)
	if err != nil || j == nil || j.Engine != store.EngineAce || s.wk.Flash == nil {
		http.NotFound(w, r)
		return
	}
	f := s.wk.Flash
	cursor, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	p, chunks := f.Snapshot(j.ID, cursor, r.URL.Query().Get("take"))
	if r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		action := r.FormValue("action")
		switch {
		case j.State == "running" && p.Controllable && (action == "pause" || action == "cancel" || action == "stop"):
			if p.Take == "" || p.Take != r.FormValue("take") {
				http.Error(w, "The active take changed.", 409)
				return
			}
			allowed := false
			for i := 0; i < j.AceCount(); i++ {
				if p.Take == j.TakeID(i) {
					allowed = true
				}
			}
			if !allowed {
				http.NotFound(w, r)
				return
			}
			if _, err := f.Client.Job(r.Context(), j.UserID, p.Take, action); err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
		case j.State == "queued" && action == "cancel" && j.AceAction == "":
			err = s.st.TransitionJob(j.ID, j.State, "cancelled", nil)
		case action == "delete" && j.State != "running" && j.State != "queued":
			var paths []string
			paths, err = s.st.DeleteAceJob(j.ID, a)
			if err == nil {
				for _, p := range paths {
					if rmErr := os.Remove(p); rmErr != nil && !os.IsNotExist(rmErr) {
						s.log.Warn("delete Flash file", "path", p, "err", rmErr)
					}
				}
			}
		case j.State == "paused" && (action == "stop" || action == "cancel" || action == "resume"), j.State == "interrupted" && action == "resume", j.State == "uncertain" && action == "check", j.State == "partial" && action == "continue":
			if (action == "resume" || action == "continue") && !s.genAllowed(w, r, s.genLimiter, "generation") {
				return
			}
			err = s.st.TransitionJob(j.ID, j.State, "queued", func(m map[string]any) { m["ace_action"] = action; m["error"] = "" })
		default:
			http.Error(w, "This control is unavailable for the current take.", 409)
			return
		}
		if err != nil {
			http.Error(w, "The take changed. Check status.", 409)
			return
		}
		w.WriteHeader(202)
		return
	}
	data := map[string]any{"id": j.ID, "state": j.State, "message": j.Error, "title": j.Title, "mode": j.Mode, "count": j.AceCount(), "completed": j.AceCursor, "action": j.AceAction}
	if j.State == "running" {
		data["live"] = p
		data["preview"] = j.Mode != "score/generate" && j.Mode != "score/transcribe" && !strings.Contains(j.AceInput, `"streaming":false`)
		if r.URL.Query().Get("listen") == "1" {
			data["audio"] = chunks
		}
	}
	if j.State == "paused" {
		data["abc"] = j.ABC
	}
	if j.State != "queued" && (j.State != "running" || j.AceCursor > 0) {
		songs, err := s.st.AceSongs(a, j.ID)
		if err != nil {
			http.Error(w, "Could not read takes.", 500)
			return
		}
		var takes []map[string]any
		for _, g := range songs {
			takes = append(takes, map[string]any{"id": g.ID, "title": g.Title, "audio": g.AudioPath != "", "score": g.ScoreABC != "", "master": g.MasterPath != "", "stopped": g.Truncated})
		}
		data["takes"] = takes
	}
	writeJSON(w, 200, data)
}

func (s *Server) aceDownload(w http.ResponseWriter, r *http.Request) {
	g, err := s.readableSong(r, r.PathValue("id"))
	if err != nil || g == nil || g.Engine != store.EngineAce {
		http.NotFound(w, r)
		return
	}
	ext := r.PathValue("format")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	switch ext {
	case "flac":
		if g.MasterPath == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/flac")
	case "abc":
		if g.ScoreABC == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	case "json":
		if !s.owns(r, g) || g.MetadataPath == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.%s"`, g.ID, ext))
	switch ext {
	case "abc":
		io.Copy(w, strings.NewReader(g.ScoreABC))
	case "flac":
		http.ServeFile(w, r, g.MasterPath)
	case "json":
		http.ServeFile(w, r, g.MetadataPath)
	}
}
