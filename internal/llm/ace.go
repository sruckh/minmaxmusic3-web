package llm

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ParseAceDraft reads the ACE Music V1 Flash songwriter prompt's reply.
//
// The prompt's normal shape is markdown with a Title/Form header and fenced
// Caption, Lyrics and Settings blocks:
//
//	**Title:** ...
//	**Form:** ...
//	### Caption
//	```
//	...
//	```
//	### Lyrics
//	```
//	...
//	```
//	### Settings
//	```json
//	{"bpm": 92, "keyscale": "D major", "timesignature": 4, "duration": 235}
//	```
//
// The prompt also allows a bare JSON object when the user asks for API JSON.
// Caption and lyrics are required; title and settings are parsed when present
// and left zero when a malformed settings object cannot be used.
func ParseAceDraft(content string) (*Draft, error) {
	clean := stripThinking(content)
	if d, ok := parseAceMarkdown(clean); ok {
		return d, nil
	}
	if d, ok := parseAceJSON(clean); ok {
		return d, nil
	}
	return nil, ErrUnparseable
}

// aceHeading recognises only markdown-level section labels, so a sung line in
// the Lyrics block cannot open a new section.
func aceHeading(line string) string {
	t := strings.TrimSpace(line)
	if t == "" {
		return ""
	}
	marked := strings.HasPrefix(t, "#") || strings.HasPrefix(t, "**") ||
		strings.HasPrefix(t, "__") || strings.HasSuffix(t, ":")
	if !marked {
		return ""
	}
	s := strings.TrimLeft(t, "#")
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "*_")
	s = strings.TrimSpace(strings.TrimSuffix(s, ":"))
	switch strings.ToLower(s) {
	case "caption":
		return "caption"
	case "lyrics":
		return "lyrics"
	case "settings":
		return "settings"
	}
	return ""
}

func isFenceLine(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "```")
}

func parseAceMarkdown(text string) (*Draft, bool) {
	var preamble []string
	sections := map[string][]string{}
	current := ""
	for _, line := range strings.Split(text, "\n") {
		if name := aceHeading(line); name != "" {
			current = name
			continue
		}
		if current == "" {
			preamble = append(preamble, line)
		} else {
			sections[current] = append(sections[current], line)
		}
	}
	caption := aceBlock(sections["caption"])
	lyrics := aceBlock(sections["lyrics"])
	if caption == "" || lyrics == "" {
		return nil, false
	}
	d := &Draft{
		Title:        aceLabeledValue(preamble, "title"),
		Lyrics:       lyrics,
		Instructions: caption,
	}
	if raw := aceBlock(sections["settings"]); raw != "" {
		if obj, ok := aceObject(raw); ok {
			applyAceSettings(d, obj)
		}
	}
	return d, true
}

// aceBlock returns the first fenced block in a section, or the trimmed section
// text when the model omitted the fence.
func aceBlock(lines []string) string {
	start := -1
	for i, line := range lines {
		if isFenceLine(line) {
			start = i
			break
		}
	}
	if start >= 0 {
		var body []string
		for _, line := range lines[start+1:] {
			if isFenceLine(line) {
				break
			}
			body = append(body, line)
		}
		return strings.TrimSpace(strings.Join(body, "\n"))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// aceLabeledValue reads a "**Title:** value" or "Title: value" header from the
// preamble before the Caption heading.
func aceLabeledValue(lines []string, label string) string {
	for _, line := range lines {
		s := strings.TrimSpace(line)
		s = strings.TrimLeft(s, "*_ \t-")
		if !strings.HasPrefix(strings.ToLower(s), label) {
			continue
		}
		rest := s[len(label):]
		rest = strings.TrimLeft(rest, "*_ ")
		if !strings.HasPrefix(rest, ":") {
			continue
		}
		rest = strings.TrimSpace(strings.TrimLeft(rest, ":"))
		rest = strings.TrimSpace(strings.Trim(rest, "*_"))
		if rest != "" {
			return rest
		}
	}
	return ""
}

func parseAceJSON(text string) (*Draft, bool) {
	obj, ok := aceObject(text)
	if !ok {
		return nil, false
	}
	caption := jsonStringField(obj, "caption")
	if caption == "" {
		caption = jsonStringField(obj, "instructions")
	}
	lyrics := jsonStringField(obj, "lyrics")
	if lyrics == "" {
		lyrics = jsonStringField(obj, "input")
	}
	if caption == "" || lyrics == "" {
		return nil, false
	}
	d := &Draft{
		Title:        jsonStringField(obj, "title"),
		Lyrics:       lyrics,
		Instructions: caption,
	}
	applyAceSettings(d, obj)
	return d, true
}

// aceObject finds and decodes one JSON object inside text, tolerating code
// fences the model added around it.
func aceObject(text string) (map[string]any, bool) {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, false
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(text[start:end+1]), &obj); err != nil {
		return nil, false
	}
	return obj, true
}

func jsonStringField(obj map[string]any, key string) string {
	if v, ok := obj[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func jsonFloatField(obj map[string]any, key string) (float64, bool) {
	switch v := obj[key].(type) {
	case float64:
		return v, true
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return n, err == nil
	}
	return 0, false
}

func jsonIntField(obj map[string]any, key string) (int, bool) {
	n, ok := jsonFloatField(obj, key)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) {
		return 0, false
	}
	return int(n), true
}

func applyAceSettings(d *Draft, obj map[string]any) {
	if bpm, ok := jsonFloatField(obj, "bpm"); ok && bpm >= 0.08 && bpm <= 300 && !math.IsNaN(bpm) && !math.IsInf(bpm, 0) {
		d.BPM = bpm
	}
	if ks := jsonStringField(obj, "keyscale"); ks != "" && utf8.RuneCountInString(ks) <= 40 {
		d.KeyScale = ks
	}
	if ts, ok := jsonIntField(obj, "timesignature"); ok && ts >= 1 && ts <= 32 {
		d.TimeSignature = ts
	}
	if dur, ok := jsonFloatField(obj, "duration"); ok && dur >= 0.08 && dur <= 600 && !math.IsNaN(dur) && !math.IsInf(dur, 0) {
		d.AudioDur = dur
	}
}
