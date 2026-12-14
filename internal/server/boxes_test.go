package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/boxes"
)

func TestABoxAnnouncesItselfWithNoToken(t *testing.T) {
	c := newClient(t)
	box, err := c.store.MintBox(9300, boxes.DefaultNames.Name(9300, "abcdef012345"), "abcdef012345", "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0")
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"name": box.Name, "address": "192.168.1.60"}
	if status := c.postNoToken(boxes.ReadyPath, body); status != http.StatusOK {
		t.Fatalf("the announcement answered %d", status)
	}
	ready, err := c.store.GetBox(9300)
	if err != nil {
		t.Fatal(err)
	}
	if ready.State != "ready" || ready.Address != "192.168.1.60" {
		t.Fatalf("the box is %+v", ready)
	}
}

func TestAGateLanesServerBelievesOnlyItsOwnBoxes(t *testing.T) {
	c := newClient(t)
	lane := boxes.Names{Prefix: "errata-gate-4105-", First: 9404, Last: 9407}
	c.server.ctx.Boxes = boxes.New(c.store, boxes.NewClient(boxes.Config{
		URL: "https://192.0.2.9:8006", TokenSecret: "s3cret",
		Home: "http://192.168.1.43:4105", Names: lane}))
	const token = "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"
	for vmid, name := range map[int]string{
		9404: lane.Name(9404, "abcdef012345"),
		9300: boxes.DefaultNames.Name(9300, "abcdef012345"),
	} {
		if _, err := c.store.MintBox(vmid, name, "abcdef012345", token); err != nil {
			t.Fatal(err)
		}
	}
	status, answer := c.postNoTokenFor(boxes.ReadyPath,
		map[string]any{"name": lane.Name(9404, "abcdef012345"), "address": "192.168.1.60"})
	if status != http.StatusOK || answer["exec_token"] != token {
		t.Fatalf("the lane's own box was answered %d: %v", status, answer)
	}
	status, _ = c.postNoTokenFor(boxes.ReadyPath,
		map[string]any{"name": boxes.DefaultNames.Name(9300, "abcdef012345"), "address": "192.168.1.61"})
	if status == http.StatusOK {
		t.Fatal("the lane believed a live box's name")
	}
}

func TestTheAnnouncementIsAnsweredWithTheBoxsExecTokenOnce(t *testing.T) {
	c := newClient(t)
	const token = "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"
	box, err := c.store.MintBox(9300, boxes.DefaultNames.Name(9300, "abcdef012345"), "abcdef012345", token)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"name": box.Name, "address": "192.168.1.60"}
	status, answer := c.postNoTokenFor(boxes.ReadyPath, body)
	if status != http.StatusOK {
		t.Fatalf("the announcement answered %d", status)
	}
	if answer["exec_token"] != token {
		t.Fatalf("the answer carried %v", answer["exec_token"])
	}

	status, answer = c.postNoTokenFor(boxes.ReadyPath, body)
	if status != http.StatusOK || answer["ok"] != true {
		t.Fatalf("the second announcement answered %d: %v", status, answer)
	}
	if _, told := answer["exec_token"]; told {
		t.Errorf("the retry was told %v", answer["exec_token"])
	}

	if _, taken, err := c.store.LeaseBox("t1", "s1"); err != nil || !taken {
		t.Fatalf("the lease: %v %v", taken, err)
	}
	status, answer = c.postNoTokenFor(boxes.ReadyPath, body)
	if status != http.StatusOK || answer["ok"] != true {
		t.Fatalf("the leased box's announcement answered %d: %v", status, answer)
	}
	if _, told := answer["exec_token"]; told {
		t.Errorf("a leased box was told %v", answer["exec_token"])
	}

	status, _ = c.postNoTokenFor(boxes.ReadyPath,
		map[string]any{"name": "somebody-elses-vm", "address": "192.168.1.61"})
	if status == http.StatusOK {
		t.Error("a box nothing minted was answered")
	}
}

func TestTheBridgeBinaryIsServedWithoutAToken(t *testing.T) {
	c := newClient(t)
	binary := filepath.Join(t.TempDir(), "errata")
	if err := os.WriteFile(binary, []byte("\x7fELF this is the bridge"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(boxes.EnvBridgeBin, binary)

	req := httptest.NewRequest(http.MethodGet, boxes.BridgePath, nil)
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("the bridge route answered %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "this is the bridge") {
		t.Errorf("the route served %q", rec.Body.String())
	}

	t.Setenv(boxes.EnvBridgeBin, filepath.Join(t.TempDir(), "nothing"))
	rec = httptest.NewRecorder()
	c.server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, boxes.BridgePath, nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a server with no bridge answered %d", rec.Code)
	}
}

func TestOnlyABoxThisServerMintedIsBelieved(t *testing.T) {
	c := newClient(t)
	if _, err := c.store.MintBox(9300, boxes.DefaultNames.Name(9300, "abcdef012345"), "abcdef012345", "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{

		boxes.DefaultNames.Name(9300, "000000000000"),

		boxes.DefaultNames.Name(9401, "abcdef012345"),

		"somebody-elses-vm",
	} {
		body := map[string]any{"name": name, "address": "192.168.1.60"}
		if status := c.postNoToken(boxes.ReadyPath, body); status == http.StatusOK {
			t.Errorf("%q was believed", name)
		}
	}
	box, err := c.store.GetBox(9300)
	if err != nil {
		t.Fatal(err)
	}
	if box.State != "minting" {
		t.Fatalf("the box is %+v", box)
	}
}

func (c *client) postNoTokenFor(path string, body any) (int, map[string]any) {
	c.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		c.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	answer := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &answer)
	return rec.Code, answer
}

func (c *client) postNoToken(path string, body any) int {
	c.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		c.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	return rec.Code
}
