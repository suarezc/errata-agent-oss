# The box: the agent's own machine

A box is a Proxmox VM where the agent's `bash` tool runs. Every command the
agent runs is a command in that shell. Capability beyond the box's own
filesystem goes through one binary, `errata`, which talks to the server. The
server code is in `internal/boxes` (Proxmox client, warm pool, ledger),
`internal/execd` (exec daemon) and `internal/cli` (the `errata` binary,
`cmd/errata`). `docs/RUNBOOK.md` has the host procedures.

## Trust model

The capability wall is the network, not the filesystem. Nothing on a box is
worth keeping: a damaged box is destroyed and a new one minted. The vault, the
record and the model keys stay on the server.

A box holds two credentials, and neither is worth anything off the box:

- the exec token, which authorises commands on that box and nothing else;
- the bridge token, which is scoped to one server scope, expires and can be
  revoked.

No vault value, model key or sign-in is ever on a box.

## What is on a box

- A Debian base with bash, coreutils, grep, sed, awk, jq, curl, git and xz.
- `/usr/local/bin/errata`, downloaded at boot from the server. It has one
  family namespace per capability, `--help` text for each verb, and a `--json`
  flag. Every call carries its own routing ids, so a send cannot go to the
  wrong thread by omission.
- `/work`, read-write scratch. Oversized tool results are written here, and
  artifacts are composed here before `errata` ships them.
- `/memory`, a read-only copy of the agent's memory pages.
- The exec server, `errata exec-server`, which runs as root. `POST /exec` runs
  one command as `bash -c` in `/work`, `POST /put` writes one file under it,
  and `GET /health` answers `{"ok":true}`. Nothing else.

The server binary, the data directory, `.env`, vault material and model keys
are never on a box.

## Sessions and the record

- A run has one persistent shell. Every command and its output is a turn-log
  line, so the shell's history is searchable (`errata transcripts search`).
- Worker boxes are destroyed when the run ends. Anything worth keeping is shipped
  through `errata` first (artifact, message, proposal).
- A conversation's main shell runs on one box that stays leased across turns, so
  its `/work` persists. The box is leased by the first command a conversation
  runs. When the janitor has destroyed it, the next command leases a new one with
  an empty `/work`.
- Tool results too big for the model's window are written whole to
  `/work/answers/<tool>-<line>.txt`. The result names the file. A server with no
  pool has nowhere to write, so results enter whole.

## Invariants

- No secret is readable inside a box.
- Every command and output is on the record before the model sees it.
- Destroying a box leaves no orphan process, mount or lease.
- The exec token is minted per box, never written to the Proxmox host, sent
  once, in the answer to the box's first announcement, and dies with the box.
- No box mounts another box's filesystem. A file crosses boxes only as an
  attachment through the bridge.
- Only the main shell's `/work` is expected to last, and only while its box
  lives.

## Where boxes run

The `errata` CLI, the workspace and the record are the same whatever the box
runs on. A VM on a Proxmox host is the supported kind: it has its own kernel, so
a hostile command cannot reach the host's kernel, and the VM's size is the
resource limit (2 vCPU, 2 GiB, 16 GiB by default). Worker boxes are linked
clones of one template, which makes a clone cheap.

## Minting

The server reads these from `.env`:

```
ERRATA_PVE_URL=https://192.0.2.10:8006
ERRATA_PVE_TOKEN_SECRET=<the API token's secret>
ERRATA_PVE_INSECURE=1          # when the API certificate is self-signed
ERRATA_BOX_HOME=http://192.0.2.20:3839
# optional: ERRATA_PVE_TOKEN_ID (errata@pve!boxes), ERRATA_PVE_NODE (proxmox),
# ERRATA_BOX_POOL (warm pool size, 3), ERRATA_BOX_PREFIX, ERRATA_BOX_VMIDS,
# ERRATA_BOX_CEILING, ERRATA_BOX_BRIDGE_BIN (the errata binary, out/errata)
```

`ERRATA_PVE_TOKEN_SECRET` turns minting on. A secret with no `ERRATA_PVE_URL` or
no `ERRATA_BOX_HOME` refuses to start, because a box that cannot announce itself
never becomes ready. `ERRATA_BOX_HOME` must name the server by IP address, since
firewall rules take addresses.

Boxes come from a warm pool: a few clones stay booted and are leased at once,
and a replacement is cloned after each lease ends. A full clone and cloud-init
boot takes 10 to 20 seconds, which is too long to wait on the spawn path.

VM ids are minted explicitly from 9300 to 9399 (`ERRATA_BOX_VMIDS` changes the
range). The Proxmox `/cluster/nextid` call returns low ids and is not used. The
ledger, the `boxes` table, records each box's VM id, channel, state and times,
so an orphan sweep is a query. A box that will not die is destroyed through the
API by the VM id in its row.

### The announcement

