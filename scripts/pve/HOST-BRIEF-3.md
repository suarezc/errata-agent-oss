# What the box template must contain

A box is a clone of one Proxmox template (VM 9200 by default).
`scripts/pve/box-template.sh` builds it. This file lists what the finished
template holds, for anyone who builds it by hand.

## Files

`/usr/local/sbin/errata-box-ready` (root, mode 0755) is the boot script. Its
source is `internal/boxes/ready.sh`, with the server's address filled in. At
boot it:

1. reads its hostname, `errata-box-<vmid>-<nonce>`, which is the box's only
   credential;
2. posts the hostname and its address to `<server>/boxes/ready`, and retries for
   about a minute;
3. saves the `exec_token` in the answer to `/run/errata-box.token` (tmpfs, mode
   0600);
4. downloads the `errata` binary from `<server>/boxes/bridge` to
   `/usr/local/bin/errata` when it is not there;
5. runs `errata exec-server --port 8080 --token-file /run/errata-box.token`.

`/etc/systemd/system/errata-box-ready.service` (root, mode 0644) must be
enabled. The script ends by becoming the exec server, so the unit is the
daemon and lives as long as the box:

```ini
[Unit]
Description=Announce this box to its server and serve its shell
After=cloud-init.service network-online.target
Wants=network-online.target

[Service]
Type=exec
ExecStart=/usr/local/sbin/errata-box-ready
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

## Packages

`curl`, `sed`, `awk`, `printf` and `bash` (the exec server runs every command
as `bash -c`). Debian genericcloud has them. Do not install the `errata`
binary in the image: the box downloads the build its server runs.

## State the image must not hold

- No SSH keys and no secrets.
- An empty machine-id (`cloud-init clean --machine-id`), so that clones do not
  share one DHCP lease.
- No `/run/errata-box.token`.

## Checking a template

Linked-clone a throwaway VM into the `errata-boxes` pool, name it
`errata-box-test-abc123`, and start it.

1. Within about 30 seconds the box posts to `<server>/boxes/ready`. The server
   refuses it with a 4xx, because the name is not in its ledger. The refusal
   shows that the script ran.
2. The unit exits 1 and systemd restarts it every 5 seconds. That is correct
   for a box the server does not know.
3. On the box, `/usr/local/sbin/errata-box-ready` has mode 0755, `bash
   --version` answers, and `/run/errata-box.token` does not exist.

Destroy the test VM with `qm destroy <id> --purge`.
