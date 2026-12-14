package boxes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/store"
)

func newTestPool(t *testing.T) (*fakeHost, *store.Store, *Pool) {
	t.Helper()
	host, client := newFakeHost(t)
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	pool := New(db, client)
	pool.Target, pool.Burst, pool.Ceiling = 2, 3, 4
	pool.Wait = 2 * time.Second

	n := 0
	pool.Nonce = func() (string, error) {
		n++
		return fmt.Sprintf("%012d", n), nil
	}

	host.onStart = func(vmid int, name string) {
		_, nonce, ok := DefaultNames.Split(name)
		if !ok {
			return
		}
		_, _, _ = db.BoxReady(name, nonce, fmt.Sprintf("192.168.1.%d", vmid-9240))
	}
	return host, db, pool
}

func warm(t *testing.T, db *store.Store, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ready, err := db.BoxesIn(store.BoxReady)
		if err != nil {
			t.Fatal(err)
		}
		if len(ready) >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d boxes are ready, wanted %d", len(ready), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTheJanitorMintsUpToTheTargetAndStops(t *testing.T) {
	host, db, pool := newTestPool(t)
	ctx := context.Background()
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	warm(t, db, 2)

	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	live, err := db.LiveBoxes()
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 2 {
		t.Fatalf("the pool holds %d boxes, wanted the target of 2", len(live))
	}

	for _, box := range live {
		if box.VMID < DefaultNames.First || box.VMID > DefaultNames.Last {
			t.Errorf("box %d is outside %d–%d", box.VMID, DefaultNames.First, DefaultNames.Last)
		}
		if !host.has(box.VMID) {
			t.Errorf("the ledger has box %d and the host does not", box.VMID)
		}
	}
}

func TestALeaseIsInstantWhenABoxIsWarm(t *testing.T) {
	_, db, pool := newTestPool(t)
	ctx := context.Background()
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	warm(t, db, 2)

	started := time.Now()
	box, err := pool.Lease(ctx, "t1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > time.Second {
		t.Errorf("a warm lease took %s", took)
	}
	if box.State != store.BoxLeased || box.StepID != "s1" || box.Address == "" {
		t.Fatalf("the leased box is %+v", box)
	}
}

func TestAnEmptyPoolMintsOneAndWaitsForIt(t *testing.T) {
	_, db, pool := newTestPool(t)
	pool.Target = 0
	box, err := pool.Lease(context.Background(), "t1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if box.State != store.BoxLeased {
		t.Fatalf("the cold lease is %+v", box)
	}
	live, err := db.LiveBoxes()
	if err != nil {
		t.Fatal(err)
	}

	if len(live) != 1 {
		t.Fatalf("a cold lease made %d boxes", len(live))
	}
}

