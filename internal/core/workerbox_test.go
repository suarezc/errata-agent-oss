package core

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"

	"errata-agent/internal/boxes"
	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

// storePool leases a box row to a channel at its first session, as the pool does.
type storePool struct {
	db *store.Store

	mu       sync.Mutex
	minted   int
	channels []string
	released []int
}

type quietBox struct{}

func (quietBox) Run(context.Context, string, int) (boxes.Result, error) {
	return boxes.Result{Stdout: "3 page.txt"}, nil
}

func (quietBox) Put(context.Context, string, string) error { return nil }

func (p *storePool) Session(_ context.Context, channel string) (boxes.Session, boxes.Revival, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, held, _ := p.db.BoxOfChannel(channel); !held {
		if _, err := p.lease(channel); err != nil {
			return nil, boxes.Revival{}, err
		}
	}
	return quietBox{}, boxes.Revival{}, nil
}

func (p *storePool) lease(channel string) (store.Box, error) {
	p.minted++
	vmid := 9300 + p.minted
	nonce := fmt.Sprintf("%012x", vmid)
	name := boxes.DefaultNames.Name(vmid, nonce)
	if _, err := p.db.MintBox(vmid, name, nonce, "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"); err != nil {
		return store.Box{}, err
	}
	if _, _, err := p.db.BoxReady(name, nonce, "192.168.1.60"); err != nil {
		return store.Box{}, err
	}
	box, taken, err := p.db.LeaseBoxTo(channel, "", "")
	if err != nil || !taken {
		return store.Box{}, fmt.Errorf("the lease: %v %v", taken, err)
	}
	p.channels = append(p.channels, channel)
	return box, nil
}

func (p *storePool) Release(_ context.Context, vmid int, why string) error {
	p.mu.Lock()
	p.released = append(p.released, vmid)
	p.mu.Unlock()
	_, err := p.db.ReleasingBox(vmid, why)
	return err
}

func (p *storePool) seen() ([]string, []int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.channels), slices.Clone(p.released)
}

func TestAWorkerRunsCommandsOnABoxOfItsOwnThatIsDestroyedWhenItIsDismissed(t *testing.T) {
	was := schema.OfferingBox()
	defer schema.OfferBox(was)
	schema.OfferBox(true)

	const counted = "The page has 3 lines."
	c := loopWith(t, browser.NewFake(),
		model.MockRule{When: "count the page", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"The page","brief":"count the lines of page.txt"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "On it."},
		model.MockRule{When: "parked acts=", Unless: `name="dismiss"`, Times: 1,
			Call: model.Calls(schema.DismissTool, `{"worker":"{{worker}}"}`)},
		model.MockRule{When: `name="dismiss"`, Times: 1, Call: tellCall(counted)},
		model.MockRule{When: `name="dismiss"`, Times: 1, Reply: ""},

		model.MockRule{When: "<brief>\nThe page", Unless: `name="bash"`, Times: 1,
			Call: model.Calls(schema.Bash, `{"command":"wc -l page.txt","timeout_seconds":null}`)},
		model.MockRule{When: `name="bash"`, Times: 1, Reply: counted},
	)
	pool := &storePool{db: c.Store}
	c.Runner.Boxes = pool

	span, err := c.Store.CreateTask("count the page", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the loop to let the worker go", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepDone
	})
	c.Wait()

	channels, released := pool.seen()
	if !slices.Equal(channels, []string{runner.WorkerChannel(worker.ID)}) {
		t.Fatalf("boxes were leased to %v, want only the worker's own", channels)
	}
	if len(released) != 1 {
		t.Fatalf("released %v, want the worker's one box", released)
	}
	if !hasEvent(t, c, span.ID, runner.EventWorkerBoxFreed) {
		t.Error("nothing on the record says the worker's box was destroyed")
	}
}

func TestTheNextProcessDestroysTheBoxesWorkersLeftAndKeepsTheAgents(t *testing.T) {
	c := loop(t)
	pool := &storePool{db: c.Store}
	if _, err := pool.lease("channel/main.jsonl"); err != nil {
		t.Fatal(err)
	}
	left, err := pool.lease(runner.WorkerChannel("step-left"))
	if err != nil {
		t.Fatal(err)
	}

	next := New(c.Store, c.Models, nil)
	t.Cleanup(next.Wait)
	next.Runner.Boxes = pool
	next.Strand()

	if _, released := pool.seen(); !slices.Equal(released, []int{left.VMID}) {
		t.Errorf("released %v, want only the worker's box %d", released, left.VMID)
	}
	if _, held, _ := c.Store.BoxOfChannel("channel/main.jsonl"); !held {
		t.Error("the agent's box was let go")
	}
}
