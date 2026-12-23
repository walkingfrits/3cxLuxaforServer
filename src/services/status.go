package services

import "strings"

// Color is an RGB value; Clear means the lamp should be switched off.
type Color struct {
	R, G, B int
	Clear   bool
	Pattern string // Luxafor pattern id (e.g. "yellow-flashes"); overrides RGB
}

// NormalizeStatus maps free-form 3CX status text to a known status.
// The second return value is false when the status is unknown.
func NormalizeStatus(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "available", "beschikbaar", "call_end", "call_ended":
		return "available", true
	case "busy", "oncall", "on_call", "in_call", "bezet", "in gesprek", "call_start", "call_started":
		return "busy", true
	case "away", "afwezig", "brb":
		return "away", true
	case "ringing", "ring", "call_ringing":
		return "ringing", true
	case "dnd", "do_not_disturb", "do not disturb", "niet storen":
		return "dnd", true
	case "lunch":
		return "lunch", true
	case "visit", "klantbezoek", "customer visit", "business trip", "business_trip":
		return "visit", true
	case "offline", "out_of_office":
		return "offline", true
	}
	return "", false
}

// ColorFor returns the lamp color for a normalized status.
func ColorFor(status string) Color {
	switch status {
	case "available":
		return Color{R: 0, G: 255, B: 0} // groen
	case "busy":
		return Color{R: 255, G: 200, B: 0} // geel
	case "away":
		return Color{R: 255, G: 100, B: 0} // oranje
	case "dnd":
		return Color{R: 255, G: 0, B: 0} // rood
	case "lunch":
		return Color{R: 0, G: 0, B: 255} // blauw
	case "visit":
		return Color{R: 160, G: 0, B: 255} // paars
	case "ringing":
		return Color{Pattern: "yellow-flashes"} // geel knipperend
	}
	return Color{Clear: true}
}