The boot script on the template announces the box. The box's name is its
bootstrap credential. The minting token cannot write a snippet to the host's
storage, so the per-box secret travels in the one field a clone takes. A box is
cloned as `errata-box-<vmid>-<nonce>`, cloud-init makes that the hostname, and
the script posts the hostname and the box's address to `<ERRATA_BOX_HOME>/boxes/ready`.

The name authorises one transition, from minting to ready, on a row the server
wrote. Whoever can list the pool can read it, and it is worth nothing else.
`scripts/pve/HOST-BRIEF-3.md` lists what the template holds, and the boot
script is `internal/boxes/ready.sh`.

### The exec token

- It is minted with the row and stored as a credential (integration `box`,
  labelled with the box's name). It is not a column of `boxes`, because the
  model's `sql` tool reads `boxes` and cannot read credentials.
- The server sends it once, in the answer to the first ready post:
  `{"ok":true,"exec_token":"<32 hex>"}`. At that moment the server knows the
  name matched a row it wrote. Later announcements get `{"ok":true}` and no
  token, because the name is not secret. It appears in the events a sweep writes.
- A box that crashed after the answer and before saving the token never serves.
  The sweep destroys it and the pool mints another.
- The box writes the token to `/run/errata-box.token` (tmpfs, mode 0600) and
  runs `errata exec-server --port 8080 --token-file /run/errata-box.token`. A
  service restart reuses the file. A reboot loses it, and the box announces again.
- `GET /boxes/bridge` serves the `errata` binary with no token. The box has no
  credential until that binary runs, and a binary is not a secret.

## A box that stays up

Before each `bash` command the server calls the leased box's `GET :8080/health`
with a 3-second limit. When the box does not answer:

1. The server writes `box.down`.
2. It writes `onboot`, the NIC's `firewall=1` and the firewall rules to the VM,
   starts the VM unless Proxmox says it runs, and writes `box.start`.
3. It waits up to 90 seconds. The restarted box has lost its token (`/run` is
   tmpfs), so it announces again. While the server is waiting, it answers with a
   new token when the name and nonce match the row and the request comes from
   the address the box first announced. The new token is filed as the box's
   newest credential. The server writes `box.ready` with `again: true`, then
   `box.up`.
4. When the box does not answer in time, or Proxmox refuses the start, the server
   destroys the box (`box.destroyed`) and leases the conversation a new one
   (`box.replaced`). When it cannot get a new box, it writes `box.lost`.

The `bash` result does not say which happened. The events do, and the model can
read them with `sql`. A restarted box keeps its `/work`. A new box has an empty
one.

The server sets `onboot=1` on every box, so boxes start with the host. A box the
host starts has no token. Its boot unit exits and systemd retries every 5
seconds. The server re-arms the box the first time a command needs it.

## Egress

At mint the server writes this VM firewall to the box:

| Part | Setting |
|---|---|
| options | `enable=1`, `dhcp=1`, `policy_in=DROP`, `policy_out=DROP` |
| out rule | ACCEPT tcp to the server's IP, on the port in `ERRATA_BOX_HOME`. This carries the announcement, the bridge download and the `errata` CLI. |
| in rule | ACCEPT tcp from the server's IP to port 8080, the exec daemon |
| net0 | `firewall=1` added; MAC and bridge kept |

Replies pass, because pve-firewall accepts ESTABLISHED,RELATED traffic. DNS,
NTP, the Proxmox API, the rest of the LAN and the internet are dropped. A box
whose firewall cannot be written is destroyed and never started. The rules
apply only while the datacenter firewall is on (`docs/RUNBOOK.md`, Firewall).
With the firewall off, boxes reach the open network.

The minting token needs `VM.Config.Network` (net0 and the VM firewall),
`VM.Config.Options` (onboot) and `VM.Audit` (reading the config and rules).

## The template

`scripts/pve/box-template.sh` rebuilds the template with python3,
poppler-utils, Chromium and fonts (Noto core, CJK and color emoji, DejaVu,
Liberation). It builds in a separate VM that has no VM firewall, so the build
reaches the Debian mirrors, and destroys that VM at the end. Commands run as
root, so Chromium needs `--no-sandbox`, for example
`chromium --headless --no-sandbox --print-to-pdf=out.pdf page.html`.

The template is Debian genericcloud with `qemu-guest-agent`, an empty machine-id
(otherwise clones fight over one DHCP lease), no SSH keys, cpu type `host`, and
discard on. A box takes about 9 seconds from clone to answering `/health`. The
guest agent stays in the template as a debugging door for the operator. The
minting token cannot use it, because its role lacks `VM.Monitor`.

The image keeps a locked, keyless `debian` user from the build boot.

## Removing the setup

One step each: `qm destroy 9200 --purge`; `pveum pool delete errata-boxes`;
`pveum user delete errata@pve`; `pveum role delete ErrataBoxOps` and
`pveum role delete ErrataBoxNet`; `rm /root/errata-boxes.token`.
