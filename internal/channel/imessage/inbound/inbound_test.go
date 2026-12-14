package inbound

import (
	"testing"

	"errata-agent/internal/files"
)

func TestAHandlerGivenNoLimitTakesFilesUpToThePictureLimit(t *testing.T) {
	if got := (Handler{}).most(); got != files.PictureBytes {
		t.Errorf("most = %d, want %d", got, files.PictureBytes)
	}
	if got := (Handler{Most: 25 << 20}).most(); got != 25<<20 {
		t.Errorf("most = %d, want %d", got, 25<<20)
	}
}
