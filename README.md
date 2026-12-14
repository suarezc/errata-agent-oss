# errata-agent

[![test](https://github.com/suarezc/errata-agent-oss/actions/workflows/test.yml/badge.svg)](https://github.com/suarezc/errata-agent-oss/actions/workflows/test.yml)

A personal agent that one person, the owner, talks to by text. The owner sends
a message. The agent searches, reads pages, drives a browser, reads the
owner's calendar and mail, and replies. Its prompt tells it to get the
owner's yes before it spends money or writes to another person. Every model turn, tool call and
message is written to an append-only record in the data directory.

It is one Go binary and one process per owner. The record is a SQLite file.

## Security

The code enforces these. None depends on the model following an instruction.

- **The model is not given a saved secret.** You type a password or card
  into a page the server serves. The model sees names and last four digits,
  the code types the value into the page, and the value is removed from the
  page text the model reads back.
- **A login fills only on its own site.** The code refuses any other host and
  records the refusal.
- **Saved secrets are encrypted** in the database with AES-256-GCM.
- **The part that signs in to sites has no tool that sends a message.** The
  model's words reach you only through one tool, and each use is recorded.
- **Only you can start work.** The API needs a token, and there is no default
  one. Webhooks are checked by signature and by your phone number. No other
  website's pages can call the API.
- **The page reader cannot reach your network.** The tool that fetches a page
  over HTTP dials public addresses only.
- **A task can have a spending limit** on tokens and on model calls.
- **Nothing is sent to the author.** Data goes to the model provider and the
  channels you configure, and nowhere else.

The code does not enforce these, and the prompt asks for them: getting your
yes before a payment or a message to another person, and choosing which page
a card is typed into. [`SECURITY.md`](SECURITY.md) has the full list.

## Requirements

- Linux, to run it directly. The local browser, the sandbox for the memory
  writer and the box scripts assume it. On macOS or Windows, run the
  [container image](#the-container-image).
- Go 1.27 (`go.mod` pins toolchain 1.27.3), or any Go from 1.21 on, which
  downloads 1.27.3 the first time it runs here. No C compiler is needed.
- `make` and `curl`.
- `git` on the PATH.
- A key or sign-in for one model provider (see [Models](#models)).

These are needed only for the feature named:

| Feature | Needs |
| --- | --- |
| A real browser on this machine | Node 18 or later with `npx`, Chromium, `Xvfb`, `x11vnc`, `websockify`, noVNC |
| A hosted browser | A [Kernel](https://www.kernel.sh) key, Node 18 or later with `npx` |
| The daily memory write-up | `bwrap` (bubblewrap) |
| Reading a PDF | `pdfinfo`, `pdftotext` and `pdftoppm` (poppler-utils) |
| Search of the record by meaning | `llama-server` and an embedding model file, or an embeddings endpoint |
| WhatsApp | A Twilio account and a public HTTPS address |
| iMessage | A Linq account and a public HTTPS address |
| Calendar and mail | A Google OAuth client |

## Quickstart

```sh
make build                       # out/errata-agent and out/errata
cp .env.example .env             # then edit it: a token and one model provider
make serve                       # reads .env, listens on port 3839
```

The binary does not read `.env` itself. `make serve` and `scripts/serve.sh`
read it. If you run `./out/errata-agent serve` directly, export the variables
in your shell.

Send a message and read the reply over HTTP. No messaging account is needed:

```sh
TOKEN=$(cat data/token)          # or the ERRATA_AGENT_TOKEN you set in .env

curl -s -X POST http://127.0.0.1:3839/messages \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"text":"what is on the front page of example.com?"}'

curl -s -H "Authorization: Bearer $TOKEN" \
  'http://127.0.0.1:3839/events?type=channel.outbound&limit=5'
```

The first call returns a task id at once and the agent works in the
background. The second call lists what the agent said. `GET /status` shows
the provider, the model, the browser and which channels are on.

`http://127.0.0.1:3839/` is a page that takes the token, starts tasks and
shows their threads.

With no provider configured the server answers from a scripted mock that the
tests use. The start-up lines say so. The mock has no reply for a real
message, so the agent's reply says that and names this section; the server,
the token and the record all work, and the next step is [Models](#models).

With `ERRATA_AGENT_TOKEN` left empty in `.env` the server makes a random
token on first start and keeps it in `data/token`. There is no default token.
A token you set must be at least 16 characters.

The server listens on this machine only. To reach it from another machine
set `ERRATA_AGENT_HOST=0.0.0.0`.

## Models

`ERRATA_AGENT_MODEL_PROVIDER` names the provider. When it is unset the server
picks the first of these that has a credential: the ChatGPT sign-in, the
OpenAI-compatible endpoint, Anthropic, and then the mock.

| Provider | Settings |
| --- | --- |
| `openai-compatible` | `ERRATA_AGENT_OPENAI_API_KEY` or `OPENROUTER_API_KEY`. `ERRATA_AGENT_OPENAI_BASE_URL` defaults to OpenRouter. A base URL with no key works for a local server. |
| `anthropic` | `ERRATA_AGENT_ANTHROPIC_API_KEY`. The model id must start with `claude-`. |
| `openai-responses` | `ERRATA_AGENT_RESPONSES_API_KEY`. Never picked automatically: set the provider. `ERRATA_AGENT_RESPONSES_BASE_URL` points it at Azure OpenAI. |
| `codex-oauth` | Run `make login` and follow the device code. It uses a ChatGPT plan through the endpoint the Codex CLI uses. This is not an official integration; check that your plan's terms allow it. |

Set `ERRATA_AGENT_MODEL` for every provider except `codex-oauth`. The default,
`gpt-5.6-sol`, is a model of the ChatGPT sign-in. Set
`ERRATA_AGENT_VERDICT_MODEL` too: it is the model that checks a scheduled
watch, and its default is also a ChatGPT-plan model.

Web search comes from the provider on `codex-oauth` and `openai-responses`.
On the other two, set `BRAVE_API_KEY` or the agent has no web search.

## Browser

**Out of the box there is no browser.** The agent can still search and read
pages as text. When it tries to open a browser, the tool tells it that no
browser is configured, and it says so to you. The server prints
`browser: NONE` when it starts. Pick one of the two real browsers before you
ask the agent to sign in, fill a form or book anything.

`ERRATA_AGENT_BROWSER=fake` is a third value, for tests. It serves canned
pages, and what the agent reports from them is not real.

### Option 1: Chromium on this machine

Free, and the pages load from your own address. On Debian or Ubuntu:

```sh
sudo apt install nodejs npm xvfb x11vnc websockify novnc
npx playwright install --with-deps chromium
```

Then in `.env`:

```sh
ERRATA_AGENT_BROWSER=local
```

You can watch the browser and take it over through a live view. Its link
goes to this machine's network address and carries a password made for that
session. Set `ERRATA_AGENT_LOCAL_BROWSER_HOST=127.0.0.1` to keep it on this
machine.

The browser does not announce that it is automated, and the page reader sends
a desktop browser's User-Agent. Some sites forbid automated use in their
terms. You are responsible for where you send the agent.

The server looks for Chromium at `ERRATA_AGENT_LOCAL_CHROMIUM`, then
`/opt/google/chrome/chrome`, then Playwright's download directory, which is
where the second command above puts it. It refuses to start and names what
is missing when one of the programs is not on the PATH.

### Option 2: a hosted browser with an API key

No installs beyond Node. Get a key from [Kernel](https://www.kernel.sh), then
in `.env`:

```sh
ERRATA_AGENT_BROWSER=kernel
KERNEL_API_KEY=your-key
```

Each browser session is a VM on Kernel's side and is billed by Kernel.

## Channels

| Channel | How it is switched on |
| --- | --- |
| HTTP | Always on. `POST /messages`, as in the quickstart. |
| WhatsApp | `TWILIO_ACCOUNT_SID`, `TWILIO_AUTH_TOKEN`, `ERRATA_AGENT_PUBLIC_URL`, and the owner's phone number set on the page at `/`. Twilio posts to `/channels/twilio/whatsapp`. |
| iMessage | `LINQ_API_KEY` and `LINQ_WEBHOOK_SECRET`, and the owner's phone number. See `docs/LINQ.md`. |

## A public address

WhatsApp, iMessage and the Google sign-in need the server at a public https
address. You do not need a domain. `make tunnel` starts a Cloudflare quick
tunnel, which needs `cloudflared` and no account, and prints a
`trycloudflare.com` address. Put it in `.env` as `ERRATA_AGENT_PUBLIC_URL`
and restart the server.

That address changes when the tunnel restarts. `docs/TUNNEL.md` covers the
free ways to get one that stays the same (Tailscale Funnel, ngrok) and a
named Cloudflare tunnel on a domain you own.

### The vault

The vault is where the agent keeps what it needs to sign in and pay for you:
logins, cards, addresses and phone numbers. You type a value into a page the
server serves; you do not send it in a message. A login fills only on the
site it was saved for and on other hosts you approve.

The model does not receive a saved value. It sees names and the last four
digits, and the code types the value into the page. The value is removed from
the log and from messages.

Saved values are encrypted in the record with AES-256-GCM. The key is
`ERRATA_AGENT_VAULT_KEY` (`openssl rand -hex 32`). With that unset the server
makes a key file, `vault.key`, in the data directory on first start. Set the
variable to keep the key out of the data directory and its backups. Keep a
copy of the key: without it the saved values cannot be read. `SECURITY.md`
lists what the code enforces and what is left to you.

### Vault links

When the agent needs a password or a card it sends the owner a one-time link
to a page that takes it. The link starts with `ERRATA_AGENT_PUBLIC_URL`. With
that unset it starts with `http://127.0.0.1:3839`, which opens only on the
machine the server runs on. With `ERRATA_AGENT_HOST=0.0.0.0` it starts with
the machine's network address, and what is typed into the page travels over
plain http. Set a public https address before you use the vault from
anywhere else. The server prints the address it uses on the `links:` line
when it starts.

## Other optional parts

- **Calendar and mail.** Put a Google OAuth client file at
  `data/gmail-oauth-client.json` or name it in `GMAIL_OAUTH_CLIENT_FILE`,
  start the server, then run `errata-agent google-login`.
- **Search by meaning.** With `llama-server` on the PATH and the model file at
  `data/models/embeddinggemma-300M-Q8_0.gguf`, the record is also searched by
  embedding. Without them it is searched by words.
- **Boxes.** The agent can be given a Linux VM cloned from a Proxmox template.
  See `docs/BOX.md` and `scripts/pve`. It is off unless
  `ERRATA_PVE_TOKEN_SECRET` is set.

`.env.example` lists the settings a person running the server would change.

## The container image

```sh
cp .env.example .env   # then edit it
make image             # builds errata-agent:latest
docker compose up -d   # runs it with .env, the record in a volume, port 3839
```

The server in the image listens on every address of the container.
`compose.yaml` publishes the port on the host's loopback only. With
`ERRATA_AGENT_TOKEN` unset the token is in the volume, at `/data/token`.

The image holds the server, Chromium and the screen the local browser is
shown on. It is validated on Linux hosts: CI builds it and sends it a message
on every push. It should run wherever Docker does, macOS and Windows
included, and has not been tried there.

The container runs as an ordinary user, not root, with no added
capabilities. The memory writer's shell runs in a `bwrap` sandbox with no
network, and `bwrap` cannot start inside three of Docker's default
confinements: the seccomp filter, the AppArmor profile and the masking of
parts of `/proc`. `compose.yaml` switches those three off for this container,
and CI checks that `bwrap` runs in the image with them. Remove the
`security_opt` lines to keep Docker's defaults. The server then runs and the
daily memory write-up does not.

An Ubuntu host, 23.10 or later, also restricts what `bwrap` needs, and
nothing in `compose.yaml` can change that. Run this on the host, and put it
in `/etc/sysctl.d/` to keep it across restarts:

```sh
sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0
```

## Tests

```sh
make test       # vet, gofmt and the whole suite; uses no network and no model
make oss-check  # fails if the tree holds a string shaped like an API key
```

`make test` needs `bwrap` (bubblewrap) as well as `git`, because the tests of
the memory writer run its shell under it.

`make live` and `make prompt-gate` run trials against a real model and cost
money. The trial cases are in `trials/`, and the pages they use are served by
`make testsite` from `testsite/`.

## Layout

`docs/ARCHITECTURE.md` explains how the parts work together: the loop,
workers, the record, memory, the browser and the vault.
`AGENTS.md` is the short version for a coding agent: how to set the server
up, check it, call it over HTTP and change it.
`docs/OPERATIONS.md` is for the person who keeps it running: backups,
upgrades, https, and the token and key.

| Path | What is there |
| --- | --- |
| `cmd/errata-agent` | The server and its commands |
| `cmd/errata` | The command the agent runs inside a box |
| `internal/runner` | The loop that takes model turns and runs tool calls |
| `internal/tools`, `internal/prompts/schema` | The tools and the descriptions the model reads |
| `prompts/` | The prompt text, embedded in the binary |
| `internal/model` | The model providers |
| `internal/browser` | The browser providers |
| `internal/channel` | The messaging channels |
| `internal/store` | The record |
| `internal/turnlog` | The log of each model turn |
| `internal/vault` | Stored logins and cards |

## License

MIT. See `LICENSE`.
