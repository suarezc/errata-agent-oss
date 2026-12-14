package boxes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeHost struct {
	mu sync.Mutex

	vms map[int]*fakeVM

	calls []string

	auth string

	forms map[string]url.Values

	refuse map[string]fakeRefusal

	onStart func(vmid int, name string)

	clonePolls int

	cloneExit string

	leftover map[int]bool

	polled map[string]int
}

type fakeVM struct {
	name    string
	running bool

	settled bool

	onboot   string
	net0     string
	ipconfig string
	firewall url.Values
	rules    []url.Values
}

const templateNet0 = "virtio=BC:24:11:00:00:01,bridge=vmbr0"

type fakeRefusal struct {
	status  int
	message string

	times int
}

func newFakeHost(t *testing.T) (*fakeHost, *Client) {
	t.Helper()
	host := &fakeHost{
		vms: map[int]*fakeVM{TemplateVMID: {name: "errata-box-template", settled: true,
			net0: templateNet0}},
		forms:  map[string]url.Values{},
		refuse: map[string]fakeRefusal{},
		polled: map[string]int{},
	}
	server := httptest.NewServer(host)
	t.Cleanup(server.Close)
	client := NewClient(Config{
		URL: server.URL, TokenID: "errata@pve!boxes", TokenSecret: "s3cret",
		Node: "proxmox", Home: "http://192.168.1.43:3839",
	})
	client.HTTP = server.Client()
	return host, client
}

func (h *fakeHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = r.ParseForm()
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	key := r.Method + " " + path
	h.calls = append(h.calls, key)
	h.auth = r.Header.Get("Authorization")
	h.forms[key] = r.Form
	if refusal, refused := h.refuse[key]; refused {
		if refusal.times == 1 {
			delete(h.refuse, key)
		} else if refusal.times > 1 {
			refusal.times--
			h.refuse[key] = refusal
		}
		w.WriteHeader(refusal.status)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": nil, "message": refusal.message})
		return
	}

	switch {
	case strings.HasSuffix(path, "/config") || strings.Contains(path, "/firewall/"):
		vm, vmid := h.byPath(path)
		if vm == nil {
			h.missing(w, vmid)
			return
		}
		h.configure(w, r, path, vm)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/clone"):
		newid, _ := strconv.Atoi(r.Form.Get("newid"))
		if h.leftover[newid] {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": fmt.Sprintf("clone failed: zfs "+
				"error: cannot create 'rpool/data/vm-%d-cloudinit': dataset already exists", newid)})
			return
		}
		if _, taken := h.vms[newid]; taken {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "VM " + r.Form.Get("newid") + " already exists"})
			return
		}
		h.vms[newid] = &fakeVM{name: r.Form.Get("name"), net0: templateNet0}
		h.answer(w, "UPID:proxmox:clone:"+strconv.Itoa(newid))
	case r.Method == http.MethodGet && strings.Contains(path, "/tasks/"):

		upid := strings.TrimSuffix(path[strings.Index(path, "/tasks/")+len("/tasks/"):], "/status")
		h.polled[upid]++
		status, exit := "stopped", "OK"
		if rest, isClone := strings.CutPrefix(upid, "UPID:proxmox:clone:"); isClone {
			switch {
			case h.polled[upid] <= h.clonePolls:
				status, exit = "running", ""
			case h.cloneExit != "":
				exit = h.cloneExit
			default:
				if vmid, err := strconv.Atoi(rest); err == nil {
					if vm := h.vms[vmid]; vm != nil {
						vm.settled = true
					}
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"status": status, "exitstatus": exit}})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/status/start"):
		vm, vmid := h.byPath(path)
		if vm == nil {
			h.missing(w, vmid)
			return
		}
		if !vm.settled {

			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": "Permission check failed (/vms/" + strconv.Itoa(vmid) + ", VM.PowerMgmt)"})
			return
		}
		vm.running = true
		if h.onStart != nil {
			name := vm.name
			go h.onStart(vmid, name)
		}
		h.answer(w, "UPID:proxmox:start")
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/status/stop"):
		vm, vmid := h.byPath(path)
		if vm == nil {
			h.missing(w, vmid)
			return
		}
		vm.running = false
		h.answer(w, "UPID:proxmox:stop")
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/status/current"):
		vm, vmid := h.byPath(path)
		if vm == nil {
			h.missing(w, vmid)
			return
		}
		status := "stopped"
		if vm.running {
			status = "running"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"status": status}})
	case r.Method == http.MethodDelete:
		vm, vmid := h.byPath(path)
		if vm == nil {
			h.missing(w, vmid)
			return
		}
		delete(h.vms, vmid)
		h.answer(w, "UPID:proxmox:destroy")
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/pools/"):
		members := []map[string]any{}
		for vmid, vm := range h.vms {
			if vmid == TemplateVMID {
				continue
			}
			members = append(members, map[string]any{"vmid": vmid, "name": vm.name})
		}
		sort.Slice(members, func(a, b int) bool {
			return members[a]["vmid"].(int) < members[b]["vmid"].(int)
		})
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"members": members}})
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": "no such endpoint"})
	}
}

