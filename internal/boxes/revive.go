package boxes

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/store"
)

const (
	EventBoxDown     = "box.down"
	EventBoxStart    = "box.start"
	EventBoxUp       = "box.up"
	EventBoxReplaced = "box.replaced"
	EventBoxLost     = "box.lost"
)

const DefaultReviveWait = 90 * time.Second

const probeTimeout = 3 * time.Second

// A Revival holds what the server did when the leased box did not answer.
// The zero value means the box answered.
type Revival struct {
	VMID int

	Down string

	Started bool

	StartFailed string

	Replaced int

	Lost string

	Took time.Duration
}

func (r Revival) Happened() bool { return r.Down != "" }

type Prober interface {
	Alive(ctx context.Context) error
}

// Before a session is returned, the box's health route is probed. A box that
// does not answer is started again, and a box that does not come back is replaced.
func (p *Pool) Session(ctx context.Context, channel string) (Session, Revival, error) {
	unlock := p.lockChannel(channel)
	defer unlock()
	box, err := p.Channel(ctx, channel)
	if err != nil {
		return nil, Revival{}, err
	}
	session, err := p.answering(ctx, box)
	if err == nil {
		return session, Revival{}, nil
	}
	return p.revive(ctx, channel, box, err)
}

func (p *Pool) revive(ctx context.Context, channel string, box store.Box, down error) (Session, Revival, error) {
	began := time.Now()
	revival := Revival{VMID: box.VMID, Down: down.Error()}
	p.note(EventBoxDown, box, map[string]any{"channel": channel, "error": down.Error()})

	session, err := p.bringUp(ctx, box)
	if err == nil {
		revival.Started, revival.Took = true, time.Since(began)
		p.note(EventBoxUp, box, map[string]any{"waited_ms": revival.Took.Milliseconds()})
		return session, revival, nil
	}
	revival.StartFailed = err.Error()
	_ = p.Release(ctx, box.VMID, "it did not answer and did not come back: "+err.Error())

	fresh, session, err := p.replacement(ctx, channel)
	revival.Took = time.Since(began)
	if err != nil {
		revival.Lost = err.Error()
		p.note(EventBoxLost, box, map[string]any{"error": err.Error(),
			"took_ms": revival.Took.Milliseconds()})
		return nil, revival, err
	}
	revival.Replaced = fresh.VMID
	p.note(EventBoxReplaced, box, map[string]any{"new_vmid": fresh.VMID,
		"took_ms": revival.Took.Milliseconds()})
	return session, revival, nil
}

func (p *Pool) replacement(ctx context.Context, channel string) (store.Box, Session, error) {
	fresh, err := p.LeaseTo(ctx, channel, "", "")
	if err != nil {
		return store.Box{}, nil, err
	}
	if session, err := p.answering(ctx, fresh); err == nil {
		return fresh, session, nil
	}
	session, err := p.bringUp(ctx, fresh)
	if err != nil {
		_ = p.Release(ctx, fresh.VMID, "a replacement that did not answer: "+err.Error())
		return store.Box{}, nil, fmt.Errorf("the new box %d did not answer either: %w", fresh.VMID, err)
	}
	return fresh, session, nil
}

