# Runbook: boxes on Proxmox

A box is a Proxmox VM that the agent's `bash` tool runs commands on. This
runbook is for an operator who runs the server with boxes on their own Proxmox
host. The addresses in it are documentation examples: 192.0.2.10 is the
Proxmox host and 192.0.2.20 is the server. Use your own. Every command runs as
root on the Proxmox host unless it says otherwise. `docs/BOX.md` explains how
boxes work.

Defaults in the code: the template is VM 9200, boxes are VMs 9300-9399 named
`errata-box-<vmid>-<nonce>`, and they live in the pool `errata-boxes`. Gate
boxes use 9400-9449. VM 9299 is the template build VM.

`ERRATA_BOX_HOME` in `.env` must name the server by IP address, for example
`http://192.0.2.20:3839`. Proxmox firewall rules take addresses, not names, so
a server with a Proxmox token and a host name there refuses to start.

## Set up

Once, on the Proxmox host:

1. Make the template VM 9200 from a Debian stable genericcloud image: cloud-init
   enabled, `qemu-guest-agent` installed, 2 vCPU, 2 GiB RAM, 16 GiB disk, NIC
   on `vmbr0` with DHCP. Run `cloud-init clean --machine-id`, leave no SSH
   keys in the image, and run `qm template 9200`.
2. Create the pool: `pveum pool add errata-boxes`.
3. Create the user `errata@pve` and a token with privilege separation off
   (`pveum user token add errata@pve boxes --privsep 0`). Save the secret.
4. Create the role `ErrataBoxOps` and grant it to the user on `/pool/errata-boxes`
   and `/vms/9200`. The role needs the privileges to clone, allocate, configure,
   power-manage and audit VMs and to use datastore space, for example
   `VM.Allocate VM.Clone VM.Audit VM.PowerMgmt VM.Config.Network VM.Config.Options
   VM.Config.Cloudinit VM.Config.Disk Datastore.AllocateSpace Datastore.Audit`.
   Leave out `VM.Monitor` and `VM.GuestAgent.*`, so that the token cannot run
   commands in a box. When Proxmox refuses a call, its message names the missing
   privilege. Proxmox 9 also needs a role with `SDN.Use` on the bridge
   (`ErrataBoxNet`, on `/sdn/zones/localnetwork/vmbr0`).
5. Run `SERVER=192.0.2.20 sh box-template.sh` to install the boot script,
   packages and fonts into the template ("Rebuild the template").
6. Put the settings in the server's `.env`: `ERRATA_PVE_URL=https://192.0.2.10:8006`,
   `ERRATA_PVE_TOKEN_SECRET`, `ERRATA_PVE_INSECURE=1` when the API certificate is
   self-signed, and `ERRATA_BOX_HOME`. Keep the secret in a root-only file on the
   host, for example `/root/errata-boxes.token`.
7. Start the server. The pool mints boxes within about 15 seconds.

The `box-template.sh` you copy to the host must have this checksum
(`sha256sum box-template.sh`):

```
want=5c1036c2057bbfb790de09fa7458bfaedb2ce7753d751529b8b35aefc2d5b3de
```

## Check

- `select vmid, state, channel, address from boxes where state in ('ready','leased','minting');`
  on `data/errata-agent.db` lists the live boxes.
- `select at, type, payload from events where type in ('box.down','box.start','box.up','box.replaced','box.lost') order by id desc limit 20;`
  shows recent recoveries.
- `qm list | grep errata-box` shows each box and whether it runs.

## Rebuild the template

A linked clone keeps the old template's disk in use, so 9200 can be replaced
only after every box cloned from it is gone.

1. `grep 9200 /etc/pve/jobs.cfg /etc/pve/vzdump.cron`. The script runs
   `qm destroy 9200 --purge`, which also removes 9200 from any backup job.
   `qm config 9299` must fail, because the script builds in VM 9299.
2. `SERVER=192.0.2.20 sh box-template.sh` builds the image in VM 9299 while the
   server runs. When boxes still use 9200, it stops and names them.
3. Stop the server, destroy the named boxes
   (`qm stop <id>; qm destroy <id> --purge`), and run the script again. It
   replaces 9200, restores the ACL for the API user, destroys 9299 and ends with
   "done".
4. Start the server. The janitor marks the old rows gone and mints new boxes.

The template holds python3, poppler-utils, Chromium and fonts for Latin, CJK
and emoji. Commands run as root, so Chromium needs `--no-sandbox`.

## Firewall

The server writes a firewall to each box: policy DROP in both directions, out
to the server's port only, in from the server to port 8080 only. Proxmox
enforces it only when all of these hold:

