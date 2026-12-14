# Security

## Report a vulnerability

Use GitHub's private report form: the repository's **Security** tab, then
**Report a vulnerability**. Do not open a public issue for it. Say what you
did, what happened and which commit you ran. You get an answer within a week.

## What the server is built for

One person runs the server on a machine they control, and it works for that
person alone. It has no accounts, no tenants and no hosted service. The
controls below are written for that case.

The model reads web pages and mail, which other people write. The design
assumes that text will sometimes try to steer the model, and limits in code
what a steered model can reach.

## What the code enforces

None of these depends on the model following an instruction. Each names the
file to read.

### Saved secrets

- **The owner types a secret into a page, not into the chat.** The page is
  served by this server, and its link lasts 30 minutes. A link that takes a
  value stops working once the value is saved. A link that shows saved values
  shows them once. (`internal/vault/request.go`)
- **The model is not given a saved value.** It can list names, usernames,
  sites and the last four digits of a card or phone. To use a value it calls
  `vault_fill`, and the code types the value into the page field. The tool
  that lets the model query the record refuses the vault tables, the provider
  keys and the settings. (`internal/runner/vault.go`,
  `internal/store/sqlread.go`)
- **A value the code typed is removed from what the model reads back.** The
  page text returned after an action, the turn log, the events and every
  message are searched for the exact value, and it is replaced. A page that
  shows the value in another form, for example with spaces added, is not
  caught. (`internal/runner/secrets.go`)
- **A login fills only on its own site.** That is a host under the registered
  domain it was saved for, or a host the owner approved on the vault page.
  The code refuses any other host and writes `credential.refused` to the
  record. (`internal/runner/loginhost.go`)
- **Saved secrets are encrypted in the database.** Logins, cards, provider
  keys, sign-in tokens and the keys owner sessions are signed with are sealed
  with AES-256-GCM. Each value is bound to its table and row, so a value
  copied to another row does not open. A value found in the clear is not
  used. A server given the wrong key refuses to start.
  (`internal/store/seal.go`)

### Who can give the agent work

- **There is no default token.** With `ERRATA_AGENT_TOKEN` unset the server
  makes a random token on first start and keeps it in the data directory. A
  token shorter than 16 characters is refused. The token is compared in
  constant time. (`internal/server/server.go`)
- **The server listens on loopback** unless `ERRATA_AGENT_HOST` names another
  address.
- **Other websites cannot call the API.** The server sends no CORS header
  unless `ERRATA_AGENT_CORS_ORIGIN` names one origin.
- **A sign-in code cannot be guessed.** The code that gives the owner a
  browser session is 8 digits, lasts 5 minutes and is void after 5 wrong
  tries. (`internal/owner/login.go`)
- **A webhook is checked** by the provider's request signature and then by
  the owner's phone number.
- **Code does not act on outside text.** Work starts from a message from the
  owner or from a timer the agent set. Text on a page, in an email or in a
  worker's report is content the model reads.

### What each part of the agent can do

- **A worker drives the browser and fills saved logins.** It holds no tool
  that sends its own words to the owner or to anyone else. It can put a
  question to the main agent, and it can ask for the vault page link to be
  sent to the owner.
- **The main agent talks to the owner.** It holds no tool that clicks, types
  or fills on a page.
- **The model's text is not delivered.** Its words reach the owner only
  through a `tell` call, and each one is an event in the record. The code
  itself sends four fixed notices: a one-time link, a failed run, a cancelled
  task and a task stopped by a spending limit.
- **The page reader dials public addresses only.** The `open` tool, which
  fetches a page over HTTP, refuses loopback, private and link-local
  addresses on the first request and on every redirect.
  (`internal/tools/open.go`)
- **The memory writer's shell is sandboxed.** It runs under `bwrap` with no
  network and can write only its own workspace. (`internal/desk/desk.go`)

### Spending

`ERRATA_AGENT_TASK_TOKENS` and `ERRATA_AGENT_TASK_MODEL_CALLS` set the most
tokens and the most model calls one task may use, counted across the main
agent and its workers. The code stops a task that reaches either, writes
`task.over_limit` to the record and tells the owner. Both are unset by
default. (`internal/core/limit.go`)

### The browser's live view

The owner can watch the local browser and take it over. Each session's live
view asks for a password made for that session, which the link carries, and
listens on the one address the link names. Set
`ERRATA_AGENT_LOCAL_BROWSER_HOST=127.0.0.1` to keep it on this machine.
(`internal/browser/local.go`)

### Where data goes

- The record, the vault and the browser profile are files under
  `ERRATA_AGENT_DATA`. The database, the key file and the token file are
  readable by their owner alone (mode 600).
- The server sends data only to the services you configure: the model
  provider, the message channels, the search API, and Google if you sign in.
  The browser goes to the sites the agent visits. Nothing is sent to the
  author of this software. The `feedback` tool files a report in the local
  record.
- Each model call, tool call, message and vault refusal is an event in the
  record. You can read what the agent did and what it was given when it did
  it.

## What the code does not enforce

These are the model's to follow. The prompt asks for each, and a page that
misleads the model can defeat it.

- **Your yes before money moves or a message goes to another person.** The
  prompt tells the agent to ask first. No code checks that it did before a
  payment form is submitted or `mail_send` sends from your Gmail.
- **Which page a card, address or phone number is typed into.** Only logins
  are bound to a site. A card fills on the page the worker is on.
- **What the agent does on a page it was sent to.** A page can still mislead
  a worker about what to do on that page's own site.

Read what the agent asks you to approve, give it a card with a limit, and set
the spending limits.

## What you are responsible for

- **Keep the vault key apart from the database.** Without
  `ERRATA_AGENT_VAULT_KEY` the key file sits in the data directory. A copy of
  the database alone is then unreadable, and a copy of the whole directory is
  not. Set the variable from a secret store to keep the key out of the
  directory and its backups. A lost key cannot be recovered: the saved
  secrets have to be entered again.
- **Protect the data directory as you protect `~/.ssh` or a browser
  profile.** Encryption covers the saved secrets. The rest of the record
  (messages, pages the agent read, screenshots) and the browser's signed-in
  sessions are protected by file permissions. Put the directory on an
  encrypted disk or volume.
- **Use https from outside the machine.** The server speaks plain http. Put
  a tunnel or a TLS proxy in front of it; `docs/OPERATIONS.md` says how. Some
  pages take the token in the address (`?token=`), so the server sends
  `Referrer-Policy: no-referrer`, and the token can still appear in that
  browser's history.
- **Choose the model provider.** What the agent reads and writes is sent to
  the provider you configure. Saved vault values are not.
- **Respect the sites you send it to.** The browser does not announce that it
  is automated. Some sites forbid automated use.

## The container image

The container runs as an ordinary user (uid 10001), not root, with no added
capabilities. `compose.yaml` switches off Docker's seccomp filter, its
AppArmor profile and its masking of `/proc` for this container, because the
`bwrap` sandbox above cannot start inside Docker's defaults. Remove those
three lines to keep Docker's defaults; the server then runs without the
daily memory write-up. Run the server directly on Linux to have both.

## What is out of scope

The fake browser, the stubs under `internal/*stub`, the test site and the
trial harness are for tests. A report against them is welcome when the same
fault reaches the server.
