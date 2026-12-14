package main

import (
	"strings"
	"testing"

	"errata-agent/internal/boxes"
)

func TestTheGateSweepNeedsAHostAndNeverTakesLiveBoxes(t *testing.T) {
	t.Setenv(boxes.EnvTokenSecret, "")
	if err := gateBoxesCommand([]string{"--prefix", "errata-gate-", "--vmids", "9400-9449"}); err == nil ||
		!strings.Contains(err.Error(), boxes.EnvTokenSecret) {
		t.Fatalf("a sweep with no token: %v", err)
	}

	t.Setenv(boxes.EnvTokenSecret, "s3cret")
	t.Setenv(boxes.EnvURL, "https://192.0.2.9:8006")
	t.Setenv(boxes.EnvHome, "http://192.168.1.43:4100")
	for _, args := range [][]string{
		{"--prefix", "errata-box-", "--vmids", "9300-9399"},
		{"--prefix", "errata-", "--vmids", "9350-9449"},
		{"--prefix", "errata-gate-", "--vmids", "9449"},
	} {
		if err := gateBoxesCommand(args); err == nil {
			t.Errorf("%v was swept", args)
		}
	}
}