- the datacenter firewall is on (`enable: 1` in `/etc/pve/firewall/cluster.fw`);
- the node firewall is on (`enable` in `/etc/pve/nodes/<node>/host.fw`, on when
  absent) and `pve-firewall status` says running;
- the box's NIC has `firewall=1` and the box's own firewall is on (the server
  sets both).

Turning on the datacenter firewall also filters traffic to the host. The
default input policy is DROP. Proxmox then accepts the web UI (8006), SSH (22),
SPICE (3128) and VNC (5900-5999) only from the network it detects as local, or
from the `management` IPSet when one exists. Check first:

1. `pve-firewall localnet` names the local network. It must include the
   server, or the server cannot reach the API on 8006, and every address you
   manage the host from. If you reach the host over a VPN or another subnet,
   add those networks to a `management` IPSet (Datacenter, Firewall, IPSet).
2. `ss -tulpn` lists what the host serves. Any service another machine needs
   (NFS, SMB, DNS, a metrics exporter, a backup server) needs a datacenter IN
   rule first.
3. `grep -l 'enable: 1' /etc/pve/firewall/*.fw` and
   `grep -l 'firewall=1' /etc/pve/qemu-server/*.conf /etc/pve/lxc/*.conf` list
   the guests whose own rules start to apply. Read each one. The server's
   container is filtered only if it is on both lists.
4. `cat /etc/pve/firewall/cluster.fw /etc/pve/nodes/<node>/host.fw` shows the
   current policies. If `host.fw` has `nftables: 1`, `policy_forward` must be
   ACCEPT (the default).

Then turn it on with a timer that turns it off again, from a console or an SSH
session on the local network:

```
systemd-run --on-active=10min --unit=fw-undo pvesh set /cluster/firewall/options --enable 0
pvesh set /cluster/firewall/options --enable 1
```

Check the web UI, SSH, and from the server
`curl -sk -o /dev/null -w '%{http_code}\n' https://192.0.2.10:8006/api2/json/version`,
which answers 401. When all three work, `systemctl stop fw-undo.timer`. If you
are locked out, the firewall turns off after 10 minutes.

## Verify a box

The guest agent reaches a box through the host, not the network, so it works
whatever the firewall does. Pick a running box `<id>` and its address `<ip>`
from `qm list` and the `boxes` table.

- Server reachable, answers 200 (or 404 when no bridge binary is built):
  `qm guest exec <id> -- curl -sS -m 5 -o /dev/null -w '%{http_code}' http://192.0.2.20:3839/boxes/bridge`
- Internet blocked, exits 6 or 28:
  `qm guest exec <id> -- curl -sS -m 5 http://198.51.100.7/`
- Proxmox API blocked, exits 28:
  `qm guest exec <id> -- curl -sk -m 5 https://192.0.2.10:8006/`
- Rest of the LAN blocked, exits 28:
  `qm guest exec <id> -- curl -sS -m 5 http://192.0.2.1/`
- Exec daemon reachable, from the server:
  `curl -sS -m 5 http://<ip>:8080/health` answers `{"ok":true,...}`.
- On the host, `qm config <id> | grep -E 'onboot|net0'` shows `onboot: 1` and
  `firewall=1`, and `pvesh get /nodes/<node>/qemu/<id>/firewall/rules` lists
  the two rules.

## Gate boxes

`make prompt-gate` gives each lane its own box, so the model in a lane has the
`bash` tool. A lane's box is named `errata-gate-<lane port>-<vmid>-<hex>`, has
a VM id in 9400-9449, and is in the pool `errata-boxes`. The lane's server
listens on the server's address at its own port, from 4101 up, and the box's
firewall lets it reach only that port. The gate destroys each lane's box when
the lane ends, and destroys every gate box when a run starts and ends. A lane's
slot of four VM ids goes to the next lane only after the pool holds none of its
boxes. When that sweep fails, the slot stays taken until the run ends, and the
lane's log says so. `scripts/trial-gate.sh` has the settings: `GATE_BOXES=0`
runs without boxes, and `GATE_BOX_PARALLEL` sets how many lanes with boxes run
at once.

Before the first gate run with boxes:

1. Build the template with the current `box-template.sh`. Its boot script sends
   a box named `errata-gate-<port>-...` to that port on the server.
2. Run the server from the same commit or later. An older server writes a
   `box.orphan` event every 15 seconds for each gate box in the pool.
3. Check that the server accepts the lane ports from the boxes. When the
   server's container has its own firewall on, add
   `IN ACCEPT -p tcp -dport 4100:4399` under `[RULES]` in its
   `/etc/pve/firewall/<ctid>.fw`.
4. Each box takes 2 GiB and a lane holds at most two. Set `GATE_BOX_PARALLEL`
   so that the lanes fit in the host's free memory.

