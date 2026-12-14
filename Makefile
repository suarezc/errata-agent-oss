# errata-agent. Go is looked up in ~/.local/go/bin as well as on PATH.
GO ?= go
# The gofmt of the toolchain go.mod pins. The one on the PATH can be older and
# format differently.
GOFMT ?= $(shell $(GO) env GOROOT)/bin/gofmt
export PATH := $(HOME)/.local/go/bin:$(PATH)

# .env holds the keys the server needs (KERNEL_API_KEY, ...). Plaintext, gitignored.
-include .env
export

.PHONY: build errata test stress serve login logout fmt vet clean live kernel tunnel testsite \
	image smoke-image prompt-gate sweep observe

# COMMIT is what every turn line records as the build that wrote it. A tree
# with no git, or one where the command fails, builds as "dev".
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)

## build — the server and the box binary, into out/
build: errata
	$(GO) build -ldflags "-X main.commit=$(COMMIT)" -o out/errata-agent ./cmd/errata-agent

## errata — the bridge binary that runs inside a box (docs/BOX.md): the only
## way anything on a box reaches past its own filesystem. It is pure Go with CGO
## off, so one build runs on any Debian image.
errata:
	CGO_ENABLED=0 $(GO) build -o out/errata ./cmd/errata

## test — vet, gofmt and the whole suite.
test:
	$(GO) vet ./...
	# The live tier is vetted here and never run: it needs a signed-in Codex CLI
	# and every call costs money (`make live`).
	$(GO) vet -tags live ./tests/live/ ./internal/model/
	@unformatted=$$(find . -name '*.go' -print | xargs $(GOFMT) -l); \
	  if [ -n "$$unformatted" ]; then echo "gofmt -l:"; echo "$$unformatted"; exit 1; fi
	# These variables are unset so that a developer's own .env cannot change test
	# behaviour or reach live services (models, Proxmox, Twilio, Linq, search).
	env -u ERRATA_AGENT_PUBLIC_URL -u ERRATA_AGENT_SHADOW_MEMORY -u ERRATA_AGENT_TOKEN \
	  -u BRAVE_API_KEY -u ERRATA_AGENT_BROWSER -u ERRATA_AGENT_WRITER_EFFORT \
	  -u ERRATA_AGENT_VERDICT_MODEL -u ERRATA_AGENT_VERDICT_EFFORT \
	  -u ERRATA_PVE_TOKEN_SECRET -u ERRATA_PVE_URL -u ERRATA_PVE_TOKEN_ID \
	  -u ERRATA_PVE_NODE -u ERRATA_PVE_INSECURE -u ERRATA_BOX_HOME \
	  -u ERRATA_BOX_POOL -u ERRATA_BOX_BRIDGE_BIN -u ERRATA_AGENT_WINDOW_TOKENS \
	  -u ERRATA_BOX_PREFIX -u ERRATA_BOX_VMIDS -u ERRATA_BOX_CEILING \
	  -u ERRATA_BOX_NET -u ERRATA_BOX_NET_BRIDGE -u ERRATA_BOX_NET_GATEWAY -u ERRATA_BOX_NET_SERVER \
	  -u LINQ_API_KEY -u LINQ_WEBHOOK_SECRET -u LINQ_API_URL -u LINQ_SERVICE \
	  -u ERRATA_AGENT_EMBED_MODEL -u ERRATA_AGENT_EMBED_FILE -u ERRATA_AGENT_LLAMA_SERVER \
	  -u ERRATA_AGENT_EMBED_THREADS -u ERRATA_AGENT_EMBED_PARALLEL -u ERRATA_AGENT_EMBED_PORT \
	  -u ERRATA_AGENT_EMBED_URL -u ERRATA_AGENT_EMBED_KEY -u ERRATA_AGENT_EMBED_NAME \
	  -u ERRATA_AGENT_EMBED_TEST_FILE -u ERRATA_AGENT_EMBED_TEST_SERVER \
	  -u ERRATA_AGENT_EMBED_TEST_MODEL -u ERRATA_AGENT_EMBED_TIMEOUT \
	  -u ERRATA_AGENT_ANTHROPIC_API_KEY -u ERRATA_AGENT_ANTHROPIC_BASE_URL \
	  $(GO) test ./...

## image — the box: one image, one container per instance (Dockerfile).
##
## The builder is whatever the machine has. See docker/build.sh: docker where
## there is a daemon, podman where it can map ids, and buildah with a
## single-uid fallback where neither can.
image:
	./docker/build.sh

## smoke-image — run the image once, on the scripted mock, and see whether an
## agent comes up in it: Xvfb under the entrypoint, /status answering, one
## message read and on the record. No model call and nothing off the machine.
smoke-image:
	./docker/smoke.sh

## stress — the context fixtures, with what each turn was shown printed.
## `make test` runs the same tests; `-v` prints one line per turn rendered:
## `turn=<which> chars=<n> est_tokens=<n/4> fact_at=<offset>`. It shows the size
## of a very large document as it reaches a model, with a unique fact three
## fifths of the way down. Nothing enforces a ceiling.
stress:
	$(GO) test -run Stress -count=1 -v ./internal/prompts/ ./internal/tools/ \
	  ./internal/core/ ./internal/runner/ ./internal/stress/

