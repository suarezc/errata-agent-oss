package tools

import (
	"os"
	"testing"
)

// The tests open pages on httptest servers, which listen on loopback.
func TestMain(m *testing.M) {
	os.Setenv(EnvOpenPrivate, "1")
	os.Exit(m.Run())
}