func (h *fakeHost) configure(w http.ResponseWriter, r *http.Request, path string, vm *fakeVM) {
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/config"):
		data := map[string]any{"name": vm.name, "net0": vm.net0}
		if vm.ipconfig != "" {
			data["ipconfig0"] = vm.ipconfig
		}
		if vm.onboot != "" {
			data["onboot"], _ = strconv.Atoi(vm.onboot)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	case r.Method == http.MethodPut && strings.HasSuffix(path, "/config"):
		if value := r.Form.Get("onboot"); value != "" {
			vm.onboot = value
		}
		if value := r.Form.Get("net0"); value != "" {
			vm.net0 = value
		}
		if value := r.Form.Get("ipconfig0"); value != "" {
			vm.ipconfig = value
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": nil})
	case r.Method == http.MethodPut && strings.HasSuffix(path, "/firewall/options"):
		vm.firewall = r.Form
		_ = json.NewEncoder(w).Encode(map[string]any{"data": nil})
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/firewall/rules"):
		rows := []map[string]any{}
		for pos, rule := range vm.rules {
			row := map[string]any{"pos": pos}
			for key := range rule {
				row[key] = rule.Get(key)
			}
			row["enable"], _ = strconv.Atoi(rule.Get("enable"))
			rows = append(rows, row)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": rows})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/firewall/rules"):
		vm.rules = append(vm.rules, r.Form)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": nil})
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": "no such endpoint"})
	}
}

func (h *fakeHost) vm(vmid int) fakeVM {
	h.mu.Lock()
	defer h.mu.Unlock()
	if vm := h.vms[vmid]; vm != nil {
		return *vm
	}
	return fakeVM{}
}

func (h *fakeHost) byPath(path string) (*fakeVM, int) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, part := range parts {
		if part != "qemu" || i+1 >= len(parts) {
			continue
		}
		vmid, err := strconv.Atoi(parts[i+1])
		if err != nil {
			return nil, 0
		}
		return h.vms[vmid], vmid
	}
	return nil, 0
}

func (h *fakeHost) answer(w http.ResponseWriter, upid string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"data": upid})
}

func (h *fakeHost) missing(w http.ResponseWriter, vmid int) {
	w.WriteHeader(http.StatusInternalServerError)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"message": "Configuration file 'nodes/proxmox/qemu-server/" +
			strconv.Itoa(vmid) + ".conf' does not exist",
	})
}

func (h *fakeHost) polls(upid string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.polled[upid]
}

func (h *fakeHost) kill(vmid int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.vms, vmid)
}

func (h *fakeHost) saw(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, call := range h.calls {
		if call == key {
			return true
		}
	}
	return false
}

func (h *fakeHost) form(key string) url.Values {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.forms[key]
}

func (h *fakeHost) has(vmid int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, there := h.vms[vmid]
	return there
}

func TestACloneIsLinkedAndInThePool(t *testing.T) {
	host, client := newFakeHost(t)
	if err := client.Clone(context.Background(), 9300, DefaultNames.Name(9300, "abcdef012345"), "a box"); err != nil {
		t.Fatal(err)
	}
	form := host.form("POST /nodes/proxmox/qemu/9200/clone")

	if form.Get("full") != "0" {
		t.Errorf("full=%q — a full clone is not a box", form.Get("full"))
	}
	if form.Get("newid") != "9300" {
		t.Errorf("newid=%q", form.Get("newid"))
	}
	if form.Get("pool") != PoolName {
		t.Errorf("pool=%q — the token may only work inside %s", form.Get("pool"), PoolName)
	}
	if form.Get("name") != "errata-box-9300-abcdef012345" {
		t.Errorf("name=%q", form.Get("name"))
	}
	if host.auth != "PVEAPIToken=errata@pve!boxes=s3cret" {
		t.Errorf("the token header is %q", host.auth)
	}
}

