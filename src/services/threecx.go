package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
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

func (c *ThreeCX) get(ctx context.Context, path string, out any) error {
	tok, err := c.bearer(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/xapi/v1/"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return json.NewDecoder(resp.Body).Decode(out)
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusUnauthorized:
		c.mu.Lock()
		c.token = ""
		c.mu.Unlock()
	}
	return fmt.Errorf("3cx %s: status %d", path, resp.StatusCode)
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

var extPattern = regexp.MustCompile(`Ext\.?\s*(\d+)|\((\d+)\)|^\s*(\d+)\s*$`)

// extensionOf extracts an extension number from a 3CX caller/callee label.
func extensionOf(label string) string {
	m := extPattern.FindStringSubmatch(label)
	for i := 1; i < len(m); i++ {
		if m[i] != "" {
			return m[i]
		}
	}
	return ""
}

// ActiveCalls returns the set of extensions that are currently talking.
func (c *ThreeCX) ActiveCalls(ctx context.Context) (map[string]bool, error) {
	var r struct {
		Value []struct {
			Caller string `json:"Caller"`
			Callee string `json:"Callee"`
			Status string `json:"Status"`
		} `json:"value"`
	}
	if err := c.get(ctx, "ActiveCalls", &r); err != nil {
		return nil, err
	}
	busy := map[string]bool{}
	for _, call := range r.Value {
		if !strings.EqualFold(call.Status, "Talking") {
			continue
		}
		for _, l := range []string{call.Caller, call.Callee} {
			if e := extensionOf(l); e != "" {
				busy[e] = true
			}
		}
	}
	return busy, nil
}

// StatusFor derives the lamp status from 3CX presence. A call overrides the
// profile, except when the extension is offline. custom maps lowercase profile
// names (3CX exposes custom statuses as "Custom 1", "Custom 2") to a status.
func StatusFor(u PresenceUser, inCall bool, custom map[string]string) string {
	if !u.IsRegistered {
		return "offline"
	}
	if inCall {
		return "busy"
	}
	// 3CX reports "Do not disturb" in its clients as the profile "Out of office"
	// in the XAPI (verified on the PBX), so that profile shows purple.
	if s, ok := custom[strings.ToLower(strings.TrimSpace(u.Profile))]; ok {
		return s
	}
	if strings.EqualFold(strings.TrimSpace(u.Profile), "Out of office") {
		return "dnd"
	}
	if s, ok := NormalizeStatus(u.Profile); ok {
		return s
	}
	return "available"
}
