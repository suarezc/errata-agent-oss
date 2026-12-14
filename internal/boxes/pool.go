package boxes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/store"
)

const (
	EventBoxMinted    = "box.minted"
	EventBoxReady     = "box.ready"
	EventBoxLeased    = "box.leased"
	EventBoxDestroyed = "box.destroyed"

	EventBoxOrphan = "box.orphan"
)

const DefaultReconcile = 15 * time.Second

const LeaseWait = time.Minute

const MintPatience = 3 * time.Minute

var ErrNoBox = errors.New("no box")

type Pool struct {
	Store  *store.Store
	Client *Client

	Target, Burst, Ceiling int

	Nonce     func() (string, error)
	ExecToken func() (string, error)
	Now       func() time.Time

	Wait time.Duration

	Dial func(store.Box, string) (Session, error)

	ReviveWait time.Duration

	minting sync.Mutex
	// clashed holds the VMIDs whose clone the host refused, under minting. A
	// leftover disk on the host refuses every clone into that id.
	clashed map[int]bool

	reviving sync.Mutex
	channels map[string]*sync.Mutex
	expected map[string]time.Time
}

func New(db *store.Store, client *Client) *Pool {
	target := client.Config.Target
	if target == 0 {
		target = DefaultTarget
	}
	ceiling := client.Config.Ceiling
	if ceiling == 0 {
		ceiling = DefaultCeiling
	}
	return &Pool{Store: db, Client: client, Target: target,
		Burst: DefaultBurst, Ceiling: ceiling}
}

func (p *Pool) Names() Names { return p.Client.Config.Names.orDefault() }

func (p *Pool) Lease(ctx context.Context, taskID, stepID string) (store.Box, error) {
	return p.LeaseTo(ctx, "", taskID, stepID)
}

