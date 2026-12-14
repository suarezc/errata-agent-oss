# Ablation

An ablation is the same questions asked of two or more builds, and read off
against each other. Everything here exists so that a night of them is a
command rather than an evening.

## What a condition is

One **condition** is one build of the agent — a commit, or a commit with a
prompt edit — run against one copy of the internal test site, on its **own
private server** over a **copy of the database**:

- its own port (never 3839, which is the main server's);
- its own data directory, so its tasks, steps and turn logs are its own;
- the WhatsApp settings deleted out of the copy, so nothing a condition does
  at two in the morning reaches the owner's phone;
- its own copy of the test site, on its own port, with its own tunnel.

Two conditions sharing a site share a ledger, and a ledger is what the checks
are read off. `errata-agent trial --site <local-url>` is what says which copy
this run is against: the ledger is reset before each condition and read after
it *there*, and the goals — which are written against the canonical
`http://127.0.0.1:3949` — are rewritten to `$ERRATA_TESTSITE_PUBLIC_URL` for
a browser that is not on this machine.

## Why the acceptance is scripted

Every proposal a condition raises is a press on a site we wrote, on a page
nobody is paying for. There is no money and no third party in it, so the
person the gate exists for has nothing to decide — and twelve runs is twelve
sittings. `run_condition.sh` runs a poller that accepts pending proposals, and
it is narrow on purpose: only on that condition's private server, and only for
tasks created after the database copy was taken. It is not a way to accept
proposals; it is a way to not need a person for a press on our own fixture.

## Why the site needs a tunnel

The browser is in Kernel, somewhere else entirely, and the test site listens
on this machine. A goal that says `127.0.0.1` says nothing to it. So each site
gets a quick tunnel, and the tunnel's address goes in
`$ERRATA_TESTSITE_PUBLIC_URL` for that condition — one per site, because two
conditions behind one tunnel are two conditions on one site.

## …unless the browser is on this machine

`--browser local` runs the condition on a headful Chromium here instead: a
Xvfb screen, Playwright's own Chromium on it, and x11vnc plus websockify so
the live view is still a page a person can open and take over in. It is the
same Playwright MCP sidecar at the same pinned version over the same CDP
endpoint, so what the driver reports is the same; it is free, and nothing caps
how many run at once but this machine's memory.

Then the browser and the site are on the same machine, so there is no tunnel
and the two site URLs are the same one:

```sh
scripts/ablation/run_condition.sh --browser local B out/errata-agent-B 3941 \
  http://127.0.0.1:3961 http://127.0.0.1:3961 data/ablation/x3.json
```

It needs `Xvfb`, `x11vnc` and `websockify` on PATH and Playwright's Chromium
under `~/.cache/ms-playwright` (`npx playwright install chromium`). The live
view is `http://<this machine>:<port>/vnc.html`, on the LAN address the server
found — `ERRATA_AGENT_LOCAL_BROWSER_HOST` says otherwise.

## Running one

```sh
# the trials, three times over
python3 scripts/ablation/triple.py trials/testsite.json data/ablation/x3.json 3

# a site per condition, each with its own tunnel
ERRATA_TESTSITE_PORT=3961 out/testsite &
cloudflared tunnel --url http://127.0.0.1:3961     # prints https://<words>.trycloudflare.com

# the condition itself
scripts/ablation/run_condition.sh B out/errata-agent-B 3941 \
  https://<words>.trycloudflare.com http://127.0.0.1:3961 data/ablation/x3.json
```

Records land in `data/ablation/records-B/`. Everything the script writes is
under `data/`, which is gitignored.

## Reading them

The numbers are on the trial records, counted by `internal/metrics`, the same
code the agent's own `/metrics.json` and `/metrics.html` use.

```sh
errata-agent metrics --trials data/ablation/records-B
errata-agent metrics --trials data/ablation/records-B --compare "A,B"
```

Or, for the records this server itself holds, the **Trials** and **Compare**
views at `/metrics.html`. Compare groups by fixture (the trial's name with the
`-rN` off it) and shows the conditions side by side, as means over the runs.
