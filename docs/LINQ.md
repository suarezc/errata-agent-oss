# iMessage over Linq

The agent texts the owner on iMessage through Linq's Partner API v3
(`https://api.linqapp.com/api/partner/v3`). It is a second channel beside
Twilio WhatsApp, the same shape: a signed webhook in, HTTP sends out, an event
on the record for everything either side does.

Vendor documentation: <https://docs.linqapp.com/channel/imessage/>. The whole
corpus is at `https://docs.linqapp.com/channel/imessage/llms-full.txt`.

## What the channel needs

| name | required | what it is |
| --- | --- | --- |
| `LINQ_API_KEY` | yes | Bearer token. Dashboard → API → Overview → Generate new token (<https://dashboard.linqapp.com/api-tooling>). |
| `LINQ_WEBHOOK_SECRET` | yes | The `signing_secret` the webhook subscription answers with, `whsec_` + base64. |
| `LINQ_SERVICE` | no | `iMessage`, `RCS` or `SMS`, sent as `preferred_service`. Unset lets Linq pick the richest protocol the recipient supports. |
| `LINQ_API_URL` | no | Test seam. The suite points it at a stub. Never set it in production. |

The channel is off unless the key and the secret are both set. An off channel
sends nothing, records nothing, and answers its webhook `404`.

`GET /status` says whether it is on:

```
curl -s localhost:3839/status | jq .imessage
{ "on": true, "webhook": "/channels/linq/imessage", "service": "" }
```

## The webhook

The server answers `POST /channels/linq/imessage`. It is a public route: Linq
carries no bearer token, the signature is the authentication.

Create the subscription with the version pinned on the target URL. The
response carries the signing secret **once** — it cannot be read back later,
and rotating it means deleting the subscription and creating another.

```
curl -X POST https://api.linqapp.com/api/partner/v3/webhook-subscriptions \
  -H "Authorization: Bearer $LINQ_API_KEY" -H "Content-Type: application/json" \
  -d '{"target_url":"https://agent.example.com/channels/linq/imessage?version=2026-02-03",
       "subscribed_events":["message.received","message.edited","message.delivered",
                            "message.read","message.failed",
                            "reaction.added","reaction.removed"]}'
```

`message.edited` is delivered only to `2026-02-03` subscriptions, which is why
the version is pinned rather than left to default.

Each `target_url` may be used **once per account**. To point several lines at
several places, give each subscription its own URL — a query parameter is
enough (`?line=support`).

If the server is behind a tunnel or reverse proxy, route
`/channels/linq/imessage` on that hostname to the server, the same as any other
path.

### Signatures

Standard Webhooks. The signed content is `{webhook-id}.{webhook-timestamp}.{body}`
over the raw body, HMAC-SHA256 with the base64-decoded secret, compared in
constant time against the value after `v1,` in `webhook-signature`. A stamp
more than five minutes from now is refused. The deprecated `X-Webhook-*`
headers are ignored: the vendor does not document what their signature covers.

A bad signature answers `403` and is permanent — Linq does not retry `4xx`. A
body this build cannot read answers `400`, also permanent. A body that cannot
be **read off the wire** answers `500`, because Linq retries `5xx` and `429`
for about 25 minutes and the event would otherwise be lost. A body longer than
the server's 8MB limit is truncated, fails the signature check and is refused
as permanent; no legitimate webhook is that large.

Delivery is at-least-once. Duplicates are caught three ways: the event id in
memory (two generations of 200, so a full window is never forgotten at once),
the message id against `channel.inbound` for arriving messages, and the event
id against the receipt events. Both durable checks look back 200 rows of the
event type, which is a backstop and not a guarantee.

## What reaches the model

Everything the owner does arrives as owner speech. The harness names the act
and never interprets it.

| what the owner does | what the loop is told |
| --- | --- |
| sends a message | the text, with any pictures alongside |
| sends a picture with no words | the picture, and the caption if there is one |
| sends an app card or a part kind this build does not read | one line naming the kind, the app and any caption it carries |
| taps back on one of our messages | `Tapback: love — on "The 9:40 to Boston is booked."` |
| takes a tapback off | the same line with `— taken off` |
| edits a text they already sent | `Edited message: "…" — it replaces "…"` |

Receipts are not told to anyone. They are on the record and the model reads
them with `sql` when it wants them.

## What the agent does back

- `tell` sends messages. Long messages go as several parts; a picture rides on
  the first.
- `react` puts a tapback on the owner's last message, or takes one off.
- The owner's chat is marked read the moment the webhook is accepted, before
  the model runs.
- The typing indicator means a message to the owner is being written. It starts when the model's stream names a `tell` call,
  or when a `tell` call arrives from a model that does not stream calls, or
  when `errata files send` runs. The delivered message clears it. A stop is
  sent when the message is refused or fails, or when the call ends without a
  `tell`. Each start and stop is written as `channel.typing_started` or
  `channel.typing_stopped` with the chat and the reason.
- Every send carries an `idempotency_key` inside the message body, recorded on
  the outbound event as `idempotencyKey`. Nothing retries today; error `4006`
  is documented as retry-with-key, and the key is already there for it.

## Events on the record

Append-only, every one of them, in the `events` table:

| event | when |
| --- | --- |
| `channel.inbound` | a message, a tapback or an edit from the owner reached the loop |
| `channel.outbound` | we sent a message part |
| `channel.read` | we marked the owner's chat read (`by: agent`), or they read ours (`by: owner`) |
| `channel.delivered` | one of our messages reached their device |
| `channel.failed` | a send was refused, or Linq reported a failure |
| `channel.reaction` | a tapback either way |
| `channel.edited` | the owner edited a message |
| `channel.skipped` | an event this build does not act on, our own echo, a group chat that is not marked read |
| `channel.refused` | a webhook that did not verify, or a handle that is not the owner's |

## What each protocol carries

| | iMessage | RCS | SMS |
| --- | --- | --- | --- |
| Read receipts | yes | yes | no |
| Delivery receipts | yes | yes | no |
| Typing indicators | yes | no | no |
| Tapbacks | yes | yes | no |
| Group chats | yes | yes | MMS |

The channel follows that matrix rather than finding out by failing:

- A **group chat** is never marked read (the vendor says the call has no
  effect there) and never tapbacked (`409`, error `2016`). The skip is on the
  record as `channel.skipped` with `group: true` rather than as a read that did
  not happen.
- An **SMS** chat is not marked read and takes no tapback (`409`, error
  `2017`). A tapback the chat cannot take comes back to the model as
  `refused` / `no_tapbacks` with the reason, not as a send that failed.
- Typing is started only on iMessage, and only in the chat the last message
  went through. A group chat is never typed in.
- A message the owner sends **from a group** still reaches the loop; only the
  read receipt, typing and tapbacks are held back.

Stickers arrive and are recorded; the agent cannot send one. iMessage has no
unpeel, so a sticker could not be taken off again.

## Two channels, two texts

`notify.Fan` sends each message on one channel: the one the owner last wrote
on. Before the owner has written on any, it uses the first channel that is
ready, and iMessage is registered first. With `TWILIO_*` and `LINQ_*` both
set, both channels receive, and the reply goes to whichever the owner used
last.


## Rate limits

30 messages per 60 seconds for each sender–recipient pair: `429`, error `1007`,
with `Retry-After` and `retry_after`. About 7,000 messages a day per line is
the recommended ceiling. Sandbox accounts are capped at 100 a day. A refusal
is recorded and the send fails loudly; `retry_after` is on the record and
nothing acts on it, because nothing retries.

## Testing

No test touches the live API. `make test` unsets `LINQ_API_KEY`,
`LINQ_WEBHOOK_SECRET`, `LINQ_API_URL` and `LINQ_SERVICE` so a filled `.env`
cannot build a live channel inside `go test`.

- `internal/linqstub` is the far end in-process: both send endpoints,
  mark-as-read, typing, reactions, media, the bearer check, scripted failures,
  webhook body builders for both payload versions, and the Standard Webhooks
  signer.
- `scripts/linq-stub.py` is the same far end out of process, for gate lanes.
  It logs one JSON line per call.
