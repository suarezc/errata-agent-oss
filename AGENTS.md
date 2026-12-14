# For a coding agent working in this tree

errata-agent is one Go binary. It is a server that takes text messages from
one person, the owner, and works for them with a model, a browser and a set
of tools. It writes everything it does to a SQLite file. `README.md` is the
setup guide for a person. `docs/ARCHITECTURE.md` explains how the parts work.
This file lists what an agent needs to set the server up, check it, call it
and change it.

## Set it up

The machine needs Linux, `git`, `make`, `curl` and Go. Any Go from 1.21 on
works: it downloads the toolchain `go.mod` pins the first time it runs here.

```sh
make build                # writes out/errata-agent and out/errata
cp .env.example .env      # the settings a person changes, each with a comment
make serve                # reads .env, listens on 127.0.0.1:3839
```

`make serve` stays in the foreground. The server is up when it prints a line
that starts `errata-agent listening on`. The lines under it say which model
provider answers, which browser is in use and what the token is when none was
set.

The binary does not read `.env`. Only `make serve` and `scripts/serve.sh` do.

Ask the person for these. Do not invent them:

- `ERRATA_AGENT_TOKEN`. Generate one with `openssl rand -hex 24`. When it is
  empty the server makes one and keeps it in `data/token`.
- `ERRATA_AGENT_VAULT_KEY`, when they want the key that encrypts saved
  secrets kept outside the data directory. Unset, the server makes
  `data/vault.key`.
- One model provider and its key. README, "Models", lists the variables. With
  no provider the server answers from a scripted mock: it starts and takes
  messages, and each reply says the mock has no reply for that prompt.
- A browser, when they want one. README, "Browser", lists the two choices and
  what each installs. With `ERRATA_AGENT_BROWSER` unset the agent can search
  and read pages and has no browser.
- A messaging channel, when they want one. README, "Channels". Each needs a
  public HTTPS address; `docs/TUNNEL.md` covers that.

## Check that it works

```sh
TOKEN=$(cat data/token)   # or the ERRATA_AGENT_TOKEN set in .env

curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:3839/status

curl -s -X POST http://127.0.0.1:3839/messages \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"text":"what is on the front page of example.com?"}'

curl -s -H "Authorization: Bearer $TOKEN" \
  'http://127.0.0.1:3839/events?type=channel.outbound&limit=5'
```

`POST /messages` returns a JSON object with a `taskId` at once. The agent
works after that. Each thing it says to the owner is an event of type
`channel.outbound`, with the words in `payload.text`. Ask `/events` again
until one appears.

## Call a running server from another program

Every request sends `Authorization: Bearer <token>`.

| Request | What it does |
| --- | --- |
| `POST /messages` with `{"text": "..."}` | Gives the agent a message from the owner. Returns the task id. |
| `GET /events?type=<type>&limit=<n>` | Reads the record. `channel.outbound` is what the agent said. |
| `GET /tasks`, `GET /tasks/{id}` | Lists tasks, or reads one task's thread. |
| `POST /tasks/{id}/cancel` | Stops a task. |
| `GET /status` | The provider, the model, the browser and which channels are on. |

`internal/server/routes.go` lists every route.

## Change the code

```sh
make test        # vet, gofmt and every test; no network, no key, no model
make oss-check   # fails if the tree holds a string shaped like an API key
```

`make test` needs `git` and `bwrap` (bubblewrap) on the PATH, because the
tests of the memory writer run its shell under `bwrap`.

`CONTRIBUTING.md` has the rules for a change. The ones an agent most often
breaks:

- `prompts/*.md` and the descriptions in `internal/prompts/schema` are what
  the model reads, and a test pins the tool descriptions by hash. After a
  deliberate change run `WRITE_TABLE_GOLDEN=1 go test ./internal/contract`.
- A tool result says what happened. It does not tell the model what to do.
- A comment is one to three lines and says what the code cannot. History goes
  in the commit message.
- Test data is invented. Add no real name, address, phone number or captured
  page.

`make live`, `make prompt-gate` and `scripts/trial-gate.sh` call a real model
and cost money. Run them only when the person asks for that run.

## Where things are

README, "Layout", maps the directories. `docs/ARCHITECTURE.md` ends with
"Where to start reading", which names the files to open first.
