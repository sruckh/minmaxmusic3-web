// Package ace speaks the direct Flash worker protocol, not the RunPod queue API.
package ace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type Client struct {
	BaseURL        string
	RunPodKey, Key string
}

func (c *Client) headers(user string) http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+c.RunPodKey)
	h.Set("X-ACE-Key", c.Key)
	h.Set("X-ACE-Owner", fmt.Sprintf("%x", sha256.Sum256([]byte(user))))
	return h
}

type Result struct {
	ID         string   `json:"request_id"`
	Status     string   `json:"status"`
	Stage      string   `json:"stage"`
	Checkpoint bool     `json:"checkpoint_available"`
	Seed       *int64   `json:"seed"`
	Duration   float64  `json:"duration"`
	ABC        string   `json:"abc"`
	Audio      string   `json:"audio_url"`
	Master     string   `json:"master_audio_url"`
	Score      string   `json:"score_abc_url"`
	Metadata   string   `json:"metadata_url"`
	Variations []Result `json:"variations"`
	Valid      bool     `json:"valid"`
	Trimmed    bool     `json:"trimmed"`
}

type Event struct {
	Event          string `json:"event"`
	ID             string `json:"request_id"`
	Text           string `json:"text"`
	Stage          string `json:"stage"`
	Current, Total float64
	Start, End     int64
	SampleRate     int    `json:"sample_rate"`
	Code           int    `json:"code"`
	Result         Result `json:"result"`
	PCM            []byte `json:"-"`
}

// Never return upstream bodies, signed URLs or transport errors to logs or UI.
type StatusError int

func (e StatusError) Error() string {
	switch e {
	case 400, 401, 403:
		return "Flash authorization failed. Check both keys and the endpoint."
	case 404:
		return "Flash could not find this take. Its checkpoint may have expired."
	case 409:
		return "This take is busy or its checkpoint is no longer compatible."
	case 413, 422:
		return "Flash rejected the input. Check the recording, score and settings."
	case 503:
		return "Flash is warming up or busy. Try again shortly."
	default:
		return "Flash did not confirm the result. Check status before starting another take."
	}
}

var transport = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c *Client) request(ctx context.Context, user, method, path string, body []byte) (Result, error) {
	var out Result
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return out, StatusError(0)
	}
	req.Header = c.headers(user)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if path == "/ping" {
		req.Header.Del("X-ACE-Key")
		req.Header.Del("X-ACE-Owner")
	}
	resp, err := transport.Do(req)
	if err != nil {
		return out, StatusError(0)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 204 {
		return out, StatusError(503)
	}
	if resp.StatusCode != 200 {
		return out, StatusError(resp.StatusCode)
	}
	if path != "/ping" && json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out) != nil {
		return out, StatusError(0)
	}
	return out, nil
}
func (c *Client) Ready(ctx context.Context, user string) error {
	_, err := c.request(ctx, user, "GET", "/ping", nil)
	return err
}
func (c *Client) Job(ctx context.Context, user, id, action string) (Result, error) {
	method := "POST"
	if action == "result" {
		method = "GET"
	}
	return c.request(ctx, user, method, "/v1/jobs/"+id+"/"+action, nil)
}
func (c *Client) Validate(ctx context.Context, user, id, abc string) (Result, error) {
	b, _ := json.Marshal(map[string]string{"request_id": id, "abc": abc})
	return c.request(ctx, user, "POST", "/v1/score/validate", b)
}

// Stream has a single reader independent of all browser connections. The callback
// receives absolute frame positions even when a range spans multiple messages.
func (c *Client) Stream(ctx context.Context, user, op, input string, emit func(Event)) (Result, error) {
	var empty Result
	ws, resp, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(c.BaseURL, "http")+"/v1/stream", c.headers(user))
	if err != nil {
		if resp != nil {
			resp.Body.Close()
			return empty, StatusError(resp.StatusCode)
		}
		return empty, StatusError(0)
	}
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	ws.SetReadLimit(8 << 20)
	ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if ws.WriteJSON(map[string]any{"op": op, "input": json.RawMessage(input)}) != nil {
		return empty, StatusError(0)
	}
	var cursor, end int64
	for {
		ws.SetReadDeadline(time.Now().Add(15 * time.Minute))
		kind, data, err := ws.ReadMessage()
		if err != nil {
			return empty, StatusError(0)
		}
		if kind == websocket.BinaryMessage {
			n := int64(len(data)) / 8
			if n == 0 || len(data)%8 != 0 || n > end-cursor {
				return empty, errors.New("Invalid Flash audio frame.")
			}
			emit(Event{Event: "pcm", Start: cursor, End: cursor + n, PCM: data})
			cursor += n
			continue
		}
		var e Event
		if cursor != end || json.Unmarshal(data, &e) != nil {
			return empty, StatusError(0)
		}
		switch e.Event {
		case "result":
			return e.Result, nil
		case "error":
			return empty, StatusError(e.Code)
		case "audio":
			if e.Start < 0 || e.End < e.Start || e.End > 601*48000 || (e.SampleRate != 0 && e.SampleRate != 48000) {
				return empty, StatusError(0)
			}
			cursor, end = e.Start, e.End
		default:
			emit(e)
		}
	}
}
