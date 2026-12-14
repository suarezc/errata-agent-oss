package store

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func mint(t *testing.T, s *Store, vmid int) Box {
	t.Helper()
	box, err := s.MintBox(vmid, "errata-box-9300-abcdef012345", "abcdef012345", "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0")
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestABoxIsOnTheLedgerBeforeTheHostIsAsked(t *testing.T) {
	s := openTestStore(t)
	box := mint(t, s, 9300)
	if box.State != BoxMinting || box.Born == "" {
		t.Fatalf("a minted box is %+v", box)
	}
	live, err := s.LiveBoxes()
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 || live[0].VMID != 9300 {
		t.Fatalf("the ledger holds %+v", live)
	}
}

func TestOnlyTheRightNonceMakesABoxReady(t *testing.T) {
	s := openTestStore(t)
	box := mint(t, s, 9300)

	if _, _, err := s.BoxReady(box.Name, "000000000000", "192.168.1.60"); err == nil {
		t.Fatal("a wrong nonce made a box ready")
	}
	if _, _, err := s.BoxReady("errata-box-9999-abcdef012345", "abcdef012345", ""); err == nil {
		t.Fatal("a name nothing minted made a box ready")
	}
	ready, announced, err := s.BoxReady(box.Name, box.Nonce, "192.168.1.60")
	if err != nil || !announced {
		t.Fatalf("the announcement: %v %v", announced, err)
	}
	if ready.State != BoxReady || ready.Address != "192.168.1.60" || ready.ReadyAt == "" {
		t.Fatalf("a ready box is %+v", ready)
	}

	if _, announced, err := s.BoxReady(box.Name, box.Nonce, "192.168.1.60"); err != nil || announced {
		t.Fatalf("the second announcement: %v %v", announced, err)
	}
}

func TestALeasedBoxAnnouncingAgainStaysLeased(t *testing.T) {
	s := openTestStore(t)
	box := mint(t, s, 9300)
	if _, _, err := s.BoxReady(box.Name, box.Nonce, "192.168.1.60"); err != nil {
		t.Fatal(err)
	}
	if _, taken, err := s.LeaseBox("t1", "s1"); err != nil || !taken {
		t.Fatalf("the lease: %v %v", taken, err)
	}

	again, announced, err := s.BoxReady(box.Name, box.Nonce, "192.168.1.60")
	if err != nil || announced {
		t.Fatalf("the second announcement: %v %v", announced, err)
	}
	if again.State != BoxLeased || again.StepID != "s1" {
		t.Fatalf("the box is %+v", again)
	}

	if err := s.BuryBox(box.VMID, "destroyed"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.BoxReady(box.Name, box.Nonce, "192.168.1.60"); err == nil {
		t.Fatal("a buried box announced itself")
	}
}

func TestTwoStepsAskingAtOnceTakeTwoBoxes(t *testing.T) {
	s := openTestStore(t)
	for _, vmid := range []int{9300, 9301} {
		nonce := "aaaaaaaaaaaa"
		if vmid == 9301 {
			nonce = "bbbbbbbbbbbb"
		}
		name := "errata-box-" + strconv.Itoa(vmid) + "-" + nonce
		if _, err := s.MintBox(vmid, name, nonce, "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.BoxReady(name, nonce, ""); err != nil {
			t.Fatal(err)
		}
	}
	first, taken, err := s.LeaseBox("t1", "s1")
	if err != nil || !taken {
		t.Fatalf("the first lease: %v %v", taken, err)
	}
	second, taken, err := s.LeaseBox("t1", "s2")
	if err != nil || !taken {
		t.Fatalf("the second lease: %v %v", taken, err)
	}
	if first.VMID == second.VMID {
		t.Fatalf("both steps took box %d", first.VMID)
	}
	if _, taken, err := s.LeaseBox("t1", "s3"); err != nil || taken {
		t.Fatalf("a third lease off an empty pool: %v %v", taken, err)
	}
	if second.StepID != "s2" || second.LeasedAt == "" {
		t.Fatalf("a leased box is %+v", second)
	}
}

func TestABuriedBoxKeepsItsRow(t *testing.T) {
	s := openTestStore(t)
	box := mint(t, s, 9300)
	taken, err := s.ReleasingBox(box.VMID, "the step finished")
	if err != nil || !taken {
		t.Fatalf("the release: %v %v", taken, err)
	}

	if taken, err := s.ReleasingBox(box.VMID, "again"); err != nil || taken {
		t.Fatalf("the second release: %v %v", taken, err)
	}
	if err := s.BuryBox(box.VMID, "destroyed"); err != nil {
		t.Fatal(err)
	}
	buried, err := s.GetBox(box.VMID)
	if err != nil {
		t.Fatal(err)
	}
	if buried.State != BoxGone || buried.Died == "" || buried.Note != "destroyed" {
		t.Fatalf("a buried box is %+v", buried)
	}
	live, err := s.LiveBoxes()
	if err != nil || len(live) != 0 {
		t.Fatalf("the buried box is still live: %+v %v", live, err)
	}
}

func TestAVMIDNothingMintedIsNotFound(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.GetBox(9300); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a box nothing minted answered %v", err)
	}
}

func TestABoxsExecTokenIsACredentialAndNotAColumn(t *testing.T) {
	s := openTestStore(t)
	box := mint(t, s, 9300)
	token, err := s.BoxExecToken(box.Name)
	if err != nil {
		t.Fatal(err)
	}
	if token == "" || strings.Contains(box.Name, token) {
		t.Fatalf("the box's token is %q and its name %q", token, box.Name)
	}
	if columns := boxColumnNames(t, s); columns["exec_token"] {
		t.Error("the boxes table still has an exec_token column")
	}

	for column, value := range boxRow(t, s, 9300) {
		if text, is := value.(string); is && strings.Contains(text, token) {
			t.Errorf("%s of the ledger carries the token", column)
		}
	}

	if _, err := s.BoxExecToken("errata-box-9999-abcdef012345"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a box nothing minted answered %v", err)
	}
}

func TestADatabaseWithTokensInTheColumnKeepsThem(t *testing.T) {
	dir := t.TempDir()
	old, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`ALTER TABLE boxes ADD COLUMN exec_token TEXT NOT NULL DEFAULT ''`,
		`INSERT INTO boxes (vmid, name, nonce, state, address, channel, exec_token, born, note)
		 VALUES (9300, 'errata-box-9300-abcdef012345', 'abcdef012345', 'leased',
		         '192.168.1.60', 'channel/main.jsonl', 'e0e0', '2026-09-18T00:00:00.000Z', '')`,
	} {
		if _, err := old.q.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	token, err := s.BoxExecToken("errata-box-9300-abcdef012345")
	if err != nil || token != "e0e0" {
		t.Fatalf("the migrated token is %q (%v)", token, err)
	}
	if columns := boxColumnNames(t, s); columns["exec_token"] {
		t.Error("the column was left on the ledger")
	}

	held, found, err := s.BoxOfChannel("channel/main.jsonl")
	if err != nil || !found || held.VMID != 9300 {
		t.Fatalf("the channel holds %+v (%v %v)", held, found, err)
	}
}

func boxColumnNames(t *testing.T, s *Store) map[string]bool {
	t.Helper()
	rows, err := s.q.Query(`SELECT name FROM pragma_table_info('boxes')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		columns[name] = true
	}
	return columns
}

func boxRow(t *testing.T, s *Store, vmid int) map[string]any {
	t.Helper()
	rows, err := s.q.Query(`SELECT * FROM boxes WHERE vmid = ?`, vmid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatalf("no box %d", vmid)
	}
	cells := make([]any, len(columns))
	for i := range cells {
		cells[i] = new(any)
	}
	if err := rows.Scan(cells...); err != nil {
		t.Fatal(err)
	}
	row := map[string]any{}
	for i, column := range columns {
		row[column] = *(cells[i].(*any))
	}
	return row
}

func TestAChannelsLeaseIsFoundAgainByTheChannel(t *testing.T) {
	s := openTestStore(t)
	box := mint(t, s, 9300)
	if _, _, err := s.BoxReady(box.Name, box.Nonce, "192.168.1.60"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.BoxOfChannel("channel/main.jsonl"); err != nil || found {
		t.Fatalf("a channel that has leased nothing holds %v (%v)", found, err)
	}
	leased, taken, err := s.LeaseBoxTo("channel/main.jsonl", "", "")
	if err != nil || !taken {
		t.Fatalf("the lease: %v %v", taken, err)
	}
	held, found, err := s.BoxOfChannel("channel/main.jsonl")
	if err != nil || !found || held.VMID != leased.VMID {
		t.Fatalf("the channel holds %+v (%v %v)", held, found, err)
	}

	if err := s.BuryBox(leased.VMID, "the host no longer has it"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.BoxOfChannel("channel/main.jsonl"); found {
		t.Fatal("a buried box is still the channel's")
	}

	if _, found, _ := s.BoxOfChannel(""); found {
		t.Fatal("the empty channel holds a box")
	}
}
