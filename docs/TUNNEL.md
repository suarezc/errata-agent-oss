# A public address for the server

WhatsApp, iMessage, the Google sign-in and the links the agent sends the
owner need the server to be reachable at a public https address. The HTTP
quickstart does not.

The server reads the address from `ERRATA_AGENT_PUBLIC_URL`. Twilio signs
each WhatsApp webhook against that address, so the server refuses every
message when the value is wrong.

## No domain: a quick tunnel

This is the default. It needs `cloudflared` on the PATH and no account.

```sh
make serve      # in one terminal
make tunnel     # in another; prints https://<random>.trycloudflare.com
```

Put the printed address in `.env` as `ERRATA_AGENT_PUBLIC_URL` and restart
the server. Give Twilio `<address>/channels/twilio/whatsapp` as the sandbox
webhook, or give Linq `<address>/channels/linq/imessage`.

The address changes every time the tunnel restarts. After a restart, update
`.env` and the webhook again. A quick tunnel is for trying a channel, not for
keeping one running.

## No domain, same address every time

Tailscale Funnel and ngrok each give a free account one hostname that stays
the same. Point either at the server's port, 3839, and use its address as
`ERRATA_AGENT_PUBLIC_URL`. Their own documentation has the commands.

## Your own domain: a named Cloudflare tunnel

With a domain on Cloudflare DNS:

```sh
cloudflared tunnel login
cloudflared tunnel create errata-agent
cloudflared tunnel route dns errata-agent agent.example.com
```

Write `~/.cloudflared/config.yml` with an ingress rule from
`agent.example.com` to `http://127.0.0.1:3839`. Set
`ERRATA_TUNNEL_NAME=errata-agent` and
`ERRATA_AGENT_PUBLIC_URL=https://agent.example.com` in `.env`. `make tunnel`
then runs the named tunnel. The tunnel's credentials file under
`~/.cloudflared` is a secret; keep it out of the tree.

## What is reachable without the token

Every API route needs `Authorization: Bearer <ERRATA_AGENT_TOKEN>`. A tunnel
also exposes the routes that do not: the Twilio and Linq webhooks, which
check the sender's signature; the page at `/`; the Google and remote-server
sign-in callbacks; and the links the agent mints for the owner, which carry
a random key. `isPublic` in `internal/server/server.go` is the list.

The server has no default token. With `ERRATA_AGENT_TOKEN` unset it makes a
random one and keeps it in `data/token`.
