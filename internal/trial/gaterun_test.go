package trial_test

import (
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestTheGateRerunsOnlyWhatFlipped(t *testing.T) {
	onLinux(t)
	for _, needed := range []string{"python3", "curl"} {
		if _, err := exec.LookPath(needed); err != nil {
			t.Skipf("a gate lane needs %s: %v", needed, err)
		}
	}
	root := gateRoot(t)
	out := filepath.Join(root, "out")
	log := filepath.Join(root, "stub.log")
	port, site := gatePorts(t)

	cmd := exec.Command(filepath.Join(root, "scripts", "trial-gate.sh"))
	cmd.Env = append(os.Environ(),
		"GATE_MOCK=1",
		"GATE_BIN="+filepath.Join(root, "stub-agent"),
		"GATE_SITEBIN="+filepath.Join(root, "stub-agent"),
		"GATE_OUT="+out,
		"GATE_FILES=trials/alpha.json trials/beta.json",
		"GATE_PARALLEL=4",
		"GATE_PORT="+strconv.Itoa(port), "GATE_SITE_PORT="+strconv.Itoa(site),
		"GATE_BOXES=0",
		"STUB_LOG="+log,

		"STUB_FLIPPED=alpha/second",
	)
	said, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the gate script: %v\n%s", err, said)
	}

	if got := resultDirs(t, out); strings.Join(got, " ") !=
		"alpha/first alpha/second beta/only rerun/alpha/second" {
		t.Fatalf("the run's results are %v\n%s", got, said)
	}

	lanes, err := filepath.Glob(filepath.Join(root, "data", "ablation", "gate-*",
		"rerun", "alpha", "second", "data"))
	if err != nil || len(lanes) != 1 {
		t.Fatalf("the rerun lane's data is %v (%v)", lanes, err)
	}

	ran := strings.Fields(strings.TrimSpace(readFile(t, log)))
	sort.Strings(ran)
	if want := "alpha/first alpha/second beta/only rerun/alpha/second"; strings.Join(ran, " ") != want {
		t.Fatalf("the runner was called for %v", ran)
	}
	if print := strings.TrimSpace(readFile(t, filepath.Join(out, "harness"))); print != "stubprint" {
		t.Fatalf("the run's harness file holds %q", print)
	}
	if !strings.Contains(string(said), "1 flipped condition(s) run again") {
		t.Fatalf("the run does not say what it reran:\n%s", said)
	}
}

func TestEachGateLaneGetsABoxOfItsOwnOrSaysItHasNone(t *testing.T) {
	gateLanesWithBoxes(t, "", "10.9.8.7", nil)
}

func TestGateLanesOnTheBoxNetworkAreReachedAtItsServerAddress(t *testing.T) {
	gateLanesWithBoxes(t, "ERRATA_BOX_NET=fixed\nERRATA_BOX_NET_SERVER=10.99.0.2\n", "10.99.0.2",
		map[string]string{"ERRATA_BOX_NET": "fixed", "ERRATA_BOX_NET_SERVER": "10.99.0.2"})
}

