package discordwebhook

import (
	"encoding/json"
	"testing"
	"time"
)

func TestEmbedBuilder(t *testing.T) {
	e := NewEmbed().
		SetTitle("t").
		SetDescription("d").
		SetURL("https://example.com").
		SetColorFromHex("#5865F2").
		SetFooter("f", "").
		SetImage("https://example.com/i.png").
		SetThumbnail("https://example.com/t.png").
		SetAuthor("a", "", "").
		AddInlineField("CPU", "12%").
		AddFieldBlock("Notes", "n")

	if e.Color != 0x5865F2 {
		t.Errorf("color = %#x", e.Color)
	}
	if len(e.Fields) != 2 || !e.Fields[0].Inline || e.Fields[1].Inline {
		t.Errorf("fields = %+v", e.Fields)
	}

	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m["title"] != "t" || m["color"] != float64(0x5865F2) {
		t.Errorf("json = %s", data)
	}
	if _, ok := m["video"]; ok {
		t.Errorf("empty fields should be omitted: %s", data)
	}
}

func TestSetColorFromHexInvalidKeepsColor(t *testing.T) {
	e := NewEmbed().SetColor(1).SetColorFromHex("zzz")
	if e.Color != 1 {
		t.Errorf("color = %d, want 1", e.Color)
	}
}

func TestSetTimestampUsesUTC(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*60*60)
	ts := time.Date(2026, 1, 2, 14, 4, 5, 6_000_000, loc)
	e := NewEmbed().SetTimestamp(ts)
	if want := "2026-01-02T12:04:05.006Z"; e.Timestamp != want {
		t.Errorf("timestamp = %s, want %s", e.Timestamp, want)
	}
}

func TestSetTimestampNow(t *testing.T) {
	old := timeNowFunc
	t.Cleanup(func() { timeNowFunc = old })
	timeNowFunc = func() time.Time { return time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC) }

	if got := NewEmbed().SetTimestampNow().Timestamp; got != "2026-03-04T05:06:07.000Z" {
		t.Errorf("timestamp = %s", got)
	}
}

func TestParseHexColor(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"#FF5733", 0xFF5733, false},
		{"ff5733", 0xFF5733, false},
		{"000000", 0, false},
		{"#FFF", 0, true},
		{"", 0, true},
		{"GG0000", 0, true},
		{"+12345", 0, true},
		{"#1234567", 0, true},
	}
	for _, tt := range tests {
		got, err := parseHexColor(tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("parseHexColor(%q) = %d, %v", tt.in, got, err)
		}
	}
}

func TestComponentsJSON(t *testing.T) {
	msg := &Message{
		Components: []Component{
			NewActionRow(
				NewLinkButton("Docs", "https://example.com"),
				NewButton(ButtonPrimary, "Go", "go", "", &ComponentEmoji{Name: "🚀"}, false),
			),
		},
		AllowedMentions: NoMentions(),
	}
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"allowed_mentions":{},"components":[{"components":[{"disabled":false,"label":"Docs","style":5,"type":2,"url":"https://example.com"},{"custom_id":"go","disabled":false,"emoji":{"name":"🚀"},"label":"Go","style":1,"type":2}],"type":1}]}`
	if string(data) != want {
		t.Errorf("json =\n%s\nwant\n%s", data, want)
	}
}