func TestADestroyPurgesAndAMissingBoxIsAlreadyDestroyed(t *testing.T) {
	host, client := newFakeHost(t)
	ctx := context.Background()
	if err := client.Clone(ctx, 9300, DefaultNames.Name(9300, "abcdef012345"), ""); err != nil {
		t.Fatal(err)
	}
	if err := client.Destroy(ctx, 9300); err != nil {
		t.Fatal(err)
	}
	if host.has(9300) {
		t.Fatal("the box is still on the host")
	}
	form := host.form("DELETE /nodes/proxmox/qemu/9300")
	if form.Get("purge") != "1" || form.Get("destroy-unreferenced-disks") != "1" {
		t.Errorf("the destroy left something behind: %v", form)
	}

	if err := client.Destroy(ctx, 9300); err != nil {
		t.Fatalf("destroying a box that is already gone: %v", err)
	}
}

func TestTheHostNotHavingABoxIsItsOwnAnswer(t *testing.T) {
	_, client := newFakeHost(t)
	_, err := client.Status(context.Background(), 9404)
	if !errors.Is(err, ErrNoSuchVM) {
		t.Fatalf("a vmid the host does not have answered %v", err)
	}
}

func TestARefusalCarriesTheHostsOwnWords(t *testing.T) {
	host, client := newFakeHost(t)
	host.refuse["POST /nodes/proxmox/qemu/9200/clone"] = fakeRefusal{
		status: http.StatusForbidden, message: "Permission check failed (/sdn/zones/localnetwork/vmbr0)",
	}
	err := client.Clone(context.Background(), 9300, DefaultNames.Name(9300, "abcdef012345"), "")
	var refused *APIError
	if !errors.As(err, &refused) || refused.Status != http.StatusForbidden {
		t.Fatalf("the refusal came back as %v", err)
	}
	if !strings.Contains(refused.Message, "Permission check failed") {
		t.Errorf("the refusal lost the host's words: %q", refused.Message)
	}
}

func TestThePoolIsWhatTheHostSaysItIs(t *testing.T) {
	host, client := newFakeHost(t)
	ctx := context.Background()
	for _, vmid := range []int{9300, 9301} {
		if err := client.Clone(ctx, vmid, DefaultNames.Name(vmid, "abcdef012345"), ""); err != nil {
			t.Fatal(err)
		}
	}
	members, err := client.Pool(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 || members[0].VMID != 9300 || members[1].VMID != 9301 {
		t.Fatalf("the pool answered %+v", members)
	}
	if !host.saw("GET /pools/errata-boxes") {
		t.Error("the pool was not asked for by name")
	}
}

func TestACloneWaitsForItsTaskBeforeAnyoneMayStart(t *testing.T) {
	host, client := newFakeHost(t)
	host.clonePolls = 3
	taskPoll = time.Millisecond
	t.Cleanup(func() { taskPoll = 250 * time.Millisecond })
	if err := client.Clone(context.Background(), 9300, DefaultNames.Name(9300, "abcdef012345"), ""); err != nil {
		t.Fatalf("clone: %v", err)
	}
	if got := host.polls("UPID:proxmox:clone:9300"); got != 4 {
		t.Errorf("the clone task was asked after %d times, not settled in %d", got, 4)
	}

	if err := client.Start(context.Background(), 9300); err != nil {
		t.Fatalf("start after a settled clone: %v", err)
	}
}

func TestACloneTaskThatEndsBadlyIsTheClonesError(t *testing.T) {
	host, client := newFakeHost(t)
	host.cloneExit = "clone failed: zfs error"
	taskPoll = time.Millisecond
	t.Cleanup(func() { taskPoll = 250 * time.Millisecond })
	err := client.Clone(context.Background(), 9300, DefaultNames.Name(9300, "abcdef012345"), "")
	if err == nil || !strings.Contains(err.Error(), "clone failed: zfs error") {
		t.Fatalf("err = %v — the host's own words are the error", err)
	}
}