// During the wait, the box's next announcement is answered with a new exec
// token (Rearm), because a booted box has lost the token it kept in /run.
func (p *Pool) bringUp(ctx context.Context, box store.Box) (Session, error) {
	p.expect(box.Name)
	defer p.forget(box.Name)

	status, statusErr := p.Client.Status(ctx, box.VMID)
	if errors.Is(statusErr, ErrNoSuchVM) {
		p.note(EventBoxStart, box, map[string]any{"error": statusErr.Error()})
		return nil, fmt.Errorf("the host no longer has box %d", box.VMID)
	}
	if err := p.Client.Harden(ctx, box.VMID); err != nil {
		p.note(EventBoxStart, box, map[string]any{"error": err.Error()})
		return nil, fmt.Errorf("onboot and the firewall could not be set: %w", err)
	}
	if status == "running" {
		p.note(EventBoxStart, box, map[string]any{"already_running": true})
	} else if err := p.Client.Start(ctx, box.VMID); err != nil {
		p.note(EventBoxStart, box, map[string]any{"error": err.Error()})
		return nil, fmt.Errorf("Proxmox would not start it: %w", err)
	} else {
		p.note(EventBoxStart, box, nil)
	}

	deadline := time.Now().Add(p.reviveWait())
	for {
		current, err := p.Store.GetBox(box.VMID)
		if err == nil {
			if session, err := p.answering(ctx, current); err == nil {
				return session, nil
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("it did not answer within %s", p.reviveWait())
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (p *Pool) answering(ctx context.Context, box store.Box) (Session, error) {
	token, err := p.Store.BoxExecToken(box.Name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: box %d has no exec token", ErrNoSession, box.VMID)
	} else if err != nil {
		return nil, err
	}
	dial := Dial
	if p.Dial != nil {
		dial = p.Dial
	}
	session, err := dial(box, token)
	if err != nil {
		return nil, err
	}
	if prober, ok := session.(Prober); ok {
		probing, stop := context.WithTimeout(ctx, probeTimeout)
		defer stop()
		if err := prober.Alive(probing); err != nil {
			return nil, err
		}
	}
	return session, nil
}

// Rearm returns a token only during bringUp's wait, only for the name and nonce
// on the row, and only to a request from the address the box first announced.
func (p *Pool) Rearm(name, nonce, remote string) (string, bool) {
	p.reviving.Lock()
	deadline, expected := p.expected[name]
	if expected && time.Now().After(deadline) {
		delete(p.expected, name)
		expected = false
	}
	p.reviving.Unlock()
	if !expected {
		return "", false
	}
	vmid, _, named := p.Names().Split(name)
	if !named {
		return "", false
	}
	box, err := p.Store.GetBox(vmid)
	if err != nil || box.Name != name ||
		subtle.ConstantTimeCompare([]byte(box.Nonce), []byte(nonce)) != 1 {
		return "", false
	}
	if box.State != store.BoxReady && box.State != store.BoxLeased {
		return "", false
	}
	if from, at := hostOf(remote), hostOf(box.Address); from == "" || from != at {
		return "", false
	}
	token, err := p.execToken()
	if err != nil {
		return "", false
	}
	if err := p.Store.RearmBox(name, token); err != nil {
		return "", false
	}
	p.forget(name)
	p.note(EventBoxReady, box, map[string]any{"address": box.Address, "again": true})
	return token, true
}

func hostOf(address string) string {
	address = strings.TrimSpace(address)
	if strings.Contains(address, "://") {
		if parsed, err := url.Parse(address); err == nil {
			return parsed.Hostname()
		}
		return ""
	}
	if host, _, err := net.SplitHostPort(address); err == nil {
		return host
	}
	return address
}

func (p *Pool) expect(name string) {
	p.reviving.Lock()
	defer p.reviving.Unlock()
	if p.expected == nil {
		p.expected = map[string]time.Time{}
	}
	p.expected[name] = time.Now().Add(p.reviveWait())
}

func (p *Pool) forget(name string) {
	p.reviving.Lock()
	defer p.reviving.Unlock()
	delete(p.expected, name)
}

func (p *Pool) lockChannel(channel string) func() {
	p.reviving.Lock()
	if p.channels == nil {
		p.channels = map[string]*sync.Mutex{}
	}
	held := p.channels[channel]
	if held == nil {
		held = &sync.Mutex{}
		p.channels[channel] = held
	}
	p.reviving.Unlock()
	held.Lock()
	return held.Unlock
}

func (p *Pool) reviveWait() time.Duration {
	if p.ReviveWait > 0 {
		return p.ReviveWait
	}
	return DefaultReviveWait
}
