package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/frits/3cxluxafor/services"
)

type fakeStore struct {
	services.Store
	keyHash string
	user    services.User
	status  string
}

func (f *fakeStore) KeyExists(_ context.Context, h string) (bool, error) { return h == f.keyHash, nil }
func (f *fakeStore) UserByExtension(_ context.Context, e string) (services.User, error) {
	if e != f.user.Extension {
		return services.User{}, services.ErrNotFound
	}
	return f.user, nil
}
func (f *fakeStore) SetStatus(_ context.Context, _ int, s string) error { f.status = s; return nil }

type fakeLamp struct{ got services.Color }

func (l *fakeLamp) Apply(_ context.Context, _, _ string, c services.Color) error {
	l.got = c
	return nil
}

func setup() (*Server, *fakeStore, *fakeLamp) {
	st := &fakeStore{keyHash: services.HashKey("secret"), user: services.User{ID: 1, Extension: "101", LampURL: "u", LampKey: "k"}}
	l := &fakeLamp{}
	return &Server{Store: st, Lamp: l, AdminToken: "adm"}, st, l
}

func do(s *Server, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.Routes(".").ServeHTTP(w, r)
	return w
}

func TestWebhookOK(t *testing.T) {
	s, st, l := setup()
	w := do(s, "POST", "/webhook/status", `{"extension":"101","status":"busy"}`, map[string]string{"X-API-Key": "secret"})
	if w.Code != 200 || st.status != "busy" || l.got.R != 255 {
		t.Fatalf("code=%d status=%s color=%+v", w.Code, st.status, l.got)
	}
}

func TestWebhookRejects(t *testing.T) {
	s, _, _ := setup()
	cases := []struct {
		name, body string
		hdr        map[string]string
		want       int
	}{
		{"no key", `{"extension":"101","status":"busy"}`, nil, 401},
		{"bad key", `{"extension":"101","status":"busy"}`, map[string]string{"X-API-Key": "x"}, 401},
		{"bad status", `{"extension":"101","status":"???"}`, map[string]string{"X-API-Key": "secret"}, 400},
		{"unknown user", `{"extension":"999","status":"busy"}`, map[string]string{"X-API-Key": "secret"}, 404},
	}
	for _, c := range cases {
		if w := do(s, "POST", "/webhook/status", c.body, c.hdr); w.Code != c.want {
			t.Errorf("%s: got %d want %d", c.name, w.Code, c.want)
		}
	}
}

func TestAdminAuth(t *testing.T) {
	s, _, _ := setup()
	if w := do(s, http.MethodGet, "/api/users", "", nil); w.Code != 401 {
		t.Fatalf("got %d", w.Code)
	}
}

func TestCreateUserValidation(t *testing.T) {
	s, _, _ := setup()
	h := map[string]string{"Authorization": "Bearer adm"}
	cases := []struct{ name, body, want string }{
		{"no key", `{"name":"a","extension":"1","lamp_url":"http://x"}`, "lamp_key is verplicht"},
		{"bad url", `{"name":"a","extension":"1","lamp_url":"x/y","lamp_key":"k"}`, "http:// of https://"},
		{"no name", `{"extension":"1","lamp_url":"http://x","lamp_key":"k"}`, "name is verplicht"},
		{"bad json", `{`, "ongeldige JSON"},
	}
	for _, c := range cases {
		w := do(s, "POST", "/api/users", c.body, h)
		if w.Code != 400 || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: code=%d body=%q", c.name, w.Code, w.Body.String())
		}
	}
}

func TestWebhookAllStatuses(t *testing.T) {
	cases := []struct {
		in, stored string
		want       services.Color
	}{
		{"available", "available", services.Color{G: 255}},
		{"beschikbaar", "available", services.Color{G: 255}},
		{"busy", "busy", services.Color{R: 255, G: 200}},
		{"in gesprek", "busy", services.Color{R: 255, G: 200}},
		{"away", "away", services.Color{R: 255, G: 100}},
		{"lunch", "lunch", services.Color{B: 255}},
		{"klantbezoek", "visit", services.Color{R: 160, B: 255}},
		{"afwezig", "away", services.Color{R: 255, G: 100}},
		{"dnd", "dnd", services.Color{R: 255}},
		{"niet storen", "dnd", services.Color{R: 255}},
		{"call_start", "busy", services.Color{R: 255, G: 200}},
		{"call_end", "available", services.Color{G: 255}},
		{"offline", "offline", services.Color{Clear: true}},
	}
	for _, c := range cases {
		s, st, l := setup()
		w := do(s, "POST", "/webhook/status", `{"extension":"101","status":"`+c.in+`"}`, map[string]string{"X-API-Key": "secret"})
		if w.Code != 200 || st.status != c.stored || l.got != c.want {
			t.Errorf("%q: code=%d stored=%q color=%+v, want stored=%q color=%+v", c.in, w.Code, st.status, l.got, c.stored, c.want)
		}
	}
}
