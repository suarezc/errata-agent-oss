package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"errata-agent/internal/testsite"
)

func main() {
	fixtures := testsite.FixturesDir()
	port := testsite.DefaultPort
	if raw := strings.TrimSpace(os.Getenv(testsite.EnvPort)); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "testsite: %s=%q is not a port\n", testsite.EnvPort, raw)
			os.Exit(2)
		}
		port = n
	}
	site := testsite.New(fixtures, nil)
	listener, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "testsite:", err)
		os.Exit(1)
	}
	fmt.Printf("errata test site on http://127.0.0.1:%d · fixtures %s\n", port, fixtures)
	for _, meta := range testsite.Fixtures(fixtures) {
		fmt.Printf("  /fixtures/%s/\n", meta.Name)
	}
	fmt.Println("  /ledger · /ledger/reset · /pixel.gif · /tracker.js · /auth/oidc/authorize")
	if err := http.Serve(listener, site); err != nil {
		fmt.Fprintln(os.Stderr, "testsite:", err)
		os.Exit(1)
	}
}
