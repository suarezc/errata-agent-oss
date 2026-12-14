package store

import (
	"crypto/rand"
	"sync"
	"time"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var (
	mintMu   sync.Mutex
	lastMs   int64
	lastRand [10]byte
)

func newULID(at time.Time) (string, error) {
	ms := at.UTC().UnixMilli()
	mintMu.Lock()
	defer mintMu.Unlock()
	if ms != lastMs || !bump(&lastRand) {
		if _, err := rand.Read(lastRand[:]); err != nil {
			return "", err
		}
		lastMs = ms
	}
	return ulidText(ms, lastRand), nil
}

func bump(b *[10]byte) bool {
	for i := len(b) - 1; i >= 0; i-- {
		b[i]++
		if b[i] != 0 {
			return true
		}
	}
	return false
}

func ulidText(ms int64, entropy [10]byte) string {
	out := make([]byte, 26)
	for i := 9; i >= 0; i-- {
		out[i] = crockford[ms&31]
		ms >>= 5
	}
	for i := range 16 {
		value := 0
		for k := range 5 {
			at := i*5 + k
			value = value<<1 | int(entropy[at/8]>>(7-at%8)&1)
		}
		out[10+i] = crockford[value]
	}
	return string(out)
}