func (p *Pool) LeaseTo(ctx context.Context, channel, taskID, stepID string) (store.Box, error) {
	if box, taken, err := p.Store.LeaseBoxTo(channel, taskID, stepID); err != nil {
		return store.Box{}, err
	} else if taken {
		p.note(EventBoxLeased, box, map[string]any{"warm": true})
		go p.refill(context.WithoutCancel(ctx))
		return box, nil
	}

	if err := p.roomForLease(); err != nil {
		return store.Box{}, err
	}
	if _, err := p.mintOne(ctx); err != nil {
		return store.Box{}, err
	}
	deadline := time.Now().Add(p.wait())
	for {
		box, taken, err := p.Store.LeaseBoxTo(channel, taskID, stepID)
		if err != nil {
			return store.Box{}, err
		}
		if taken {
			p.note(EventBoxLeased, box, map[string]any{"warm": false})
			return box, nil
		}
		if time.Now().After(deadline) {
			return store.Box{}, fmt.Errorf("%w: nothing announced itself in %s", ErrNoBox, p.wait())
		}
		select {
		case <-ctx.Done():
			return store.Box{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (p *Pool) Channel(ctx context.Context, channel string) (store.Box, error) {
	if strings.TrimSpace(channel) == "" {
		return store.Box{}, fmt.Errorf("%w: a shell is leased to a conversation, "+
			"and this one has no name", ErrNoBox)
	}
	box, held, err := p.Store.BoxOfChannel(channel)
	if err != nil {
		return store.Box{}, err
	}
	if held {
		return box, nil
	}
	return p.LeaseTo(ctx, channel, "", "")
}

func (p *Pool) Release(ctx context.Context, vmid int, why string) error {
	taken, err := p.Store.ReleasingBox(vmid, why)
	if err != nil {
		return err
	}
	if !taken {
		return nil
	}
	return p.destroy(ctx, vmid, why)
}

func (p *Pool) Reconcile(ctx context.Context) error {
	destroying, err := p.Store.BoxesIn(store.BoxDestroying)
	if err != nil {
		return err
	}
	for _, box := range destroying {

		_ = p.destroy(ctx, box.VMID, box.Note)
	}
	if err := p.reapStale(ctx); err != nil {
		return err
	}
	if err := p.bury(ctx); err != nil {
		return err
	}
	return p.refill(ctx)
}

func (p *Pool) bury(ctx context.Context) error {
	_, missing, err := p.Sweep(ctx)
	if err != nil {
		return err
	}
	for _, vmid := range missing {
		box, err := p.Store.GetBox(vmid)
		if err != nil || box.State == store.BoxMinting {
			continue
		}
		why := "the host no longer has it"
		if err := p.Store.BuryBox(vmid, why); err != nil {
			return err
		}
		p.note(EventBoxDestroyed, box, map[string]any{"why": why})
	}
	return nil
}

func (p *Pool) reapStale(ctx context.Context) error {
	minting, err := p.Store.BoxesIn(store.BoxMinting)
	if err != nil {
		return err
	}
	for _, box := range minting {
		born, err := time.Parse(bornLayout, box.Born)
		if err != nil || p.now().Sub(born) < MintPatience {
			continue
		}
		status, statusErr := p.Client.Status(ctx, box.VMID)
		if statusErr != nil {
			status = statusErr.Error()
		}
		why := "it never announced itself; the host says " + status
		if taken, err := p.Store.ReleasingBox(box.VMID, why); err != nil || !taken {
			continue
		}
		_ = p.destroy(ctx, box.VMID, why)
	}
	return nil
}

const bornLayout = "2006-01-02T15:04:05.000Z"

func (p *Pool) ReconcileEvery(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = DefaultReconcile
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = p.Reconcile(ctx)
		}
	}
}

func (p *Pool) Sweep(ctx context.Context) (unowned []int, missing []int, err error) {
	members, err := p.Client.Pool(ctx)
	if err != nil {
		return nil, nil, err
	}
	live, err := p.Store.LiveBoxes()
	if err != nil {
		return nil, nil, err
	}
	ours := map[int]store.Box{}
	for _, box := range live {
		ours[box.VMID] = box
	}
	// The pool on the host also holds other servers' boxes: live's and each
	// gate lane's. Only the ones this server's names hold are its orphans.
	onHost := map[int]bool{}
	for _, member := range members {
		onHost[member.VMID] = true
		if _, known := ours[member.VMID]; !known && p.Names().Holds(member) {
			unowned = append(unowned, member.VMID)
			_ = p.Store.Append(EventBoxOrphan, store.EventIDs{}, map[string]any{
				"vmid": member.VMID, "name": member.Name, "side": "host",
			})
		}
	}
	for _, box := range live {
		if onHost[box.VMID] {
			continue
		}
		missing = append(missing, box.VMID)
		_ = p.Store.Append(EventBoxOrphan, store.EventIDs{}, map[string]any{
			"vmid": box.VMID, "name": box.Name, "state": string(box.State), "side": "ledger",
		})
	}
	return unowned, missing, nil
}

func (p *Pool) refill(ctx context.Context) error {
	for {
		short, err := p.shortfall()
		if err != nil || short <= 0 {
			return err
		}
		if _, err := p.mintOne(ctx); err != nil {
			return err
		}
	}
}

func (p *Pool) shortfall() (int, error) {
	live, err := p.Store.LiveBoxes()
	if err != nil {
		return 0, err
	}
	warm, alive := 0, 0
	for _, box := range live {
		if box.State != store.BoxDestroying {
			alive++
		}
		if box.State == store.BoxMinting || box.State == store.BoxReady {
			warm++
		}
	}
	short := p.Target - warm
	if room := p.Ceiling - alive; short > room {
		short = room
	}
	return short, nil
}

func (p *Pool) roomForLease() error {
	live, err := p.Store.LiveBoxes()
	if err != nil {
		return err
	}
	leased, alive := 0, 0
	for _, box := range live {
		if box.State == store.BoxLeased {
			leased++
		}
		if box.State != store.BoxDestroying {
			alive++
		}
	}
	if leased >= p.Burst {
		return fmt.Errorf("%w: %d boxes are leased, which is the burst", ErrNoBox, leased)
	}
	if alive >= p.Ceiling {
		return fmt.Errorf("%w: %d boxes are alive, which is the ceiling", ErrNoBox, alive)
	}
	return nil
}

func (p *Pool) mintOne(ctx context.Context) (store.Box, error) {
	p.minting.Lock()
	defer p.minting.Unlock()
	vmid, err := p.freeVMID(ctx)
	if err != nil {
		return store.Box{}, err
	}
	nonce, err := p.nonce()
	if err != nil {
		return store.Box{}, err
	}

	execToken, err := p.execToken()
	if err != nil {
		return store.Box{}, err
	}
	name := p.Names().Name(vmid, nonce)
	box, err := p.Store.MintBox(vmid, name, nonce, execToken)
	if err != nil {
		return store.Box{}, err
	}

	description := fmt.Sprintf("errata worker box, minted %s", box.Born)
	if err := p.Client.Clone(ctx, vmid, name, description); err != nil {
		_ = p.Store.BuryBox(vmid, "the clone failed: "+err.Error())
		if p.clashed == nil {
			p.clashed = map[int]bool{}
		}
		p.clashed[vmid] = true
		return store.Box{}, err
	}
	if err := p.Client.Place(ctx, vmid); err != nil {
		_, _ = p.Store.ReleasingBox(vmid, "its network could not be set: "+err.Error())
		_ = p.destroy(ctx, vmid, "its network could not be set")
		return store.Box{}, err
	}
	if err := p.Client.Harden(ctx, vmid); err != nil {
		_, _ = p.Store.ReleasingBox(vmid, "onboot and the firewall could not be set: "+err.Error())
		_ = p.destroy(ctx, vmid, "onboot and the firewall could not be set")
		return store.Box{}, err
	}
	if err := p.Client.Start(ctx, vmid); err != nil {
		_, _ = p.Store.ReleasingBox(vmid, "it would not start: "+err.Error())
		_ = p.destroy(ctx, vmid, "it would not start")
		return store.Box{}, err
	}
	p.note(EventBoxMinted, box, nil)
	return box, nil
}

func (p *Pool) freeVMID(ctx context.Context) (int, error) {
	taken := map[int]bool{}
	live, err := p.Store.LiveBoxes()
	if err != nil {
		return 0, err
	}
	for _, box := range live {
		taken[box.VMID] = true
	}
	members, err := p.Client.Pool(ctx)
	if err != nil {
		return 0, err
	}
	for _, member := range members {
		taken[member.VMID] = true
	}
	names := p.Names()
	retry := 0
	for vmid := names.First; vmid <= names.Last; vmid++ {
		switch {
		case taken[vmid]:
		case p.clashed[vmid]:
			if retry == 0 {
				retry = vmid
			}
		default:
			return vmid, nil
		}
	}
	if retry != 0 {
		return retry, nil
	}
	return 0, fmt.Errorf("every vmid from %d to %d is taken", names.First, names.Last)
}

func (p *Pool) destroy(ctx context.Context, vmid int, why string) error {
	box, _ := p.Store.GetBox(vmid)

	_ = p.Client.Stop(ctx, vmid)
	if err := p.Client.Destroy(ctx, vmid); err != nil {
		return err
	}
	if err := p.Store.BuryBox(vmid, why); err != nil {
		return err
	}
	p.note(EventBoxDestroyed, box, map[string]any{"why": why})
	return nil
}

func (p *Pool) note(kind string, box store.Box, extra map[string]any) {
	payload := map[string]any{"vmid": box.VMID, "state": string(box.State)}
	for name, value := range extra {
		payload[name] = value
	}
	ids := store.EventIDs{TaskID: box.TaskID, StepID: box.StepID}
	_ = p.Store.Append(kind, ids, payload)
}

func (p *Pool) nonce() (string, error) {
	if p.Nonce != nil {
		return p.Nonce()
	}
	return NewNonce()
}

func (p *Pool) execToken() (string, error) {
	if p.ExecToken != nil {
		return p.ExecToken()
	}
	return NewExecToken()
}

func (p *Pool) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Pool) wait() time.Duration {
	if p.Wait > 0 {
		return p.Wait
	}
	return LeaseWait
}
