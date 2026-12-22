package services

import (
	"context"
	"errors"
	"log"
	"time"
)

// Applier sets the lamp color (implemented by LampClient).
type Applier interface {
	Apply(ctx context.Context, url, key string, col Color) error
}

// BusyTimeout is how long a webhook-set "busy" is trusted when ActiveCalls is
// not available; it protects against a missed end-of-call event.
const BusyTimeout = 2 * time.Hour

// Poller syncs 3CX presence to the lamps of the users in the database.
type Poller struct {
	TX       *ThreeCX
	Store    Store
	Lamp     Applier
	Interval time.Duration
	// Custom maps lowercase 3CX profile names to a status (e.g. "custom 1" to "lunch").
	Custom map[string]string
	// RefreshEvery is how often an unchanged lamp is switched off for
	// ResetPause and then switched on again, to reset the Luxafor timer
	// (a color stays on for at most 4 hours). 0 disables the refresh.
	RefreshEvery time.Duration
	ResetPause   time.Duration

	Now         func() time.Time // for tests; defaults to time.Now
	warnedCalls bool
	lastSent    map[string]time.Time
}

func (p *Poller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Run polls until ctx is cancelled.
func (p *Poller) Run(ctx context.Context) {
	t := time.NewTicker(p.Interval)
	defer t.Stop()
	for {
		if err := p.Tick(ctx); err != nil {
			log.Printf("3cx poll: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (p *Poller) pause(ctx context.Context) {
	if p.ResetPause <= 0 {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(p.ResetPause):
	}
}

// Tick performs a single sync. The lamp is updated before the status is
// stored, so a failed update is retried on the next tick.
//
// Without ActiveCalls rights, calls are reported by the webhook (route B):
// a user whose status is "busy" is then left alone until the webhook sends a
// new status, or until BusyTimeout has passed.
func (p *Poller) Tick(ctx context.Context) error {
	if p.lastSent == nil {
		p.lastSent = map[string]time.Time{}
	}
	pres, err := p.TX.Users(ctx)
	if err != nil {
		return err
	}
	callsKnown := true
	busy, err := p.TX.ActiveCalls(ctx)
	if err != nil {
		if !errors.Is(err, ErrForbidden) {
			return err
		}
		if !p.warnedCalls {
			log.Printf("3cx: geen rechten voor ActiveCalls; gesprekken (busy) komen via de webhook")
			p.warnedCalls = true
		}
		callsKnown = false
		busy = map[string]bool{}
	}
	byExt := map[string]PresenceUser{}
	for _, u := range pres {
		byExt[u.Number] = u
	}
	ours, err := p.Store.ListUsers(ctx)
	if err != nil {
		return err
	}
	for _, u := range ours {
		pu, ok := byExt[u.Extension]
		if !ok {
			continue
		}
		var want string
		if !callsKnown && u.Status == "busy" && p.now().Sub(u.UpdatedAt) < BusyTimeout {
			want = "busy" // set by the webhook, keep it
		} else {
			want = StatusFor(pu, busy[u.Extension], p.Custom)
		}
		changed := want != u.Status
		due := !changed && want != "offline" && p.RefreshEvery > 0 &&
			p.now().Sub(p.lastSent[u.Extension]) >= p.RefreshEvery
		if !changed && !due {
			continue
		}
		full, err := p.Store.UserByExtension(ctx, u.Extension)
		if err != nil {
			log.Printf("3cx poll: %s: %v", u.Extension, err)
			continue
		}
		if due {
			// Switch off briefly to reset the timer of the lamp.
			if err := p.Lamp.Apply(ctx, full.LampURL, full.LampKey, Color{Clear: true}); err != nil {
				log.Printf("3cx poll: lamp %s: %v", u.Extension, err)
				continue
			}
			p.pause(ctx)
		}
		if err := p.Lamp.Apply(ctx, full.LampURL, full.LampKey, ColorFor(want)); err != nil {
			log.Printf("3cx poll: lamp %s: %v", u.Extension, err)
			continue
		}
		p.lastSent[u.Extension] = p.now()
		if changed {
			if err := p.Store.SetStatus(ctx, full.ID, want); err != nil {
				log.Printf("3cx poll: %s: %v", u.Extension, err)
			}
		}
	}
	return nil
}
