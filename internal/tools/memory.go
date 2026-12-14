package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"

	"errata-agent/internal/boxes"
	"errata-agent/internal/store"
)

var (
	MemoryOnBox = "/memory"

	MemoryHeadOnBox = "/run/errata-memory.head"
)

const memoryUpload = ".errata-memory.tar.gz.b64"

const memoryCopyMS = 60_000

func (s *Set) copyMemory(ctx context.Context, session boxes.Session) {
	if s.Store == nil {
		return
	}
	head := s.Store.MemoryCommit()
	if head == "" {
		return
	}
	probe, err := session.Run(ctx, fmt.Sprintf("[ -d %s ] && cat %s",
		shellQuote(MemoryOnBox), shellQuote(MemoryHeadOnBox)), memoryCopyMS)
	if err == nil && probe.Exit == 0 && strings.TrimSpace(probe.Stdout) == head {
		syncSucceeded(s.Store)
		return
	}
	archive, err := s.Store.MemoryArchive(head)
	if err != nil {
		s.memorySyncFailed(head, "archive", err.Error())
		return
	}
	if err := session.Put(ctx, memoryUpload,
		base64.StdEncoding.EncodeToString(archive)); err != nil {
		s.memorySyncFailed(head, "put", err.Error())
		return
	}
	installed, err := session.Run(ctx, memoryInstall(head), memoryCopyMS)
	if err != nil {
		s.memorySyncFailed(head, "install", err.Error())
		return
	}
	if installed.Exit != 0 {
		s.memorySyncFailed(head, "install", fmt.Sprintf("exit %d: %s", installed.Exit,
			strings.TrimSpace(installed.Stderr)))
		return
	}
	syncSucceeded(s.Store)
}

const EventMemoryBoxSyncFailed = "memory.box_sync_failed"

type syncKey struct {
	store      *store.Store
	head, step string
}

var syncFailures = struct {
	sync.Mutex
	seen map[syncKey]bool
}{seen: map[syncKey]bool{}}

func syncSucceeded(st *store.Store) {
	syncFailures.Lock()
	defer syncFailures.Unlock()
	for key := range syncFailures.seen {
		if key.store == st {
			delete(syncFailures.seen, key)
		}
	}
}

func (s *Set) memorySyncFailed(head, step, why string) {
	key := syncKey{s.Store, head, step}
	syncFailures.Lock()
	seen := syncFailures.seen[key]
	syncFailures.seen[key] = true
	syncFailures.Unlock()
	if seen {
		return
	}
	_ = s.Store.Append(EventMemoryBoxSyncFailed, store.EventIDs{}, map[string]any{
		"head": head, "step": step, "why": why,
	})
}

func memoryInstall(head string) string {
	dir, fresh := shellQuote(MemoryOnBox), shellQuote(MemoryOnBox+".new")
	upload := shellQuote(memoryUpload)
	return strings.Join([]string{
		"set -eo pipefail",
		"trap 'rm -f " + upload + "' EXIT",
		"if [ -e " + fresh + " ]; then chmod -R u+w " + fresh + "; rm -rf " + fresh + "; fi",
		"mkdir -p " + fresh,
		"base64 -d " + upload + " | tar -xzf - -C " + fresh,
		"chmod -R a-w " + fresh,
		"if [ -e " + dir + " ]; then chmod -R u+w " + dir + "; rm -rf " + dir + "; fi",
		"mv " + fresh + " " + dir,
		"mkdir -p " + shellQuote(parentOf(MemoryHeadOnBox)),
		"printf '%s' " + shellQuote(head) + " > " + shellQuote(MemoryHeadOnBox),
	}, "\n")
}

func parentOf(path string) string {
	at := strings.LastIndex(path, "/")
	if at <= 0 {
		return "/"
	}
	return path[:at]
}

func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
