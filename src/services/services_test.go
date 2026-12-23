package services

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeAndColor(t *testing.T) {
	if s, ok := NormalizeStatus(" DND "); !ok || s != "dnd" {
		t.Fatal("dnd")
	}
	if _, ok := NormalizeStatus("nonsense"); ok {
		t.Fatal("should be unknown")
	}
	if c := ColorFor("available"); c.G != 255 || c.R != 0 {
		t.Fatal("available must be green")
	}
	if !ColorFor("offline").Clear {
		t.Fatal("offline must clear")
	}
}

func TestKeys(t *testing.T) {
	k, err := GenerateKey()
	if err != nil || len(k) != 64 {
		t.Fatal("bad key")
	}
	if HashKey(k) == k || HashKey(k) != HashKey(k) {
		t.Fatal("hash must be stable and differ from key")
	}
}

func TestLampApply(t *testing.T) {
	var auth, body string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}))
	defer ts.Close()
	c := NewLampClient()
	if err := c.Apply(context.Background(), ts.URL, "k", Color{R: 255}); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer k" || !strings.Contains(body, `"command":"color.set"`) || !strings.Contains(body, `"r":255`) {
		t.Fatalf("auth=%q body=%q", auth, body)
	}
	if err := c.Apply(context.Background(), ts.URL, "k", Color{Clear: true}); err != nil || !strings.Contains(body, "color.clear") {
		t.Fatalf("clear failed: %v %q", err, body)
	}
}

func TestAllStatusColors(t *testing.T) {
	cases := []struct {
		status string
		want   Color
	}{
		{"available", Color{R: 0, G: 255, B: 0}},
		{"busy", Color{R: 255, G: 200, B: 0}},
		{"away", Color{R: 255, G: 100, B: 0}},
		{"lunch", Color{R: 0, G: 0, B: 255}},
		{"visit", Color{R: 160, G: 0, B: 255}},
		{"dnd", Color{R: 255, G: 0, B: 0}},
		{"offline", Color{Clear: true}},
	}
	for _, c := range cases {
		if got := ColorFor(c.status); got != c.want {
			t.Errorf("ColorFor(%q) = %+v, want %+v", c.status, got, c.want)
		}
	}
	if got := ColorFor("onbekend"); !got.Clear {
		t.Errorf("unknown status must clear the lamp, got %+v", got)
	}
}

func TestNormalizeStatusAliases(t *testing.T) {
	cases := map[string]string{
		"available": "available", "beschikbaar": "available", "Beschikbaar": "available",
		"busy": "busy", "oncall": "busy", "on_call": "busy", "in_call": "busy", "bezet": "busy", "in gesprek": "busy",
		"away": "away", "afwezig": "away", "brb": "away",
		"lunch": "lunch", "Lunch": "lunch", "klantbezoek": "visit", "Klantbezoek": "visit", "customer visit": "visit", "business trip": "visit", "visit": "visit",
		"dnd": "dnd", "do_not_disturb": "dnd", "niet storen": "dnd", "  DND  ": "dnd",
		"offline": "offline", "out_of_office": "offline",
	}
	for in, want := range cases {
		got, ok := NormalizeStatus(in)
		if !ok || got != want {
			t.Errorf("NormalizeStatus(%q) = %q,%v want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "   ", "nonsense", "avail"} {
		if _, ok := NormalizeStatus(in); ok {
			t.Errorf("NormalizeStatus(%q) should be rejected", in)
		}
	}
}

func TestRingingPattern(t *testing.T) {
	if got := ColorFor("ringing"); got.Pattern != "yellow-flashes" || got.Clear {
		t.Fatalf("ringing must be the yellow flash pattern, got %+v", got)
	}
	if s, ok := NormalizeStatus("Ringing"); !ok || s != "ringing" {
		t.Fatal("ringing alias")
	}
	var body string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}))
	defer ts.Close()
	if err := NewLampClient().Apply(context.Background(), ts.URL, "k", ColorFor("ringing")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, `"command":"pattern.play"`) || !strings.Contains(body, `"patternId":"yellow-flashes"`) {
		t.Fatalf("body=%s", body)
	}
}
