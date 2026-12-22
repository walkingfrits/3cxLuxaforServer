package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func fake3CX(t *testing.T, callsStatus int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connect/token":
			if r.FormValue("client_id") != "id" || r.FormValue("client_secret") != "sec" || r.FormValue("grant_type") != "client_credentials" {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
		case "/xapi/v1/Users":
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"value": []map[string]any{
				{"Number": "101", "CurrentProfileName": "Available", "IsRegistered": true},
				{"Number": "102", "CurrentProfileName": "Do not disturb", "IsRegistered": true},
				{"Number": "103", "CurrentProfileName": "Away", "IsRegistered": false},
			}})
		case "/xapi/v1/ActiveCalls":
			if callsStatus != 200 {
				w.WriteHeader(callsStatus)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"value": []map[string]any{
				{"Caller": "Ext.101 (Test)", "Callee": "0612345678", "Status": "Talking"},
				{"Caller": "Ext.102", "Callee": "Ext.101", "Status": "Ringing"},
			}})
		default:
			w.WriteHeader(404)
		}
	}))
}

func TestStatusFor(t *testing.T) {
	custom := map[string]string{"custom 1": "lunch", "custom 2": "visit"}
	cases := []struct {
		u      PresenceUser
		inCall bool
		want   string
	}{
		{PresenceUser{Profile: "Available", IsRegistered: true}, false, "available"},
		{PresenceUser{Profile: "Available", IsRegistered: true}, true, "busy"},
		{PresenceUser{Profile: "Away", IsRegistered: true}, false, "away"},
		{PresenceUser{Profile: "Lunch", IsRegistered: true}, false, "lunch"},
		{PresenceUser{Profile: "Klantbezoek", IsRegistered: true}, false, "visit"},
		{PresenceUser{Profile: "Custom 1", IsRegistered: true}, false, "lunch"},
		{PresenceUser{Profile: " custom 2 ", IsRegistered: true}, false, "visit"},
		{PresenceUser{Profile: "Custom 3", IsRegistered: true}, false, "available"},
		{PresenceUser{Profile: "Custom 1", IsRegistered: true}, true, "busy"},
		{PresenceUser{Profile: "Business trip", IsRegistered: true}, false, "visit"},
		{PresenceUser{Profile: "Do not disturb", IsRegistered: true}, false, "dnd"},
		{PresenceUser{Profile: "Out of office", IsRegistered: true}, false, "dnd"},
		{PresenceUser{Profile: "Out of office", IsRegistered: true}, true, "busy"},
		{PresenceUser{Profile: "Available", IsRegistered: false}, true, "offline"},
		{PresenceUser{Profile: "Iets nieuws", IsRegistered: true}, false, "available"},
	}
	for _, c := range cases {
		if got := StatusFor(c.u, c.inCall, custom); got != c.want {
			t.Errorf("%+v call=%v: got %q want %q", c.u, c.inCall, got, c.want)
		}
	}
}

func TestExtensionOf(t *testing.T) {
	for in, want := range map[string]string{"Ext.101 (Test)": "101", "Test (102)": "102", "103": "103", "0612345678": "0612345678", "Naam": ""} {
		if got := extensionOf(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestThreeCXClient(t *testing.T) {
	ts := fake3CX(t, 200)
	defer ts.Close()
	c := NewThreeCX(ts.URL, "id", "sec")
	us, err := c.Users(context.Background())
	if err != nil || len(us) != 3 || us[1].Profile != "Do not disturb" {
		t.Fatalf("users: %v %+v", err, us)
	}
	busy, err := c.ActiveCalls(context.Background())
	if err != nil || !busy["101"] || busy["102"] {
		t.Fatalf("calls: %v %+v", err, busy)
	}
	bad := NewThreeCX(ts.URL, "id", "wrong")
	if _, err := bad.Users(context.Background()); err == nil {
		t.Fatal("wrong secret must fail")
	}
}

func TestActiveCallsForbidden(t *testing.T) {
	ts := fake3CX(t, 403)
	defer ts.Close()
	if _, err := NewThreeCX(ts.URL, "id", "sec").ActiveCalls(context.Background()); err != ErrForbidden {
		t.Fatalf("got %v", err)
	}
}

type pollStore struct {
	Store
	users   []User
	applied map[string]string
}

func (s *pollStore) ListUsers(context.Context) ([]User, error) { return s.users, nil }
func (s *pollStore) UserByExtension(_ context.Context, e string) (User, error) {
	for _, u := range s.users {
		if u.Extension == e {
			u.LampURL, u.LampKey = "url-"+e, "key"
			return u, nil
		}
	}
	return User{}, ErrNotFound
}
func (s *pollStore) SetStatus(_ context.Context, id int, st string) error {
	for i := range s.users {
		if s.users[i].ID == id {
			s.users[i].Status = st
		}
	}
	return nil
}

type pollLamp struct{ calls map[string]Color }

func (l *pollLamp) Apply(_ context.Context, url, _ string, c Color) error {
	l.calls[url] = c
	return nil
}

func TestPollerTick(t *testing.T) {
	for _, calls := range []int{200, 403} {
		ts := fake3CX(t, calls)
		st := &pollStore{users: []User{
			{ID: 1, Extension: "101", Status: "offline"},
			{ID: 2, Extension: "102", Status: "dnd"},
			{ID: 3, Extension: "103", Status: "offline"},
			{ID: 4, Extension: "999", Status: "offline"},
		}}
		lamp := &pollLamp{calls: map[string]Color{}}
		p := &Poller{TX: NewThreeCX(ts.URL, "id", "sec"), Store: st, Lamp: lamp, Interval: time.Second, Custom: map[string]string{"custom 1": "lunch"}}
		if err := p.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		want101 := Color{R: 255, G: 200}
		if calls == 403 {
			want101 = Color{G: 255}
		}
		if lamp.calls["url-101"] != want101 || st.users[0].Status == "offline" {
			t.Errorf("calls=%d: 101 got %+v status %s", calls, lamp.calls["url-101"], st.users[0].Status)
		}
		if _, touched := lamp.calls["url-102"]; touched {
			t.Errorf("102 was dnd already; lamp must not be touched")
		}
		if _, touched := lamp.calls["url-103"]; touched {
			t.Errorf("103 stays offline; lamp must not be touched")
		}
		if _, touched := lamp.calls["url-999"]; touched {
			t.Errorf("unknown extension must be ignored")
		}
		before := len(lamp.calls)
		p.Tick(context.Background())
		if len(lamp.calls) != before {
			t.Errorf("second tick without changes must not call the lamp")
		}
		ts.Close()
	}
}

func TestUsersPaging(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/connect/token" {
			json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
			return
		}
		if r.URL.Query().Get("$top") != "100" {
			w.WriteHeader(400)
			return
		}
		n := 100
		if r.URL.Query().Get("$skip") == "100" {
			n = 5
		}
		v := make([]map[string]any, n)
		for i := range v {
			v[i] = map[string]any{"Number": "x", "IsRegistered": true}
		}
		json.NewEncoder(w).Encode(map[string]any{"value": v})
	}))
	defer ts.Close()
	us, err := NewThreeCX(ts.URL, "id", "sec").Users(context.Background())
	if err != nil || len(us) != 105 {
		t.Fatalf("got %d users, err %v", len(us), err)
	}
}

