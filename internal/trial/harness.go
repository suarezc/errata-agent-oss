package trial

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// harnessFiles are the globs, under the repo root, whose contents make up the
// harness. The pin itself is left out, so pinning does not change the print.
var harnessFiles = []string{
	"internal/trial/*.go",
	"internal/testsite/*.go",
	"internal/server/trialowner.go",
	"cmd/testsite/*.go",
	"trials/*.json",
	"scripts/trial-gate.sh",
	"scripts/lane-lib.sh",
	"scripts/twilio-stub.py",
}

// HarnessPrint is a hash of the harness files and the lane settings. Two runs
// with the same print were measured the same way.
func HarnessPrint(root, settings string) (string, error) {
	paths := []string{}
	for _, glob := range harnessFiles {
		found, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(glob)))
		if err != nil {
			return "", err
		}
		for _, path := range found {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return "", err
			}
			rel = filepath.ToSlash(rel)
			if strings.HasSuffix(rel, "_test.go") || rel == GateFile {
				continue
			}
			paths = append(paths, rel)
		}
	}
	if len(paths) == 0 {
		return "", fmt.Errorf("%s holds none of the harness files", root)
	}
	sort.Strings(paths)
	sum := sha256.New()
	for _, rel := range paths {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(sum, "%s\x00%d\x00", rel, len(raw))
		sum.Write(raw)
	}
	fmt.Fprintf(sum, "settings\x00%s", strings.Join(strings.Fields(settings), " "))
	return hex.EncodeToString(sum.Sum(nil))[:16], nil
}