// gateLanesWithBoxes runs the gate with boxes on a .env that holds dotenv
// and checks each lane's server reaches its box at address.
func gateLanesWithBoxes(t *testing.T, dotenv, address string, extra map[string]string) {
	onLinux(t)
	for _, needed := range []string{"python3", "curl", "flock"} {
		if _, err := exec.LookPath(needed); err != nil {
			t.Skipf("a gate lane with a box needs %s: %v", needed, err)
		}
	}
	root := gateRoot(t)
	out := filepath.Join(root, "out")
	log := filepath.Join(root, "stub.log")
	home := t.TempDir()
	writeFile(t, filepath.Join(root, ".env"), "ERRATA_PVE_URL=https://192.0.2.9:8006\n"+
		"ERRATA_PVE_TOKEN_SECRET=s3cret\nERRATA_BOX_HOME=http://10.9.8.7:3839\nTWILIO_AUTH_TOKEN=nope\n"+dotenv, 0o600)
	port, site := gatePorts(t)
	writeFile(t, filepath.Join(root, "nobox-ports"), strconv.Itoa(port+3)+"\n", 0o644)
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer daemon.Close()
	_, execPort, _ := strings.Cut(strings.TrimPrefix(daemon.URL, "http://"), ":")

	cmd := exec.Command(filepath.Join(root, "scripts", "trial-gate.sh"))
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"GATE_MOCK=1",
		"GATE_BIN="+filepath.Join(root, "stub-agent"),
		"GATE_SITEBIN="+filepath.Join(root, "stub-agent"),
		"GATE_BRIDGE="+filepath.Join(root, "stub-agent"),
		"GATE_OUT="+out,
		"GATE_FILES=trials/alpha.json trials/beta.json",
		"GATE_PARALLEL=4", "GATE_BOX_PARALLEL=2", "GATE_BOX_WAIT=1",
		"GATE_BOX_EXEC_PORT="+execPort,
		"GATE_PORT="+strconv.Itoa(port), "GATE_SITE_PORT="+strconv.Itoa(site),
		"STUB_LOG="+log,
	)
	said, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the gate script: %v\n%s", err, said)
	}

	envs, err := filepath.Glob(filepath.Join(root, "data", "ablation", "gate-*", "*", "*", "data", "env.txt"))
	if err != nil || len(envs) != 3 {
		t.Fatalf("the lane servers' settings are %v (%v)\n%s", envs, err, said)
	}
	for _, path := range envs {
		env := map[string]string{}
		for _, line := range strings.Split(readFile(t, path), "\n") {
			if name, value, found := strings.Cut(line, "="); found {
				env[name] = value
			}
		}
		port := env["ERRATA_AGENT_PORT"]
		want := map[string]string{
			"ERRATA_BOX_PREFIX":       "errata-gate-" + port + "-",
			"ERRATA_BOX_HOME":         "http://" + address + ":" + port,
			"ERRATA_AGENT_HOST":       "0.0.0.0",
			"ERRATA_BOX_POOL":         "1",
			"ERRATA_BOX_CEILING":      "2",
			"ERRATA_PVE_TOKEN_SECRET": "s3cret",
			"ERRATA_BOX_BRIDGE_BIN":   filepath.Join(root, "stub-agent"),
		}
		for name, value := range extra {
			want[name] = value
		}
		for name, value := range want {
			if env[name] != value {
				t.Errorf("lane :%s has %s=%q, not %q", port, name, env[name], value)
			}
		}
		if vmids := env["ERRATA_BOX_VMIDS"]; vmids != "9400-9403" && vmids != "9404-9407" {
			t.Errorf("lane :%s mints in %q, outside the two slots a width of 2 has", port, vmids)
		}
		if token := env["ERRATA_AGENT_TOKEN"]; token == "" || token == "errata-dev" {
			t.Errorf("lane :%s listens beyond loopback under the token %q", port, token)
		}
		if _, leaked := env["TWILIO_AUTH_TOKEN"]; leaked {
			t.Errorf("lane :%s was handed a line of .env it does not need", port)
		}
	}

	sweeps := strings.Split(strings.TrimSpace(readFile(t, filepath.Join(root, "boxes.log"))), "\n")
	whole := "--prefix errata-gate- --vmids 9400-9449"
	if len(sweeps) != 5 || sweeps[0] != whole || sweeps[4] != whole {
		t.Fatalf("the gate boxes were swept as %q", sweeps)
	}
	for _, lane := range sweeps[1:4] {
		swept := false
		for n := 1; n <= 3; n++ {
			swept = swept || strings.HasPrefix(lane, fmt.Sprintf("--prefix errata-gate-%d-", port+n))
		}
		if !swept {
			t.Errorf("a lane swept %q", lane)
		}
	}

	ran := strings.Fields(strings.TrimSpace(readFile(t, log)))
	sort.Strings(ran)
	if strings.Join(ran, " ") != "alpha/first alpha/second" {
		t.Fatalf("the runner was called for %v: a boxless lane ran its condition", ran)
	}
	record := readFile(t, filepath.Join(out, "beta", "only", "no-box.json"))
	if !strings.Contains(record, `"name": "only"`) || !strings.Contains(record, "did not answer") {
		t.Fatalf("the boxless lane's record is %s", record)
	}
	for _, line := range []string{
		"gate boxes left from an earlier run: 0 destroyed",
		"beta/only: no box answered in 1s",
		"gate boxes: 2 made, 3 destroyed",
	} {
		if !strings.Contains(string(said), line) {
			t.Errorf("the run log does not say %q:\n%s", line, said)
		}
	}
}