func TestPollerRespectsWebhookBusy(t *testing.T) {
	ts := fake3CX(t, 403) // no ActiveCalls rights: calls come from the webhook
	defer ts.Close()
	fresh := time.Now().Add(-time.Minute)
	stale := time.Now().Add(-3 * time.Hour)
	st := &pollStore{users: []User{
		{ID: 1, Extension: "101", Status: "busy", UpdatedAt: fresh},
		{ID: 2, Extension: "102", Status: "busy", UpdatedAt: stale},
	}}
	lamp := &pollLamp{calls: map[string]Color{}}
	p := &Poller{TX: NewThreeCX(ts.URL, "id", "sec"), Store: st, Lamp: lamp, Interval: time.Second}
	if err := p.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, touched := lamp.calls["url-101"]; touched || st.users[0].Status != "busy" {
		t.Errorf("fresh webhook busy must be kept, lamp=%+v status=%s", lamp.calls["url-101"], st.users[0].Status)
	}
	if lamp.calls["url-102"] != (Color{R: 255}) || st.users[1].Status != "dnd" {
		t.Errorf("stale busy must follow presence (dnd), got %+v status %s", lamp.calls["url-102"], st.users[1].Status)
	}

	// The end-of-call webhook sets another status, and the poller then corrects it.
	st.users[0].Status = "available"
	st.users[0].UpdatedAt = time.Now()
	if err := p.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st.users[0].Status != "available" {
		t.Errorf("101 is Available in 3CX and must stay available, got %s", st.users[0].Status)
	}
}

type seqLamp struct{ seq []Color }

func (l *seqLamp) Apply(_ context.Context, _, _ string, c Color) error {
	l.seq = append(l.seq, c)
	return nil
}

func TestPollerRefreshResetsTimer(t *testing.T) {
	ts := fake3CX(t, 403)
	defer ts.Close()
	now := time.Now()
	st := &pollStore{users: []User{{ID: 1, Extension: "101", Status: "offline"}}}
	lamp := &seqLamp{}
	p := &Poller{
		TX: NewThreeCX(ts.URL, "id", "sec"), Store: st, Lamp: lamp, Interval: time.Second,
		RefreshEvery: 235 * time.Minute, Now: func() time.Time { return now },
	}
	ctx := context.Background()
	tick := func() int { p.Tick(ctx); return len(lamp.seq) }

	if n := tick(); n != 1 || lamp.seq[0] != (Color{G: 255}) { // status change: just the color
		t.Fatalf("first tick: %+v", lamp.seq)
	}
	now = now.Add(234 * time.Minute)
	if n := tick(); n != 1 {
		t.Fatalf("no refresh expected before the interval, got %+v", lamp.seq)
	}
	now = now.Add(2 * time.Minute) // 236 min: due
	if n := tick(); n != 3 || !lamp.seq[1].Clear || lamp.seq[2] != (Color{G: 255}) {
		t.Fatalf("refresh must be off then on, got %+v", lamp.seq)
	}
	if n := tick(); n != 3 {
		t.Fatalf("no second refresh right after, got %+v", lamp.seq)
	}
}

func TestPollerNoRefreshWhenOfflineOrDisabled(t *testing.T) {
	ts := fake3CX(t, 403)
	defer ts.Close()
	now := time.Now()
	// 103 is not registered in 3CX: offline, never refreshed.
	st := &pollStore{users: []User{{ID: 3, Extension: "103", Status: "offline"}}}
	lamp := &seqLamp{}
	p := &Poller{TX: NewThreeCX(ts.URL, "id", "sec"), Store: st, Lamp: lamp, Interval: time.Second,
		RefreshEvery: time.Minute, Now: func() time.Time { return now }}
	p.Tick(context.Background())
	now = now.Add(time.Hour)
	p.Tick(context.Background())
	if len(lamp.seq) != 0 {
		t.Fatalf("offline lamp must not be touched, got %+v", lamp.seq)
	}
}
