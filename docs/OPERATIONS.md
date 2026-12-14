# Running the server

This page is for the person who keeps a server running: where its data is,
how to back it up, how to upgrade it and how to put it behind https.

## What is in the data directory

`ERRATA_AGENT_DATA` (`data/` by default) holds everything the server keeps.

| Path | What it is |
|---|---|
| `errata-agent.db`, `-wal`, `-shm` | The record: messages, tasks, events, the vault, settings |
| `vault.key` | The key saved secrets are encrypted with, unless `ERRATA_AGENT_VAULT_KEY` is set |
| `token` | The API token the server made, unless `ERRATA_AGENT_TOKEN` is set |
| `memory/` | The memory tree, a git repository of Markdown files |
| turn logs, artifacts, screenshots | What each model call was given and what each tool returned |
| the browser profile | Chromium's files, with the sites the agent is signed in to |

The server makes the database, the key and the token readable by their
owner alone.

## Run it as a service

A systemd user unit that restarts the server when it stops:

```ini
[Unit]
Description=errata-agent
After=network-online.target

[Service]
WorkingDirectory=%h/errata-agent
ExecStart=%h/errata-agent/scripts/serve.sh
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
```

`GET /status` with the token answers when the server is up. A restart loses
no task, promise or timer; `docs/ARCHITECTURE.md`, "Restart", says what
happens to work a worker had in hand.

## Back up and restore

Stop the server and copy the data directory. That is the whole backup.

To back up while the server runs, copy the database with SQLite's own
backup, then copy the rest:

```sh
sqlite3 data/errata-agent.db ".backup '/backup/errata-agent.db'"
rsync -a --exclude 'errata-agent.db*' data/ /backup/
```

Keep `vault.key`, or the value of `ERRATA_AGENT_VAULT_KEY`, with the backup
or somewhere safer. Without it the saved passwords and cards in a restored
database cannot be read and have to be entered again. A backup that holds
the key and the database together can be read by whoever holds it, so
encrypt the backup.

To restore, stop the server, put the directory back and start the server.

## Upgrade

Build the new version and restart. The server brings the database to the
current schema when it opens it, and each change is written to be applied
once. Take a backup first: there is no downgrade path.

## How the record grows

The record is append-only. The server deletes no event, message or turn log,
and the data directory grows with use. Screenshots and turn logs are the
largest part. Put the directory on a disk with room to grow, and watch its
size. To start over, stop the server and move the directory away.

## Put it behind https

The server speaks plain http. On its own machine that is loopback only.
To reach it from elsewhere, put one of these in front of it and leave
`ERRATA_AGENT_HOST` at its default:

- A tunnel. `docs/TUNNEL.md` covers Cloudflare's.
- A reverse proxy that terminates TLS, such as Caddy or nginx, forwarding to
  `127.0.0.1:3839`.

Set `ERRATA_AGENT_PUBLIC_URL` to the https address. The links the agent
sends, the vault page among them, then start with it.

## The token and the key

- **Change the token**: set a new `ERRATA_AGENT_TOKEN`, or delete
  `data/token`, and restart. Owner sessions signed in by code keep working.
- **Move the vault key out of the data directory**: put the contents of
  `vault.key` in `ERRATA_AGENT_VAULT_KEY`, restart, check that the start-up
  line names the variable, then delete the file.
- **Change the vault key**: not supported yet. The key a record was sealed
  with is the key it needs.

## Limits to set before you rely on it

| Setting | What it limits |
|---|---|
| `ERRATA_AGENT_TASK_TOKENS` | Tokens one task may use |
| `ERRATA_AGENT_TASK_MODEL_CALLS` | Model calls one task may make |
| a spending limit at the model provider | Everything else |
