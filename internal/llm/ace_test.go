package llm

import (
	"errors"
	"strings"
	"testing"
)

const aceSongwriterReply = `**Title:** You Can Sir Go Home
**Form:** Through-composed power anthem with a late-arriving chorus; sunny opening crashes to a spoken cold stop, the chorus first appears whispered and grows each time, the bridge is replaced by a choir call-and-response chant, guitar solo before a key-lift final chorus with new lyrics, and the outro reprises Verse 1's opening image before a cold stop.

### Caption
` + "```" + `
Cinematic pop-rock power anthem, mid-tempo. Female lead vocal that starts bright and playful, turns fragile and breathy, then grows into a full-chested belt. Piano, clean electric guitar, strings, big live drums, gospel choir. Opens sunny and bouncy, crashes to a dead stop and solo piano, then a slow-burn rise with a heartbeat kick drum to a choir chant, a soaring guitar solo and a triumphant key-lift final chorus. Wide, polished modern mix.
` + "```" + `

### Lyrics
` + "```" + `
[Intro - Bright Clean Guitar, Handclaps]
(Ooh-ooh, ooh-ooh)

[Verse 1 - Bouncy Groove, Playful Female Vocal]
Twenty-six with the windows down
Loudest laugh in a small-time town

[Chorus 1 - Half-time, Piano and Soft Strings, Whispered]
You can sir go home
Leave me here alone
` + "```" + `

### Settings
` + "```json" + `
{"bpm": 92, "keyscale": "D major", "timesignature": 4, "duration": 235}
` + "```" + `
*Approx. characters (caption + lyrics):* 2,627
`

func TestParseAceDraftMarkdown(t *testing.T) {
	d, err := ParseAceDraft(aceSongwriterReply)
	if err != nil {
		t.Fatalf("ParseAceDraft: %v", err)
	}
	if d.Title != "You Can Sir Go Home" {
		t.Errorf("title = %q", d.Title)
	}
	if !strings.HasPrefix(d.Instructions, "Cinematic pop-rock power anthem") || !strings.Contains(d.Instructions, "Wide, polished modern mix.") {
		t.Errorf("caption = %q", d.Instructions)
	}
	if !strings.Contains(d.Lyrics, "[Verse 1 - Bouncy Groove, Playful Female Vocal]") || !strings.HasSuffix(d.Lyrics, "Leave me here alone") {
		t.Errorf("lyrics = %q", d.Lyrics)
	}
	if d.BPM != 92 || d.KeyScale != "D major" || d.TimeSignature != 4 || d.AudioDur != 235 {
		t.Errorf("settings = bpm %v key %q ts %d dur %v", d.BPM, d.KeyScale, d.TimeSignature, d.AudioDur)
	}
}

func TestParseAceDraftJSONVariant(t *testing.T) {
	reply := `{"title":"Rust and Gold","caption":"Warm Americana folk ballad","lyrics":"[Verse]\nThere is a Ford","bpm":74,"keyscale":"G major","timesignature":3,"duration":170}`
	d, err := ParseAceDraft(reply)
	if err != nil {
		t.Fatalf("ParseAceDraft JSON: %v", err)
	}
	if d.Title != "Rust and Gold" || d.Instructions != "Warm Americana folk ballad" ||
		d.Lyrics != "[Verse]\nThere is a Ford" || d.BPM != 74 || d.KeyScale != "G major" ||
		d.TimeSignature != 3 || d.AudioDur != 170 {
		t.Fatalf("unexpected draft: %+v", d)
	}
}

func TestParseAceDraftRejectsIncompleteReplies(t *testing.T) {
	for name, reply := range map[string]string{
		"empty":         "",
		"caption only":  "### Caption\n```\npop\n```",
		"lyrics only":   "### Lyrics\n```\n[Verse]\nwords\n```",
		"unrelated":     "Here is a plain answer without the requested headings.",
		"bad JSON shape": `{"title":"x"}`,
	} {
		if _, err := ParseAceDraft(reply); !errors.Is(err, ErrUnparseable) {
			t.Errorf("%s: err = %v, want ErrUnparseable", name, err)
		}
	}
}

func TestParseAceDraftToleratesMalformedSettings(t *testing.T) {
	reply := "### Caption\n```\nWarm acoustic folk\n```\n\n### Lyrics\n```\n[Verse]\nwords\n```\n\n### Settings\n```json\n{\"bpm\": 0, \"timesignature\": \"4/4\"}\n```"
	d, err := ParseAceDraft(reply)
	if err != nil {
		t.Fatal(err)
	}
	if d.Instructions != "Warm acoustic folk" || d.Lyrics != "[Verse]\nwords" {
		t.Fatalf("lost caption or lyrics: %+v", d)
	}
	if d.BPM != 0 || d.TimeSignature != 0 || d.KeyScale != "" || d.AudioDur != 0 {
		t.Fatalf("invalid settings were accepted: %+v", d)
	}
}
