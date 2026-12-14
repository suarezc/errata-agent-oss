package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"errata-agent/internal/mcp"
)

const (
	PlaywrightMCPPackage = "@playwright/mcp@0.0.80"

	NPXBin = "npx"

	PlaywrightStartWall = 120 * time.Second
)

const MissingNPX = "the browser driver needs `npx` on PATH (Node 18 or newer) to run " +
	PlaywrightMCPPackage + " — install Node"

func PlaywrightArgs(pkg, cdpURL, outputDir string) []string {
	return []string{"-y", pkg, "--cdp-endpoint", cdpURL, "--output-dir", outputDir}
}

func StartPlaywrightMCP(ctx context.Context, cdpURL string) (Toolbox, error) {
	if strings.TrimSpace(cdpURL) == "" {
		return nil, errors.New("the browser gave no CDP endpoint, and the driver attaches over one")
	}
	if _, err := exec.LookPath(NPXBin); err != nil {
		return nil, errors.New(MissingNPX)
	}

	output, err := os.MkdirTemp("", "errata-agent-mcp-")
	if err != nil {
		return nil, err
	}

	client, err := mcp.StartIn(context.WithoutCancel(ctx), output,
		NPXBin, PlaywrightArgs(PlaywrightMCPPackage, cdpURL, output)...)
	if err != nil {
		os.RemoveAll(output)
		return nil, fmt.Errorf("%s (%w)", MissingNPX, err)
	}

	start, cancel := context.WithTimeout(ctx, PlaywrightStartWall)
	defer cancel()
	if _, err := client.Initialize(start); err != nil {
		client.Close()
		os.RemoveAll(output)
		return nil, fmt.Errorf("the Playwright MCP server did not start: %w", err)
	}
	return &playwrightTools{client: client, output: output}, nil
}

type playwrightTools struct {
	client *mcp.Client
	output string
}

func (p *playwrightTools) Tools(ctx context.Context) ([]mcp.Tool, error) {
	return p.client.Tools(ctx)
}

func (p *playwrightTools) Call(ctx context.Context, name string, args map[string]any) (mcp.CallResult, error) {
	return p.client.Call(ctx, name, args)
}

func (p *playwrightTools) Close() error {
	err := p.client.Close()
	if p.output != "" {
		_ = os.RemoveAll(p.output)
	}
	return err
}
