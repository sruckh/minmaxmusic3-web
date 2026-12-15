package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sruckh/minmaxmusic3-web/internal/llm"
	"github.com/sruckh/minmaxmusic3-web/internal/store"
)

func TestCoverAssistantContextAndGuards(t *testing.T) {
	h, s, _, tok := newCoverEnv(t)
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var request struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		var data llm.CoverRequest
		if err := json.Unmarshal([]byte(request.Messages[1].Content), &data); err != nil || data.Reference != "source words" || data.Lyrics != "my replacement" || data.Style != "piano" {
			t.Errorf("incorrect fitting context: %+v %v", data, err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "STYLE: English, piano\nLYRICS:\n[Verse]\nMy fitted words\nCOT: melody\nNOTES:\n* Shortened a phrase"}, "finish_reason": "stop"}}})
	}))
	defer provider.Close()
	s.llm.BaseURL, s.llm.HC = provider.URL, provider.Client()
	s.llm.Profiles[store.EngineYue2] = llm.Profile{System: "fixture", Parse: llm.ParseYue2Draft}
	fields := func() url.Values {
		return url.Values{"action": {"fit_cover"}, "mode": {"cover"}, "engine": {"yue2"}, "reference_confirmed": {"1"}, "reference_lyrics": {"source words"}, "lyrics": {"my replacement"}, "style": {"piano"}}
	}
	if r := postFormAs(h, "/assistant", fields(), tok); r.Code != 200 || !strings.Contains(r.Body.String(), "My fitted words") {
		t.Fatalf("fitting: %d %s", r.Code, r.Body.String())
	}
	for _, test := range []struct {
		key, value string
		status     int
	}{{"engine", "minimax", 400}, {"mode", "create", 400}, {"reference_confirmed", "0", 400}, {"reference_lyrics", "", 400}, {"lyrics", "", 400}, {"action", "unknown", 400}, {"reference_lyrics", strings.Repeat("詞", 11000), 413}} {
		form := fields()
		form.Set(test.key, test.value)
		if r := postFormAs(h, "/assistant", form, tok); r.Code != test.status {
			t.Errorf("guard %s: %d %s", test.key, r.Code, r.Body.String())
		}
	}
	if calls != 1 {
		t.Fatalf("invalid contexts reached provider: %d calls", calls)
	}
	if r := postFormAs(h, "/assistant", fields(), ""); r.Code == 200 {
		t.Fatal("signed-out fitting allowed")
	}
}