`qm list | grep errata-gate` lists the gate boxes. After a run it lists none.

A clone the host refuses is recorded in the lane's `boxes` table, in `note`.
"dataset already exists" means a destroyed VM left its disk behind. The pool
then mints the next VM id, and the disk stays until it is removed. See "Box
volumes left behind".

## Box network

By default boxes use `vmbr0` and DHCP. A few hundred box clones can take every
lease in a small router's DHCP pool, and then new boxes boot with no address.
The box network takes the boxes off the LAN:

- `vmbr1` is a host bridge with no physical port. The host holds 10.99.0.1/16
  on it, forwards 10.99.0.0/16 and masquerades it out `vmbr0`. Boxes reach the
  internet through the host.
- The server's container holds 10.99.0.2/16 on `eth1`, on `vmbr1`. Boxes reach
  the server at `http://10.99.0.2:<port>`.
- `vmbr1` has no DHCP. At clone the server sets `net0` to `vmbr1` and
  cloud-init `ipconfig0` to `ip=10.99.<vmid/256>.<vmid%256>/16,gw=10.99.0.1`.
  VM 9300 is 10.99.36.84. A VM id always gets the same address.
- The boot script reads the box's default gateway. When it is 10.99.0.1, the box
  announces to 10.99.0.2. Otherwise it announces to the server's LAN address, so
  the same template also works on `vmbr0` with DHCP.

Settings in `.env`:

| Setting | Value | Unset |
|---|---|---|
| `ERRATA_BOX_NET` | `fixed` | `dhcp`: boxes keep the template's bridge and DHCP |
| `ERRATA_BOX_NET_BRIDGE` | `vmbr1` | `vmbr1` |
| `ERRATA_BOX_NET_GATEWAY` | `10.99.0.1` | `10.99.0.1` |
| `ERRATA_BOX_NET_SERVER` | `10.99.0.2` | `10.99.0.2` |

`ERRATA_BOX_HOME` keeps the server's LAN address. With `ERRATA_BOX_NET=fixed`
the server keeps its port and replaces its host with `ERRATA_BOX_NET_SERVER`.
`scripts/trial-gate.sh` passes the four settings to each lane.

### Switch to the box network

1. On the host, from its own shell (SSH or the web UI's node shell, not from
   the server's container): read `scripts/pve/box-network.sh`, then run
   `sh box-network.sh`. It backs up `/etc/network/interfaces`, adds `vmbr1`,
   runs `ifreload -a`, turns on forwarding, loads the masquerade rule, gives the
   API user the `ErrataBoxNet` role on `vmbr1`, and adds `eth1` to the server's
   container. It ends with "done".
2. In the container, `ip -br addr show eth1` shows 10.99.0.2/16.
3. Rebuild the template (above) so that the boot script has the box-network
   logic.
4. Add the four settings above to `.env` and restart the server. Within a minute
   the janitor mints boxes with 10.99.x.x addresses.
5. Check: `qm config <id> | grep -E 'net0|ipconfig0'` shows `bridge=vmbr1,firewall=1`
   and the fixed address, and from the host
   `qm guest exec <id> -- curl -sS -m 5 -o /dev/null -w '%{http_code}' http://10.99.0.2:3839/boxes/bridge`
   answers 200.

`scripts/pve/switch-box-network.sh` runs steps 1 to 4 in one pass. It needs
`OWNER` (the user that runs the server in the container) and sits next to
`box-network.sh` and `box-template.sh`. It restarts the server, and starts it
again if it stops partway.

### Roll back

The template works on `vmbr0` with DHCP, so it stays.

1. Stop the server and set `ERRATA_BOX_NET=dhcp` in `.env`.
2. While no gate run is running, destroy the boxes on `vmbr1`, since their
   firewall names 10.99.0.2:
   `for id in $(qm list | awk '/errata-(box|gate)-/ {print $1}'); do qm stop "$id"; qm destroy "$id" --purge; done`
3. Start the server. The janitor mints on `vmbr0` with DHCP.

To remove the host network too:

1. `pct set <ctid> -delete net1`.
2. Copy the newest `/etc/network/interfaces.errata-*` back to
   `/etc/network/interfaces` and run `ifreload -a`.
3. `ip link delete vmbr1` if it is still there, and
   `nft delete table ip errata_box_nat`.
4. `rm /etc/network/errata-box-nat.nft /etc/sysctl.d/99-errata-box-network.conf`.
   Forwarding stays on until the host reboots.

## Box volumes left behind

A failed `qm destroy` can leave a box's disk or cloud-init volume on ZFS, and
a later clone into that VM id fails on it. `sh box-volumes.sh` lists the
volumes of VM ids 9299-9449 that no guest config names, and destroys them only
after you type yes.
