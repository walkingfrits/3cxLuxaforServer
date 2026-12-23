package services

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"
)

// Applier sets the lamp color (implemented by LampClient).
type Applier interface {
	Apply(ctx context.Context, url, key string, col Color) error
}

// BusyTimeout is how long a webhook-set "busy" is trusted when /callcontrol is
// not available; it protects against a missed end-of-call event.
const BusyTimeout = 2 * time.Hour

// blinkColor is the "on" color while a call is ringing.
var blinkColor = Color{R: 255, G: 200, B: 0}

type blinker struct {
	cancel context.CancelFunc
	done   chan struct{}
}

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
	// BlinkEvery is the on/off period while a call is ringing (default 600ms).
	BlinkEvery time.Duration

	Now         func() time.Time // for tests; defaults to time.Now
	warnedCalls bool
	lastSent    map[string]time.Time

	mu       sync.Mutex
	blinkers map[string]*blinker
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

// startBlink makes the lamp of ext alternate between yellow and off until
// stopBlink is called.
func (p *Poller) startBlink(ctx context.Context, ext, url, key string) {
	p.stopBlink(ext)
	every := p.BlinkEvery
	if every <= 0 {
		every = 600 * time.Millisecond
	}
	bctx, cancel := context.WithCancel(ctx)
	b := &blinker{cancel: cancel, done: make(chan struct{})}
	p.mu.Lock()
	if p.blinkers == nil {
		p.blinkers = map[string]*blinker{}
	}
	p.blinkers[ext] = b
	p.mu.Unlock()
	go func() {
		defer close(b.done)
		on := true
		for {
			col := Color{Clear: true}
			if on {
				col = blinkColor
			}
			if err := p.Lamp.Apply(bctx, url, key, col); err != nil && bctx.Err() == nil {
				log.Printf("3cx poll: lamp %s: %v", ext, err)
			}
			on = !on
			select {
			case <-bctx.Done():
				return
			case <-time.After(every):
			}
		}
	}()
}

// stopBlink stops the blink loop of ext and waits until it has finished, so
// no blink command can arrive after the next color.
func (p *Poller) stopBlink(ext string) {
	p.mu.Lock()
	b := p.blinkers[ext]
	delete(p.blinkers, ext)
	p.mu.Unlock()
	if b != nil {
		b.cancel()
		<-b.done
	}
}

// Tick performs a single sync. The lamp is updated before the status is
// stored, so a failed update is retried on the next tick.
//
// Without Call Control rights, calls are reported by the webhook (route B):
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
	calls, err := p.TX.CallStates(ctx)
	if err != nil {
		if !errors.Is(err, ErrForbidden) {
			return err
		}
		if !p.warnedCalls {
			log.Printf("3cx: geen toegang tot /callcontrol; gesprekken (busy) komen via de webhook")
			p.warnedCalls = true
		}
		callsKnown = false
		calls = map[string]string{}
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
			want = StatusFor(pu, calls[u.Extension], p.Custom)
		}
		changed := want != u.Status
		// A blinking lamp needs no refresh: it is switched every few hundred ms.
		due := !changed && want != "offline" && want != "ringing" && p.RefreshEvery > 0 &&
			p.now().Sub(p.lastSent[u.Extension]) >= p.RefreshEvery
		if !changed && !due {
			continue
		}
		full, err := p.Store.UserByExtension(ctx, u.Extension)
		if err != nil {
			log.Printf("3cx poll: %s: %v", u.Extension, err)
			continue
		}
		p.stopBlink(u.Extension)
		if want == "ringing" {
			p.startBlink(ctx, u.Extension, full.LampURL, full.LampKey)
		} else {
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