func TestASlotWhoseBoxesWereNotDestroyedGoesToNoOtherLane(t *testing.T) {
	onLinux(t)
	for _, needed := range []string{"python3", "curl", "flock"} {
		if _, err := exec.LookPath(needed); err != nil {
			t.Skipf("a gate lane with a box needs %s: %v", needed, err)
		}
	}
	root := gateRoot(t)
	out := filepath.Join(root, "out")
	writeFile(t, filepath.Join(root, ".env"), "ERRATA_PVE_URL=https://192.0.2.9:8006\n"+
		"ERRATA_PVE_TOKEN_SECRET=s3cret\nERRATA_BOX_HOME=http://10.9.8.7:3839\n", 0o600)
	writeFile(t, filepath.Join(root, "stuck-vmids"), "9400-9403\n", 0o644)
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer daemon.Close()
	_, execPort, _ := strings.Cut(strings.TrimPrefix(daemon.URL, "http://"), ":")
	port, site := gatePorts(t)

	cmd := exec.Command(filepath.Join(root, "scripts", "trial-gate.sh"))
	cmd.Env = append(os.Environ(),
		"HOME="+t.TempDir(),
		"GATE_MOCK=1",
		"GATE_BIN="+filepath.Join(root, "stub-agent"),
		"GATE_SITEBIN="+filepath.Join(root, "stub-agent"),
		"GATE_BRIDGE="+filepath.Join(root, "stub-agent"),
		"GATE_OUT="+out,
		"GATE_FILES=trials/alpha.json trials/beta.json",
		"GATE_BOX_PARALLEL=2", "GATE_BOX_WAIT=1",
		"GATE_BOX_EXEC_PORT="+execPort,
		"GATE_PORT="+strconv.Itoa(port), "GATE_SITE_PORT="+strconv.Itoa(site),
		"STUB_LOG="+filepath.Join(root, "stub.log"),
	)
	said, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the gate script: %v\n%s", err, said)
	}

	envs, err := filepath.Glob(filepath.Join(root, "data", "ablation", "gate-*", "*", "*", "data", "env.txt"))
	if err != nil || len(envs) != 3 {
		t.Fatalf("the lane servers' settings are %v (%v)\n%s", envs, err, said)
	}
	slots := map[string]int{}
	for _, path := range envs {
		for _, line := range strings.Split(readFile(t, path), "\n") {
			if vmids, found := strings.CutPrefix(line, "ERRATA_BOX_VMIDS="); found {
				slots[vmids]++
			}
		}
	}
	if slots["9400-9403"] != 1 || slots["9404-9407"] != 2 {
		t.Fatalf("the lanes minted in %v: a slot whose sweep failed went to another lane\n%s",
			slots, said)
	}
	if !strings.Contains(string(said), "slot 0 (9400-9403) stays taken") {
		t.Errorf("the run log does not say the slot stays taken:\n%s", said)
	}
}

// gatePorts returns a GATE_PORT and a GATE_SITE_PORT below the kernel's ephemeral
// range (32768 up) whose lane, stub and site ports are free now. A fixed port in that
// range is taken at times by another socket of the suite or by another run of it.
func gatePorts(t *testing.T) (port, site int) {
	t.Helper()
	const lanes = 8
	for try := 0; try < 100; try++ {
		port = 20000 + rand.IntN(12000)
		site = port + 400
		free := true
		for n := 1; n <= lanes && free; n++ {
			for _, p := range []int{port + n, port + n + 200, site + n} {
				listener, err := net.Listen("tcp", ":"+strconv.Itoa(p))
				if err != nil {
					free = false
					break
				}
				listener.Close()
			}
		}
		if free {
			return port, site
		}
	}
	t.Fatal("no free run of ports for the gate's lanes")
	return 0, 0
}

func gateRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"trial-gate.sh", "lane-lib.sh", "twilio-stub.py"} {
		body, err := os.ReadFile(filepath.Join("..", "..", "scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, "scripts", name), string(body), 0o755)
	}
	for name, conditions := range map[string][]string{
		"alpha": {"first", "second"}, "beta": {"only"},
	} {
		body := []string{}
		for _, condition := range conditions {
			body = append(body, `{"name":"`+condition+`","goal":"g"}`)
		}
		writeFile(t, filepath.Join(root, "trials", name+".json"),
			"["+strings.Join(body, ",")+"]", 0o644)
	}
	writeFile(t, filepath.Join(root, "stub-agent"), stubAgent, 0o755)
	return root
}

const stubAgent = `#!/usr/bin/env bash
set -u
here=$(dirname "$0")
if [ "${1:-}" = serve ]; then
	echo "$ERRATA_AGENT_PORT" >> "$here/served.log"
	# A lane with a box: the settings it was given are kept, and the box it
	# minted is announced, unless the test named this port as boxless.
	if [ -n "${ERRATA_BOX_PREFIX:-}" ]; then
		env > "$ERRATA_AGENT_DATA/env.txt"
		first=${ERRATA_BOX_VMIDS%-*}
		grep -qx "$ERRATA_AGENT_PORT" "$here/nobox-ports" 2> /dev/null ||
			python3 -c '
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
db.execute("create table boxes (vmid int, name text, state text, address text)")
db.execute("insert into boxes values (?, ?, ?, ?)", (int(sys.argv[2]), sys.argv[3], "ready", "127.0.0.1"))
db.commit()
' "$ERRATA_AGENT_DATA/errata-agent.db" "$first" "$ERRATA_BOX_PREFIX$first-abcdef012345"
	fi
	exec python3 -c '
import os, http.server
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        if self.headers.get("Authorization") != "Bearer " + os.environ.get("ERRATA_AGENT_TOKEN", ""):
            self.send_response(401)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        body = b"{}"
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
http.server.ThreadingHTTPServer(("127.0.0.1", int(os.environ["ERRATA_AGENT_PORT"])), H).serve_forever()
'
fi
[ "${1:-}" = trial ] || exit 0
shift
case "${1:-}" in
	base)
		shift
		while [ $# -gt 0 ]; do
			[ "$1" = --out ] && { : > "$2"; exit 0; }
			shift
		done
		exit 1 ;;
	gate-summary)
		for arg in "$@"; do
			[ "$arg" = --flipped ] && { echo "${STUB_FLIPPED:-}"; exit 0; }
		done
		echo "summary"; exit 0 ;;
	signed-in) exit 0 ;;
	fingerprint) echo stubprint; exit 0 ;;
	gate-boxes)
		shift
		echo "$*" >> "$here/boxes.log"
		vmids=""
		while [ $# -gt 0 ]; do
			[ "$1" = --vmids ] && vmids=$2
			shift
		done
		# The lane sweep is run under env -i, so a failing range is named in a file.
		grep -qxF -- "$vmids" "$here/stuck-vmids" 2> /dev/null && { echo "0 destroyed"; exit 1; }
		case "$vmids" in
			9400-9449) echo "0 destroyed" ;;
			*) echo "1 destroyed: ${vmids%-*}" ;;
		esac
		exit 0 ;;
	person)
		echo "$* model=${ERRATA_AGENT_MODEL:-} effort=${ERRATA_AGENT_EFFORT:-}" >> "$here/person.log"
		# The person lane runs under env -i, so STUB_LOG is unset here.
		STUB_LOG=/dev/null ;;
	remote)
		echo "$* model=${ERRATA_AGENT_MODEL:-}" >> "$here/remote.log"
		# The remote lane runs under env -i, so STUB_LOG is unset here.
		STUB_LOG=/dev/null ;;
esac
only=""; out=""
while [ $# -gt 0 ]; do
	case "$1" in
		--only) only=$2; shift ;;
		--out) out=$2; shift ;;
	esac
	shift
done
[ -n "$only" ] && [ -n "$out" ] || exit 1
# The lane that ran, named the way the results directory names it, so that the
# test can see which pass each call belonged to.
echo "${out#*/out/}" >> "${STUB_LOG:?}"
printf '{"name":"%s","taskId":"t-%s","status":"closed"}\n' "$only" "$only" \
	> "$out/20260911T040000Z-$only.json"
`

func resultDirs(t *testing.T, out string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(out, "*", "*", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	deeper, err := filepath.Glob(filepath.Join(out, "*", "*", "*", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	dirs := []string{}
	for _, path := range append(found, deeper...) {
		at, err := filepath.Rel(out, filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, filepath.ToSlash(at))
	}
	sort.Strings(dirs)
	return dirs
}

func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