## serve — build and run on the Codex sign-in, reachable on the LAN.
## The binary takes the sign-in when there is one (`make login`), an OpenAI-spec
## endpoint when .env configures one (OPENROUTER_API_KEY, or
## ERRATA_AGENT_OPENAI_BASE_URL + ERRATA_AGENT_OPENAI_API_KEY), and the scripted
## mock otherwise, and says which in its banner.
## ERRATA_AGENT_PUBLIC_URL and the TWILIO_* settings come out of .env: with them
## set, questions and finished tasks arrive on WhatsApp where they can be
## answered. See `make tunnel`.
## scripts/serve.sh sources .env and sets the same defaults, so a restart typed
## by hand starts the server the same way.
serve: build
	scripts/serve.sh

## login / logout — the ChatGPT sign-in the server then runs on. The device
## code is printed here and typed in on a phone; the credential goes into the
## same data directory `serve` reads.
login: build
	ERRATA_AGENT_DATA=data ./out/errata-agent login

logout: build
	ERRATA_AGENT_DATA=data ./out/errata-agent logout

## live — the paid tier, against a real model on the Codex sign-in. It skips
## itself unless ERRATA_AGENT_LIVE=1 and the agent is signed in (`make
## login`). The record of each run is kept, and its path printed, under
## data/live-runs/.
live:
	ERRATA_AGENT_LIVE=1 ERRATA_AGENT_DATA=data \
	  ERRATA_AGENT_BROWSER=kernel PATH=$(HOME)/.local/bin:$(PATH) \
	  $(GO) test -tags live -count=1 -v -timeout 60m ./tests/live/

## kernel — the tests that talk to Kernel. internal/browser drives the sidecar
## directly: navigate, snapshot, click a ref, screenshot, close, and resume a
## session by its id after the sidecar is lost. tests/kernel drives the whole
## worker loop on a scripted model against a real page. They cost pennies on the
## free tier. They need KERNEL_API_KEY in .env, and npx on PATH.
kernel:
	ERRATA_AGENT_KERNEL_TEST=1 PATH=$(HOME)/.local/bin:$(PATH) \
	  $(GO) test -tags kernel -count=1 -v -timeout 20m \
	  ./internal/browser/ ./tests/kernel/

## tunnel — give the server a public https address through Cloudflare.
## With ERRATA_TUNNEL_NAME unset it starts a quick tunnel, which needs no
## account and prints a random trycloudflare.com address that lasts until the
## process stops. With ERRATA_TUNNEL_NAME set it runs that named tunnel from
## ~/.cloudflared, whose address stays the same. See docs/TUNNEL.md.
tunnel:
	@if [ -n "$(ERRATA_TUNNEL_NAME)" ]; then \
	  PATH=$(HOME)/.local/bin:$(PATH) cloudflared tunnel run "$(ERRATA_TUNNEL_NAME)"; \
	else \
	  PATH=$(HOME)/.local/bin:$(PATH) cloudflared tunnel --url "http://127.0.0.1:$${ERRATA_AGENT_PORT:-3839}"; \
	fi

## testsite — the internal test site: pages the agent has failed on, served
## again with a ledger of everything it receives (:3949, ERRATA_TESTSITE_PORT).
## The browser that drives the agent runs in Kernel, so a run needs a public
## address: expose this port through a quick tunnel and put the URL in
## ERRATA_TESTSITE_PUBLIC_URL, which `errata-agent trial` substitutes into the
## goals in trials/testsite.json. The ledger is read locally.
##   PATH=$(HOME)/.local/bin:$(PATH) cloudflared tunnel --url http://127.0.0.1:3949
testsite:
	$(GO) run ./cmd/testsite

## prompt-gate — run the whole gate checklist live on the prompt text in this
## tree. A full run costs around $12 and takes half an hour.
## The gate builds its own binaries: out/errata-agent is the deployed one, and
## the lanes' boxes fetch out/errata-gate-<commit>. scripts/trial-gate.sh runs
## one lane per condition, writes the summary to trials/gate.json, and lists its
## settings at the top.
prompt-gate:
	$(GO) build -ldflags "-X main.commit=$(COMMIT)" -o out/errata-agent-gate-$(COMMIT) ./cmd/errata-agent
	$(GO) build -o out/testsite ./cmd/testsite
	CGO_ENABLED=0 $(GO) build -o out/errata-gate-$(COMMIT) ./cmd/errata
	scripts/trial-gate.sh

## observe — read a data directory and report whether these are broken: every
## model call asking for the prompt cache, the input coming back mostly cached,
## a window over its budget saying so, and the ledger counting a cached read
## once. It answers once, runs no daemon and writes nothing.
##   make observe DATA=/path/to/data
## ARGS passes the flags through: -turns (50), -cached-floor (0.5).
observe:
	@test -n "$(DATA)" || { echo "usage: make observe DATA=<data dir> [ARGS=...]"; exit 2; }
	$(GO) run ./cmd/observe -data "$(DATA)" $(ARGS)

## sweep — clean up leftover gate lanes. A lane with nothing running in it keeps
## its record, results and logs and loses the browser profiles under it; a lane
## holding only an orphaned browser is killed by pid first. SWEEP_ROOT says where
## to look, and `make sweep ARGS=--dry-run` says what would go.
sweep:
	scripts/sweep.sh $(ARGS)

fmt:
	$(GOFMT) -w .

vet:
	$(GO) vet ./...

clean:
	rm -rf out data

## oss-check — fail if a tracked file holds a key-shaped string, or a string listed in the untracked .oss-check-patterns
oss-check:
	sh scripts/oss-check.sh
