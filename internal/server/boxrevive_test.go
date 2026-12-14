package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/boxes"
	"errata-agent/internal/execd"
	"errata-agent/internal/store"
)

func TestABoxTheServerStartsAgainIsAnsweredWithANewToken(t *testing.T) {
	c := newClient(t)
	const first = "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"
	name := boxes.DefaultNames.Name(9300, "abcdef012345")
	if _, err := c.store.MintBox(9300, name, "abcdef012345", first); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.store.BoxReady(name, "abcdef012345", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if _, taken, err := c.store.LeaseBoxTo("channel/main.jsonl", "", ""); err != nil || !taken {
		t.Fatalf("the lease: %v %v", taken, err)
	}

	var mu sync.Mutex
	serving := ""
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if serving == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == execd.ExecPath && r.Header.Get("Authorization") != "Bearer "+serving {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "stdout": "ran"})
	}))
	defer daemon.Close()

	announce := func() {
		raw, _ := json.Marshal(map[string]any{"name": name, "address": "192.0.2.1"})
		req := httptest.NewRequest(http.MethodPost, boxes.ReadyPath, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "192.0.2.1:40000"
		rec := httptest.NewRecorder()
		c.server.ServeHTTP(rec, req)
		answer := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &answer)
		if token, _ := answer["exec_token"].(string); token != "" {
			mu.Lock()
			serving = token
			mu.Unlock()
		}
	}
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/status/current"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"status": "stopped"}})
		case strings.HasSuffix(r.URL.Path, "/config") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"net0": "virtio=BC:24:11:00:00:01,bridge=vmbr0"}})
		case strings.HasSuffix(r.URL.Path, "/firewall/rules") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
		case strings.HasSuffix(r.URL.Path, "/status/start"):
			go announce()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": nil})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": nil})
		}
	}))
	defer host.Close()

	pool := boxes.New(c.store, boxes.NewClient(boxes.Config{URL: host.URL,
		TokenID: "errata@pve!boxes", TokenSecret: "s3cret", Node: "proxmox",
		Home: "http://192.168.1.43:3839"}))
	pool.ReviveWait = 30 * time.Second
	pool.Dial = func(row store.Box, token string) (boxes.Session, error) {
		return boxes.Dial(store.Box{VMID: row.VMID, Address: daemon.URL}, token)
	}
	c.server.ctx.Boxes = pool

	session, revival, err := pool.Session(t.Context(), "channel/main.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if !revival.Started {
		t.Fatalf("revival = %+v", revival)
	}
	if _, err := session.Run(t.Context(), "true", 0); err != nil {
		t.Fatalf("the command did not run on the started box: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if token, _ := c.store.BoxExecToken(name); token == first || token != serving {
		t.Errorf("the server dials with %q; the box serves %q", token, serving)
	}
}

func TestAReadyBoxNobodyIsStartingIsToldNothing(t *testing.T) {
	c := newClient(t)
	name := boxes.DefaultNames.Name(9300, "abcdef012345")
	if _, err := c.store.MintBox(9300, name, "abcdef012345", "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.store.BoxReady(name, "abcdef012345", "192.168.1.60"); err != nil {
		t.Fatal(err)
	}
	c.server.ctx.Boxes = boxes.New(c.store, boxes.NewClient(boxes.Config{URL: "http://127.0.0.1:1",
		Home: "http://192.168.1.43:3839"}))
	status, answer := c.postNoTokenFor(boxes.ReadyPath,
		map[string]any{"name": name, "address": "192.168.1.60"})
	if status != http.StatusOK {
		t.Fatalf("the announcement answered %d", status)
	}
	if _, told := answer["exec_token"]; told {
		t.Errorf("a box nobody is starting was told %v", answer["exec_token"])
	}
}
