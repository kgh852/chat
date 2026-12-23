# Design

Status: **draft, waiting for approval** (2026-12-24). Lines marked *proposal* are choices
made while writing this, not requests from the owner.

## Intent

A chat anyone can enter by typing one `ssh` command, with a full-screen terminal UI like
`ssh terminal.shop`. Nothing to install and no password.

Given by the owner:

- SSH as the only way in, terminal.shop-like experience.
- The port is set through an env variable.
- Runs as a Deployment on the existing k3s cluster.
- Project structure and workflow like [link](https://github.com/kgh852/link). Language is free.

### Goals

- From `ssh` to reading the room in one step; to the first message in two (pick a nickname).
- Everyone sees a message at once, whichever pod they are connected to.
- History survives restarts. A returning key gets the same nickname back.
- Korean input and wide characters line up correctly.

### Non-goals for the first version

Web client, direct messages, file transfer, threads, reactions, push notifications,
end-to-end encryption. SSH encrypts the connection; the server can read messages.

### What would make it a failure

- One user can break another user's terminal or hide who wrote a message.
- A deploy changes the host key, so users see `REMOTE HOST IDENTIFICATION HAS CHANGED`.
- Two people in the same room during a rollout cannot see each other.

## What a user sees

*Proposal.* First visit with an SSH key:

```
  chat.rlarngus.club

  Pick a nickname:  guhyun_
  Your SSH key is your account. No password.

  enter  continue      ctrl+c  quit
```

The room:

```
 chat                                                       # lobby
────────────────────────────────────────────────────────────────────
 rooms          │ 14:02  mina    안녕하세요            │ online 3
 > lobby        │ 14:02  guhyun  hello                 │ guhyun
   dev       2  │ 14:03  * jun joined                  │ jun
                │                                      │ mina
                │                                      │
────────────────────────────────────────────────────────────────────
 > type a message_
 enter send   tab rooms   pgup history   ? help   ctrl+c quit
```

Side columns collapse on narrow terminals: online list first, then rooms.

| Topic | *Proposal* |
|---|---|
| Account | SHA-256 fingerprint of the public key. Another key is another account. |
| Nickname | Unique ignoring case, 2 to 16 letters, digits, `-` or `_`, Hangul allowed. The SSH user name is only a prefilled suggestion. |
| No SSH key | Enters as a read-only guest and sees how to create a key with `ssh-keygen`. |
| Rooms | Public. `lobby` exists from the start; only an admin creates more. |
| History | Last 100 messages on entry, older on scroll. Deleted after 30 days. |
| Admin | Fingerprints listed in env. Can delete a message, ban a key, create a room. |

Moderation is in the first version because a public chat without it cannot be cleaned up
except by editing the database.

## Approaches

### Language and libraries

| Option | For | Against |
|---|---|---|
| **Go, Wish + Bubble Tea** (*recommended*) | SSH server and terminal UI made to work together; one static binary; link's Dockerfile, CI and config pattern carry over | UI state in Elm style takes some learning |
| Rust, russh + ratatui | Lower memory per session | Joining SSH channels to the UI is our own code; none of link's build is reusable |
| OpenSSH with a forced command | sshd handles the protocol | One process per user, sshd and accounts in the container, needs separate IPC between users |

Versions checked 2026-12-24: `charm.land/wish/v2` v2.0.6, `charm.land/bubbletea/v2`
v2.4.1, `charm.land/lipgloss/v2` v2.1.1.

### Delivering messages

A single replica does not make an in-process channel enough: during a rolling update the old
and new pod both hold users, and those two groups could not see each other.

| Option | For | Against |
|---|---|---|
| In-process channel, `Recreate` strategy | Least code | Chat is down during every deploy; never more than one pod |
| **Postgres `LISTEN/NOTIFY`** (*recommended*) | Works across pods; insert and notify commit together; no dependency beyond the database we already need | One dedicated connection per pod; does not work through a transaction-mode pooler |
| Redis pub/sub | Highest throughput | Second dependency whose outage stops delivery while history still works |

Chat traffic at this scale is far below where `NOTIFY` becomes the limit. Move to Redis if
measured commit latency on messages says otherwise.

## Architecture

```mermaid
flowchart LR
  user["ssh client"] --> lb["LoadBalancer Service"]
  lb --> a["chat pod"]
  lb --> b["chat pod (rollout or replica 2)"]
  a <--> pg[(Postgres)]
  b <--> pg
  prom["Prometheus"] --> a
```

| Package | Does |
|---|---|
| `config` | Reads and validates `CHAT_*`, prints every problem at once |
| `sshd` | Listener, host key, authentication, connection limits, shutdown |
| `ui` | Bubble Tea screens |
| `chat` | Rules: nicknames, rooms, sending, moderation, rate limits |
| `hub` | Listens to Postgres, fans out to the sessions on this pod |
| `store` | Queries and migrations |
| `ops` | `/healthz`, `/readyz`, `/metrics` |

### Sending a message

1. The UI passes the text to `chat`, which checks ban and rate limit and cleans the text.
2. One transaction inserts the row and sends `NOTIFY` with the message ID. The body is not in
   the payload, which Postgres caps at about 8000 bytes.
3. Every pod reads the row once and puts it in a bounded buffer for each session in the room.
4. A session whose buffer is full is marked behind and reloads from Postgres. A slow client
   never blocks the others.

After the listening connection drops, the hub reconnects and re-reads recent messages.
IDs are assigned before commit, so a lower ID can appear after a higher one: the re-read
overlaps by a time window and drops duplicates, instead of asking for `id > last_seen`.

### Data

```sql
users    (id, fingerprint UNIQUE, nickname, role, banned_at, created_at, last_seen_at)
rooms    (id, name UNIQUE, created_by, created_at)
messages (id, room_id, user_id, body, created_at, deleted_at)
presence (session_id, user_id, room_id, pod, heartbeat_at)
```

- Unique index on `lower(nickname)`; index `messages (room_id, id)`.
- `presence` gives one online list across pods. Rows with an old heartbeat are ignored and
  removed, so a crashed pod does not leave ghosts.

## SSH details that decide correctness

- **Authentication**: accept any public key, and offer keyboard-interactive with no prompts
  for guests. Do not accept `none`: OpenSSH tries it first and would never offer its key.
- **Identity**: a client can offer several keys and prove only one. Use the key bound to the
  completed authentication (the mistake behind CVE-2024-45337). Covered by a test that offers
  key A and signs with key B.
- **Host key**: one Ed25519 key, from env, required. Startup fails without it rather than
  generating one. Its fingerprint is published in the README.
- **Escape sequences**: control characters are stripped from all user text, including bidi
  overrides and OSC sequences, which could move the cursor or write to a clipboard.
- **Session type**: requires a PTY. Exec, SFTP and forwarding requests are refused.
- **Dead connections**: SSH keepalives close sessions whose network disappeared.

## Abuse limits

*Proposal.* Counted in memory per pod, so N pods allow up to N times the limit.

| Limit | Default |
|---|---|
| Sessions per IP | 5 |
| New connections per IP | 20 per minute |
| Sessions per pod | 200 |
| Time to finish the handshake | 10 s |
| Messages per user | 5 per 5 s |
| Message length | 500 characters |

IPs exist only in memory for these counters. They are neither stored nor logged.

## Config

| Variable | Required | Default | Notes |
|---|---|---|---|
| `CHAT_SSH_PORT` | | `2222` | Port the app listens on |
| `CHAT_SSH_HOST_KEY` | yes, secret | | Ed25519 private key, OpenSSH format, base64 |
| `CHAT_DATABASE_URL` | yes, secret | | Direct Postgres address, not a transaction-mode pooler |
| `CHAT_OPS_PORT` | | `9090` | Probes and metrics, never exposed publicly |
| `CHAT_ADMIN_FINGERPRINTS` | | empty | Comma-separated `SHA256:...` |
| `CHAT_MESSAGE_RETENTION` | | `720h` | |
| `CHAT_SHUTDOWN_DRAIN_DELAY` | | `5s` | |
| `CHAT_LOG_LEVEL`, `CHAT_LOG_FORMAT` | | `info`, `json` | |

The port users type is the Service port in lab. It can change, even to 22, without touching
`CHAT_SSH_PORT`. Keep the container port at 1024 or above so the pod runs as non-root
without extra capabilities.

## Running on k3s

What the app provides:

- Image `ghcr.io/kgh852/chat`, amd64 and arm64, distroless, non-root, read-only root filesystem.
- Liveness `/healthz` and readiness `/readyz` on the ops port. Probing the SSH port would log a
  failed handshake every few seconds. Readiness includes Postgres; liveness does not.
- On `SIGTERM`: fail readiness, keep accepting for the drain delay, tell connected users the
  server is restarting, close sessions, exit 0.

SSH cannot move a live session to another pod, so **every deploy disconnects users**. They
run the command again and find their history. A second replica does not avoid this; it only
means one pod's failure drops part of the users.

What lab must provide:

| Piece | What to set |
|---|---|
| Deployment | 1 replica, rolling update with `maxUnavailable: 0`. Memory limit after measuring sessions. |
| Service | `LoadBalancer`, port 2222 to the container port. ServiceLB is enough; no `TCPRoute`. |
| Client IP | `externalTrafficPolicy: Local`. Otherwise all users share one address and the per-IP limits block everyone together. Verify after deploying. |
| DNS | A DNS-only `chat` record. Proxied names do not carry SSH. This exposes the server IP. |
| Firewall | OCI ingress for the public port |
| Secrets | Host key and database URL from Vault. Losing the host key means a warning for every user, so back it up. |
| Database | CNPG role and database `chat` |
| NetworkPolicy | In: SSH from anywhere, ops port from Prometheus. Out: Postgres and DNS only. |

## Metrics

| Name | Type | Labels |
|---|---|---|
| `chat_sessions` | gauge | `kind` (`user`, `guest`) |
| `chat_connections_total` | counter | `result` (`accepted`, `limited`, `failed`) |
| `chat_session_duration_seconds` | histogram | |
| `chat_messages_total` | counter | `result` (`sent`, `limited`, `rejected`) |
| `chat_delivery_seconds` | histogram | From send to the receiving pod's hub |
| `chat_sessions_behind_total` | counter | |
| `chat_dependency_errors_total` | counter | `dependency` |
| `chat_build_info` | gauge | `version` |

## Build order

One PR each, every step runnable:

1. Config, ops endpoints, Dockerfile, compose, CI.
2. SSH server with host key, authentication and limits, showing a static screen.
3. Postgres, accounts, nickname screen.
4. One room: send, deliver across pods, history.
5. Rooms, online list, moderation.
6. Load measurement, resource limits, docs, `v0.1.0`.

## Open questions

1. Who is it for: visitors arriving from the portfolio, or a group who know each other? This
   decides whether open entry is right or an invite is needed.
2. Should people without an SSH key be able to write, or only read as proposed?
