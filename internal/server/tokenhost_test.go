package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAServerWithNoTokenSetMakesOneAndKeepsIt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvData, dir)
	t.Setenv(EnvToken, "")
	first, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if first.Token == DefaultToken || len(first.Token) < 32 {
		t.Fatalf("the token made is %q", first.Token)
	}
	info, err := os.Stat(filepath.Join(dir, TokenFile))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the token file has mode %o, want 600", mode)
	}
	second, err := ConfigFromEnv()
	if err != nil || second.Token != first.Token {
		t.Errorf("the second start read %q, want the token the first made (err %v)", second.Token, err)
	}
}

func TestAShortTokenIsRefused(t *testing.T) {
	t.Setenv(EnvData, t.TempDir())
	t.Setenv(EnvToken, "errata-dev")
	if _, err := ConfigFromEnv(); err == nil || !strings.Contains(err.Error(), EnvToken) {
		t.Fatalf("a ten-character token gave %v, want a refusal that names %s", err, EnvToken)
	}
	t.Setenv(EnvToken, "a-long-random-token")
	if cfg, err := ConfigFromEnv(); err != nil || cfg.TokenFile != "" {
		t.Errorf("a set token gave file %q, err %v", cfg.TokenFile, err)
	}
}
