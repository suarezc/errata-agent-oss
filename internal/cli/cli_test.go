package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func invoke(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code = Main(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func serving(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv(urlVar, server.URL)
	t.Setenv(tokenVar, "box-token")
	return server
}

func TestRootHelpListsEveryFamilyAndTheExitCodes(t *testing.T) {
	code, out, errOut := invoke(t, "--help")
	if code != exitOK || errOut != "" {
		t.Fatalf("help exited %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"errata <family> <verb> --flags", "server", "transcripts",
		"--json", urlVar, tokenVar, "Exit codes:"} {
		if !strings.Contains(out, want) {
			t.Errorf("root help does not say %q:\n%s", want, out)
		}
	}
	for _, fam := range families() {
		if !strings.Contains(out, fam.line) {
			t.Errorf("root help does not carry the line for %s", fam.name)
		}
	}
}

func TestNoArgumentsPrintsTheRootHelp(t *testing.T) {
	code, out, _ := invoke(t)
	if code != exitOK || !strings.Contains(out, "errata — the bridge") {
		t.Fatalf("bare errata exited %d with %q", code, out)
	}
}

func TestEveryFamilyAndVerbCarriesAContract(t *testing.T) {
	for _, fam := range families() {
		code, out, _ := invoke(t, fam.name, "--help")
		if code != exitOK {
			t.Fatalf("errata %s --help exited %d", fam.name, code)
		}
		if !strings.Contains(out, fam.about) {
			t.Errorf("errata %s --help does not print its prose", fam.name)
		}
		for _, vb := range fam.verbs {
			if !strings.Contains(out, vb.line) {
				t.Errorf("errata %s --help does not list %s", fam.name, vb.name)
			}
			code, verbOut, _ := invoke(t, fam.name, vb.name, "--help")
			if code != exitOK {
				t.Fatalf("errata %s %s --help exited %d", fam.name, vb.name, code)
			}
			for _, want := range []string{vb.about, vb.usage, "--json"} {
				if !strings.Contains(verbOut, want) {
					t.Errorf("errata %s %s --help does not say %q:\n%s",
						fam.name, vb.name, want, verbOut)
				}
			}
		}
	}
}

func TestHelpNeedsNoServer(t *testing.T) {
	t.Setenv(urlVar, "")
	for _, args := range [][]string{{"--help"}, {"server", "--help"}, {"server", "status", "--help"}} {
		if code, _, errOut := invoke(t, args...); code != exitOK {
			t.Fatalf("%v exited %d: %s", args, code, errOut)
		}
	}
}

func TestAWrongCommandLineIsUsage(t *testing.T) {
	cases := []struct {
		name string
		args []string
		says string
	}{
		{"no such family", []string{"gmail", "send"}, `no "gmail" family`},
		{"no such verb", []string{"server", "restart"}, `no "restart" verb`},
		{"unknown flag", []string{"server", "status", "--loud"}, "not defined"},
		{"an argument", []string{"server", "status", "please"}, "flags, not arguments"},
		{"neither id", []string{"transcripts", "read"}, "needs --step or --task"},
		{"both ids", []string{"transcripts", "read", "--step", "s1", "--task", "t1"}, "was given both"},
		{"negative limit", []string{"transcripts", "read", "--step", "s1", "--limit", "-2"},
			"0 or more"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			serving(t, func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("the server was called for %v", c.args)
			})
			code, _, errOut := invoke(t, c.args...)
			if code != exitUsage {
				t.Fatalf("exited %d, want %d (%s)", code, exitUsage, errOut)
			}
			if !strings.Contains(errOut, c.says) {
				t.Errorf("stderr %q does not say %q", errOut, c.says)
			}
			for _, instruction := range []string{"Read:", "--help", "name the", "Name "} {
				if strings.Contains(errOut, instruction) {
					t.Errorf("stderr tells the model what to do (%q): %s", instruction, errOut)
				}
			}
		})
	}
}

func TestAnEnvironmentThatNamesNoServerIsUsage(t *testing.T) {
	t.Setenv(urlVar, "")
	code, _, errOut := invoke(t, "server", "status")
	if code != exitUsage {
		t.Fatalf("exited %d, want %d", code, exitUsage)
	}
	if !strings.Contains(errOut, urlVar+" is unset") {
		t.Errorf("stderr %q does not name the variable", errOut)
	}
}

func TestAnAddressThatIsNotHTTPIsUsage(t *testing.T) {
	t.Setenv(urlVar, "10.0.0.5:3839")
	if code, _, _ := invoke(t, "server", "status"); code != exitUsage {
		t.Fatalf("exited %d, want %d", code, exitUsage)
	}
}

func TestARefusalIsTheServersOwnWordsAndExitsOne(t *testing.T) {
	const said = "unauthorized — send Authorization: Bearer <token>"
	serving(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"` + said + `"}`))
	})
	code, out, errOut := invoke(t, "server", "status")
	if code != exitRefused {
		t.Fatalf("exited %d, want %d", code, exitRefused)
	}
	if strings.TrimSpace(errOut) != said {
		t.Errorf("stderr is %q, want the server's own %q", errOut, said)
	}
	if out != "" {
		t.Errorf("a refusal printed on stdout: %q", out)
	}
}

func TestAServerThatIsNotThereExitsThree(t *testing.T) {
	server := serving(t, func(w http.ResponseWriter, r *http.Request) {})
	server.Close()
	code, _, errOut := invoke(t, "server", "status")
	if code != exitUnreached {
		t.Fatalf("exited %d, want %d (%s)", code, exitUnreached, errOut)
	}
	if !strings.Contains(errOut, "could not be reached") {
		t.Errorf("stderr %q does not say the server was not reached", errOut)
	}
}

func TestTheBoxTokenRidesEveryCall(t *testing.T) {
	seen := ""
	serving(t, func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"provider":"mock"}`))
	})
	if code, _, errOut := invoke(t, "server", "status"); code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if seen != "Bearer box-token" {
		t.Errorf("the server saw %q", seen)
	}
}
