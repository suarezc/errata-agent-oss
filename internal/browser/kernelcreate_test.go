package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeKernel struct {
	mu sync.Mutex

	profiles map[string]bool

	Creates int

	Browsers int

	LastBrowser map[string]any

	ConflictOnCreate bool

	DeleteDelay time.Duration
	dmu         sync.Mutex
	deleting    int

	MostAtOnce int
	Deleted    []string
}

func (k *fakeKernel) deleted(id string) {
	k.dmu.Lock()
	k.deleting++
	if k.deleting > k.MostAtOnce {
		k.MostAtOnce = k.deleting
	}
	k.dmu.Unlock()

	time.Sleep(k.DeleteDelay)

	k.dmu.Lock()
	k.deleting--
	k.Deleted = append(k.Deleted, id)
	k.dmu.Unlock()
}

func (k *fakeKernel) server(t *testing.T) *httptest.Server {
	t.Helper()
	k.profiles = map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Profile struct {
				Name string `json:"name"`
			} `json:"profile"`
			Name string `json:"name"`
		}
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/browsers/") {

			at := strings.LastIndex(r.URL.Path, "/")
			k.deleted(r.URL.Path[at+1:])
			w.WriteHeader(http.StatusNoContent)
			return
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/profiles"):
			k.Creates++
			already := k.profiles[body.Name]
			k.profiles[body.Name] = true
			if k.ConflictOnCreate || already {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"code":"conflict",`+
					`"message":"profile name already exists in project"}`)
				return
			}
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"id":"prof_1","name":%q}`, body.Name)
		case strings.HasSuffix(r.URL.Path, "/browsers"):
			if name := body.Profile.Name; name != "" && !k.profiles[name] {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"code":"not_found","message":"profile not found"}`)
				return
			}
			k.Browsers++
			k.LastBrowser = map[string]any{}
			_ = json.Unmarshal(raw, &k.LastBrowser)
			fmt.Fprintf(w, `{"session_id":"sess_%d","cdp_ws_url":"ws://kernel.invalid/%d",`+
				`"browser_live_view_url":"https://kernel.invalid/live/%d"}`,
				k.Browsers, k.Browsers, k.Browsers)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"not_found","message":"no such route"}`)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func against(t *testing.T, k *fakeKernel) *KernelProvider {
	t.Helper()
	server := k.server(t)
	t.Setenv(EnvKernelKey, "test-key")
	t.Setenv("KERNEL_BASE_URL", server.URL)
	provider, err := NewKernel()
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestParallelStepsOnANewProfileCreateItOnce(t *testing.T) {
	k := &fakeKernel{}
	provider := against(t, k)

	var wait sync.WaitGroup
	sessions := make([]Session, 3)
	errs := make([]error, 3)
	for i := range sessions {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			sessions[i], errs[i] = provider.Open(context.Background(), "hostelworld.com")
		}(i)
	}
	wait.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("browser %d would not open: %v", i, err)
		}
		if sessions[i].CDPURL() == "" {
			t.Errorf("browser %d opened with nothing to drive it", i)
		}
	}
	if k.Creates != 1 {
		t.Errorf("the profile was posted %d times, and one step's first use makes it", k.Creates)
	}
	if k.Browsers != 3 {
		t.Errorf("browsers opened = %d, want all three", k.Browsers)
	}
}

func TestAProfileThatAlreadyExistsIsNotAFailure(t *testing.T) {
	k := &fakeKernel{ConflictOnCreate: true}
	provider := against(t, k)

	session, err := provider.Open(context.Background(), "hostelworld.com")
	if err != nil {
		t.Fatalf("a profile that already exists stopped the browser opening: %v", err)
	}
	if session.(*KernelSession).SessionID() == "" {
		t.Error("the session came back with no id")
	}
	if k.Creates == 0 {
		t.Error("the profile was never posted, so the conflict was never met")
	}
}

func TestASessionIsCreatedInStealthOnlyWhenItIsAskedFor(t *testing.T) {
	for name, set := range map[string]string{"off by default": "", "asked for": "1"} {
		t.Run(name, func(t *testing.T) {
			k := &fakeKernel{}
			t.Setenv(EnvKernelStealth, set)
			provider := against(t, k)
			if _, err := provider.Open(context.Background(), ""); err != nil {
				t.Fatal(err)
			}
			want := set == "1"
			if got, _ := k.LastBrowser["stealth"].(bool); got != want {
				t.Errorf("the create request carried stealth=%v, want %v: %v",
					k.LastBrowser["stealth"], want, k.LastBrowser)
			}
		})
	}
}

func TestTwoSessionsOnOneProfileAreDeletedOneAtATime(t *testing.T) {
	k := &fakeKernel{DeleteDelay: 150 * time.Millisecond}
	provider := against(t, k)
	ctx := context.Background()

	sessions := make([]Session, 0, 2)
	for i := 0; i < 2; i++ {
		session, err := provider.Open(ctx, AgentProfile)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		sessions = append(sessions, session)
	}

	var wg sync.WaitGroup
	for _, session := range sessions {
		wg.Add(1)
		go func(session Session) {
			defer wg.Done()
			if err := session.Close(ctx); err != nil {
				t.Errorf("close: %v", err)
			}
		}(session)
	}
	wg.Wait()

	k.dmu.Lock()
	most, deleted := k.MostAtOnce, append([]string(nil), k.Deleted...)
	k.dmu.Unlock()
	if len(deleted) != 2 {
		t.Fatalf("kernel was asked to delete %v, want both sessions", deleted)
	}
	if most != 1 {
		t.Errorf("%d saves of one profile were in flight together, want one at a time", most)
	}
}

func TestAKernelSessionIsAlwaysOnTheAgentsProfile(t *testing.T) {
	k := &fakeKernel{}
	provider := against(t, k)
	session, err := provider.Open(context.Background(), "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	profile, _ := k.LastBrowser["profile"].(map[string]any)
	if profile == nil || profile["name"] != AgentProfile {
		t.Errorf("the create call asked for profile %v", k.LastBrowser["profile"])
	}
	if profile["save_changes"] != true {
		t.Error("the create call did not ask kernel to save the profile back")
	}
	if got := session.(*KernelSession).Profile(); got != AgentProfile {
		t.Errorf("the session says it is on profile %q", got)
	}
}