func TestTheBurstIsWhereALeaseStops(t *testing.T) {
	_, db, pool := newTestPool(t)
	pool.Target, pool.Burst = 0, 2
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := pool.Lease(ctx, "t1", fmt.Sprintf("s%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := pool.Lease(ctx, "t1", "s3")
	if !errors.Is(err, ErrNoBox) {
		t.Fatalf("a third lease past the burst answered %v", err)
	}
	live, err := db.LiveBoxes()
	if err != nil || len(live) != 2 {
		t.Fatalf("the burst minted anyway: %+v %v", live, err)
	}
}

func TestAReleasedBoxIsDestroyedAndNeverReused(t *testing.T) {
	host, db, pool := newTestPool(t)
	ctx := context.Background()
	box, err := pool.Lease(ctx, "t1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Release(ctx, box.VMID, "the step finished"); err != nil {
		t.Fatal(err)
	}
	if host.has(box.VMID) {
		t.Fatalf("box %d is still on the host", box.VMID)
	}
	buried, err := db.GetBox(box.VMID)
	if err != nil {
		t.Fatal(err)
	}
	if buried.State != store.BoxGone || buried.Died == "" {
		t.Fatalf("a released box is %+v", buried)
	}

	if !happened(t, db, EventBoxDestroyed) {
		t.Error("nothing on the record says the box was destroyed")
	}
}

func TestADestroyTheLastProcessDidNotFinishIsFinished(t *testing.T) {
	host, db, pool := newTestPool(t)
	ctx := context.Background()
	box, err := pool.Lease(ctx, "t1", "s1")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.ReleasingBox(box.VMID, "the step finished"); err != nil {
		t.Fatal(err)
	}
	pool.Target = 0
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if host.has(box.VMID) {
		t.Fatalf("box %d survived the janitor", box.VMID)
	}
	buried, err := db.GetBox(box.VMID)
	if err != nil || buried.State != store.BoxGone {
		t.Fatalf("the interrupted destroy left %+v %v", buried, err)
	}
}

func TestABoxThatNeverAnnouncedItselfIsGivenUpOn(t *testing.T) {
	host, db, pool := newTestPool(t)
	ctx := context.Background()

	host.onStart = nil
	pool.Target = 1
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	minting, err := db.BoxesIn(store.BoxMinting)
	if err != nil || len(minting) != 1 {
		t.Fatalf("the pool minted %+v %v", minting, err)
	}

	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if live, _ := db.LiveBoxes(); len(live) != 1 {
		t.Fatalf("the pool minted past the silent box: %+v", live)
	}

	pool.Target = 0
	pool.Now = func() time.Time { return time.Now().Add(MintPatience + time.Minute) }
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	dead, err := db.GetBox(minting[0].VMID)
	if err != nil {
		t.Fatal(err)
	}
	if dead.State != store.BoxGone {
		t.Fatalf("the silent box is %+v", dead)
	}
	if host.has(minting[0].VMID) {
		t.Error("the silent box is still on the host")
	}

	if !strings.Contains(dead.Note, "running") {
		t.Errorf("the note says %q", dead.Note)
	}
}

func TestTheSweepNamesBothKindsOfOrphanAndKillsNeither(t *testing.T) {
	host, db, pool := newTestPool(t)
	ctx := context.Background()
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	warm(t, db, 2)
	live, err := db.LiveBoxes()
	if err != nil {
		t.Fatal(err)
	}

	if err := pool.Client.Clone(ctx, 9350, DefaultNames.Name(9350, "abcdef012345"), ""); err != nil {
		t.Fatal(err)
	}
	// Neither of these is this server's to name: another VM in the pool, and
	// a gate lane's box.
	if err := pool.Client.Clone(ctx, 9398, "somebody-elses-vm", ""); err != nil {
		t.Fatal(err)
	}
	if err := pool.Client.Clone(ctx, 9400, "errata-gate-4105-9400-abcdef012345", ""); err != nil {
		t.Fatal(err)
	}

	vanished := live[0].VMID
	if err := pool.Client.Destroy(ctx, vanished); err != nil {
		t.Fatal(err)
	}

	unowned, missing, err := pool.Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(unowned) != 1 || unowned[0] != 9350 {
		t.Errorf("the unowned side is %v", unowned)
	}
	if len(missing) != 1 || missing[0] != vanished {
		t.Errorf("the missing side is %v", missing)
	}
	for _, vmid := range []int{9350, 9398, 9400} {
		if !host.has(vmid) {
			t.Errorf("the sweep destroyed %d", vmid)
		}
	}
	if !happened(t, db, EventBoxOrphan) {
		t.Error("the orphans are not on the record")
	}
}

func happened(t *testing.T, db *store.Store, kind string) bool {
	t.Helper()
	events, err := db.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == kind {
			return true
		}
	}
	return false
}

func TestABoxTheHostLostIsBuriedAndReplaced(t *testing.T) {
	host, db, pool := newTestPool(t)
	ctx := context.Background()
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	ready, _ := db.BoxesIn(store.BoxReady)
	if len(ready) != 2 {
		t.Fatalf("%d boxes warm before the loss", len(ready))
	}
	lost := ready[0]
	host.kill(lost.VMID)
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}

	gone, _ := db.BoxesIn(store.BoxGone)
	buried := false
	for _, box := range gone {
		if box.Name == lost.Name && strings.Contains(box.Note, "no longer has it") {
			buried = true
		}
	}
	if !buried {
		t.Fatalf("no buried row for %s among %d gone", lost.Name, len(gone))
	}

	ready, _ = db.BoxesIn(store.BoxReady)
	if len(ready) != 2 {
		t.Fatalf("%d boxes warm after the loss — the hole was not refilled", len(ready))
	}
}

func TestAVMIDTheHostRefusesToCloneIntoIsPassedOver(t *testing.T) {
	host, db, pool := newTestPool(t)
	first := DefaultNames.First
	host.leftover = map[int]bool{first: true}
	ctx := context.Background()

	if _, err := pool.mintOne(ctx); err == nil ||
		!strings.Contains(err.Error(), "dataset already exists") {
		t.Fatalf("the first mint answered %v, want the host's refusal", err)
	}
	box, err := pool.mintOne(ctx)
	if err != nil {
		t.Fatalf("the second mint: %v", err)
	}
	if box.VMID != first+1 {
		t.Fatalf("the second mint took %d, want %d past the refused %d", box.VMID, first+1, first)
	}
	if live, _ := db.LiveBoxes(); len(live) != 1 || live[0].VMID != first+1 {
		t.Fatalf("the live boxes are %+v", live)
	}
}
