package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// LampClient talks to the local webhook of Luxafor Desktop 3.x.
type LampClient struct {
	HTTP *http.Client
}

func NewLampClient() *LampClient {
	return &LampClient{HTTP: &http.Client{Timeout: 5 * time.Second}}
}

type lampPayload struct {
	Command string      `json:"command"`
	Payload interface{} `json:"payload,omitempty"`
}

type lampRequest struct {
	Payload lampPayload `json:"payload"`
}

// Apply sets (or clears) the lamp color at the given webhook url.
func (c *LampClient) Apply(ctx context.Context, url, key string, col Color) error {
	req := lampRequest{}
	if col.Clear {
		req.Payload = lampPayload{Command: "color.clear"}
	} else if col.Pattern != "" {
		req.Payload = lampPayload{Command: "pattern.play", Payload: map[string]string{"patternId": col.Pattern}}
	} else {
		req.Payload = lampPayload{
			Command: "color.set",
			Payload: map[string]int{"r": col.R, "g": col.G, "b": col.B},
		}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("luxafor webhook returned status %d", resp.StatusCode)
	}
	return nil
}
