package model

import (
	"bufio"
	"io"
	"strings"
	"time"
)

var retryPauses = []time.Duration{time.Second, 4 * time.Second, 10 * time.Second}

const maxSSELine = 8 << 20

func readSSE(r io.Reader, onData func(payload string) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), maxSSELine)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if err := onData(payload); err != nil {
			return err
		}
	}
	return scanner.Err()
}
