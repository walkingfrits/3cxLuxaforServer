package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ErrForbidden is returned when the XAPI client lacks rights for an endpoint.
var ErrForbidden = errors.New("3cx: forbidden")

// PresenceUser is the subset of a 3CX user needed for the lamp.
type PresenceUser struct {
	Number       string `json:"Number"`
	Profile      string `json:"CurrentProfileName"`
	IsRegistered bool   `json:"IsRegistered"`
}

// ThreeCX is a minimal client for the 3CX XAPI (OAuth client credentials).
type ThreeCX struct {
	BaseURL, ClientID, ClientSecret string
	HTTP                            *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

func NewThreeCX(baseURL, clientID, secret string) *ThreeCX {
	return &ThreeCX{
		BaseURL: strings.TrimRight(baseURL, "/"), ClientID: clientID, ClientSecret: secret,
		HTTP: &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *ThreeCX) bearer(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Now().Before(c.expires) {
		return c.token, nil
	}
	form := url.Values{"client_id": {c.ClientID}, "client_secret": {c.ClientSecret}, "grant_type": {"client_credentials"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/connect/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("3cx token: status %d", resp.StatusCode)
	}
	var tr struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil || tr.AccessToken == "" {
		return "", errors.New("3cx token: invalid response")
	}
	c.token = tr.AccessToken
	c.expires = time.Now().Add(time.Duration(tr.ExpiresIn)*time.Second - time.Minute)
	return c.token, nil
}

// getJSON performs an authorized GET and decodes the JSON answer. A 401 (3CX
// invalidates call-control tokens quickly) is retried once with a new token.
// A 403 or 404 is reported as ErrForbidden: no access to this endpoint.
func (c *ThreeCX) getJSON(ctx context.Context, urlPath string, out any) error {
	for attempt := 0; ; attempt++ {
		tok, err := c.bearer(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+urlPath, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return err
		}
		status := resp.StatusCode
		var decErr error
		if status == http.StatusOK {
			decErr = json.NewDecoder(resp.Body).Decode(out)
		}
		resp.Body.Close()
		switch status {
		case http.StatusOK:
			return decErr
		case http.StatusForbidden, http.StatusNotFound:
			return ErrForbidden
		case http.StatusUnauthorized:
			c.mu.Lock()
			c.token = ""
			c.mu.Unlock()
			if attempt == 0 {
				continue
			}
		}
		return fmt.Errorf("3cx %s: status %d", urlPath, status)
	}
}

func (c *ThreeCX) get(ctx context.Context, path string, out any) error {
	return c.getJSON(ctx, "/xapi/v1/"+path, out)
}

// Users returns the presence of all 3CX users. 3CX caps $top at 100, so
// the result is fetched page by page.
func (c *ThreeCX) Users(ctx context.Context) ([]PresenceUser, error) {
	const page = 100
	var all []PresenceUser
	for skip := 0; ; skip += page {
		var r struct {
			Value []PresenceUser `json:"value"`
		}
		q := fmt.Sprintf("Users?$top=%d&$skip=%d&$select=Number,CurrentProfileName,IsRegistered&$orderby=Number", page, skip)
		if err := c.get(ctx, q, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Value...)
		if len(r.Value) < page {
			return all, nil
		}
	}
}

// Call states per extension, as returned by CallStates.
const (
	CallRinging   = "ringing"
	CallConnected = "connected"
)

// CallStates reads the Call Control API (GET /callcontrol) and returns, per
// extension, whether a call is ringing (incoming) or active (connected or
// dialing out). Extensions
// without a call are absent. Only extensions the client may control are
// listed by 3CX.
func (c *ThreeCX) CallStates(ctx context.Context) (map[string]string, error) {
	var dns []struct {
		DN           string `json:"dn"`
		Participants []struct {
			Status string `json:"status"`
		} `json:"participants"`
	}
	if err := c.getJSON(ctx, "/callcontrol", &dns); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, d := range dns {
		for _, p := range d.Participants {
			switch strings.ToLower(p.Status) {
			case "connected", "dialing": // dialing (outgoing): solid yellow is enough
				out[d.DN] = CallConnected
			case "ringing": // incoming call: blink
				if out[d.DN] != CallConnected {
					out[d.DN] = CallRinging
				}
			}
		}
	}
	return out, nil
}

// StatusFor derives the lamp status from 3CX presence. A call (call is "",
// CallRinging or CallConnected) overrides the profile, except when the
// extension is offline. custom maps lowercase profile names (3CX exposes
// custom statuses as "Custom 1", "Custom 2") to a status.
func StatusFor(u PresenceUser, call string, custom map[string]string) string {
	if !u.IsRegistered {
		return "offline"
	}
	switch call {
	case CallConnected:
		return "busy"
	case CallRinging:
		return "ringing"
	}
	if s, ok := custom[strings.ToLower(strings.TrimSpace(u.Profile))]; ok {
		return s
	}
	// 3CX reports "Do not disturb" in its clients as the profile "Out of office"
	// in the XAPI (verified on the PBX), so that profile shows red.
	if strings.EqualFold(strings.TrimSpace(u.Profile), "Out of office") {
		return "dnd"
	}
	if s, ok := NormalizeStatus(u.Profile); ok {
		return s
	}
	return "available"
}
