# Companion protocol (version 1)

How the Tinier Todo iPhone and iPad app talks to the desktop app. There is no account and no server
in between: the phone connects straight to your computer.

## Overview

```
  iPhone / iPad                                    Computer
  ┌──────────────────────┐                         ┌──────────────────────────────┐
  │ UI                   │                         │ Tinier Todo (Wails)          │
  │ local copy + queue   │── HTTPS (TLS 1.3) ────▶ │ companion listener :3536     │
  │ device token         │   same Wi-Fi, or        │   └─ Store (one locked       │
  │ (Keychain)           │   the user's VPN        │      writer) ─▶ JSON files   │
  └──────────────────────┘                         └──────────────────────────────┘
```

- The **desktop is the source of truth**. The phone keeps a full copy, so it works offline.
- The phone **queues changes** and replays them when it can reach the computer.
- The companion listener is separate from the MCP server, and **off until you turn it on**.

## Reachability

The QR code lists every address worth trying: private IPv4 addresses, a Tailscale address
(`100.64.0.0/10`) if there is one, and `<hostname>.local`. The phone tries the one that last worked
first. Each snapshot repeats the computer's current addresses (`hosts`), so a VPN set up after pairing
is picked up the next time they connect. Access away from home is through a VPN you run yourself, such
as Tailscale. Both apps report it as working only once a device has actually connected through the
VPN address.

## Security

| Concern | Measure |
|---|---|
| Eavesdropping, tampering | TLS 1.3 |
| Impersonating the computer | A self-signed certificate made on first use; the phone accepts only the one whose SHA-256 is in the QR code |
| Unknown devices | A random 256-bit token per device, issued at pairing. The computer stores only its hash |
| Forgotten devices | A token lapses after 30 days unused, and after 180 days in any case. Pair again to renew; unsent changes are kept |
| Large requests | 4 KB before pairing, 8 MB after |
| Someone else seeing the QR code | The pairing secret works once, expires after 2 minutes, and you must still click **Allow** |
| Exposure to the internet | Only connections from private, link-local, loopback and VPN (`100.64.0.0/10`) addresses are served |
| Web pages | Requests with an `Origin` header are refused |
| Lost phone | Remove it under *Tools → iPhone & iPad*; its token stops working at once |

Security does not depend on the app's code being secret.

Not covered: malware running as you on the computer, which can read your boards anyway, and an
unlocked phone in someone else's hands.

## Pairing

The QR code holds a link: `tinytodo://pair?d=<base64url JSON>`

```json
{ "v": 1, "name": "Study Mac", "fp": "<sha256 of certificate, hex>",
  "secret": "<one-time>", "port": 3536, "hosts": ["192.168.1.20", "study-mac.local"] }
```

`POST /v1/pair` with `{"secret": "…", "deviceName": "…"}` waits (up to 60 s) for **Allow** on the
computer and answers `{"deviceId": "…", "token": "…"}`. Every other request sends
`Authorization: Bearer <token>`.

## Versions

Requests carry `X-Tinier-Protocol: 1`. A different version, or a change type the computer doesn't
know, is answered `426` and nothing is applied; the phone keeps its queue and asks for an update.

## Reading

`GET /v1/snapshot` returns everything: boards, their columns, tickets, deleted tickets, the open
board and a `revision` (also the `ETag`). With `If-None-Match` it answers `304` when nothing
changed. Boards are small, so a full snapshot is simpler and safer than sending differences. The
app asks every few seconds while it is open.

## Writing

`POST /v1/ops` with `{"ops": [ … ]}`, applied in order. Each answer is `applied`, `conflict` or
`rejected` (invalid, for example an empty name).

| Type | Fields |
|---|---|
| `createTicket` | `boardId`, `fields` |
| `updateTicket` | `boardId`, ticket, `fields` (new values), `base` (values the phone saw) |
| `moveTicket` | `boardId`, ticket, `status`, `beforeId` |
| `moveToBoard` | `boardId`, ticket, `toBoardId` |
| `deleteTicket`, `restoreTicket` | `boardId`, ticket |
| `addComment` | `boardId`, ticket, `text`, `createdAt` |
| `editComment`, `deleteComment` | `boardId`, ticket, `commentId`, `baseText`, `text` |
| `createBoard`, `renameBoard`, `deleteBoard`, `setColumns` | `boardId`, `name`, `columns` |
| `importBoard` | `board` (a whole board made on the phone before it was connected) |

`importBoard` keeps the phone's ticket ids, so changes still queued for them apply. A new or
edited ticket whose column has been removed on the computer is still saved: a new one goes to the
first column, and an edit reports `status` as a conflict while applying the other fields. Values are
compared with `base` as they'd be stored (trimmed, links completed).

A ticket is named by `ticketId`, or by `createdBy` (the id of the `createTicket` op) when the phone
made it and doesn't know its real id yet.

**Retries are safe.** Every op has a unique `id`; the computer remembers each device's recent
answers and returns the same one instead of applying an op twice. Tickets, comments and boards made
by a phone also record the op's id (`origin`), which covers the computer stopping between saving a
change and recording it.

**Conflicts are per field.** A field is changed only if the computer's value still equals `base`.
Otherwise the computer's value stays, the other fields still apply, and the answer lists both values
so the phone can ask which to keep. Comments work the same way with `baseText`. Moving a ticket is
last-writer-wins. Deleting is a soft delete, so it can always be undone.
