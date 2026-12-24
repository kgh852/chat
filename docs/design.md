# Design

Status: planning (2026-12-24). The owner chose Go with Wish and Bubble Tea and asked for the
smallest possible pod permissions. Since v0.1.3 rooms are private and entered with a code, also
the owner's choice. Lines marked *proposal* are choices made while writing
this; they stand until the owner changes them.

## Intent

A chat anyone can enter by typing one `ssh` command, with a full-screen terminal UI like
`ssh terminal.shop`. Nothing to install and no password.

Given by the owner:

- SSH as the only way in, terminal.shop-like experience.
- The port is set through an env variable.
- Runs as a Deployment on the existing k3s cluster.
- [link](https://github.com/kgh852/link) is a reference for how to work, not something to copy.
  CI and the image are designed for this app.
- Strangers connect directly to the pod, so it runs with the least permission possible.

### Goals

- From `ssh` to the own rooms in one step; a first visitor only picks a nickname.
- A room and its name are invisible to everyone outside it.
- Everyone sees a message at once, whichever pod they are connected to.
- History survives restarts. A returning key gets the same nickname back.
- Korean input and wide characters line up correctly.

### Non-goals for the first version

Web client, public rooms, file transfer, threads, reactions, push notifications,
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
   dev       2  │                                      │ jun
 direct         │                                      │ mina
   jun       1  │                                      │
────────────────────────────────────────────────────────────────────
 > type a message_
 enter send   tab next room   esc list   pgup history   /help   ctrl+c quit
```

The first screen after login is the list of own rooms and direct chats with their unread counts.
`n` makes a room, `j` enters one with a code, `d` starts a direct chat. The keys also work while a
Korean keyboard layout is active.

Side columns collapse on narrow terminals: online list first, then rooms.

| Topic | *Proposal* |
|---|---|
| Account | SHA-256 fingerprint of the public key. Another key is another account. |
| Nickname | Unique ignoring case, 2 to 16 characters from `a-z A-Z 0-9 _ -` and Hangul syllables. The SSH user name is only a prefilled suggestion. Can change once an hour. A name once used stays with its owner, so nobody else can take it and moderation by an old name still reaches the right person. |
| No SSH key | Sees only how to create a key with `ssh-keygen`. |
| Rooms | Anyone makes one. Entered only with its invite code. Names need not be unique. |
| Room owner | Whoever made the room. Shows or changes the code, removes people (which changes the code), deletes messages, deletes the room. When the owner leaves, the longest member takes over. |
| Direct chat | Two people. Can be started only with someone who shares a room. After one leaves, the other cannot write until the chat is opened again. |
| Unread | Kept per member in the database, so it survives a disconnect. A message counts as read when it is on the last screen of an open room. |
| History | Last 100 messages on entry, up to 500 on scroll, including those from before joining. Deleted after 30 days, or within an hour when the room is deleted. |
| Admin | Fingerprints listed in env. `/ban nick`, `/unban nick`, and `/delete nick [n]` in rooms they are in. Cannot see other rooms. |

`/help` lists the commands. Why rooms are private: [ADR 0004](adr/0004-private-rooms.md).

## Approaches

### Language and libraries

| Option | For | Against |
|---|---|---|
| **Go, Wish + Bubble Tea** (*chosen*) | SSH server and terminal UI made to work together; one static binary, so the image needs no shell or libraries | UI state in Elm style takes some learning |
| Rust, russh + ratatui | Lower memory per session | Joining SSH channels to the UI is our own code |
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
3. Every pod reads the member list and the row once, and puts the message in a bounded buffer for
   each member who has the room open. Members elsewhere only learn that something was said, and
   sessions of anyone else learn nothing.
4. A session whose buffer is full is marked behind and reloads from Postgres. A slow client
   never blocks the others.

After the listening connection drops, the hub reconnects, issues `LISTEN`, and then tells every
session to reload from Postgres. Listening before reloading leaves no gap: a message is either
already in the reload or still to be announced. The UI sorts and de-duplicates by ID, because a
lower ID can be committed after a higher one.

### Data

```sql
users    (id, fingerprint UNIQUE, nickname, banned_at, created_at)
rooms    (id, name, created_by, invite_code UNIQUE, direct_a, direct_b, created_at, deleted_at)
members  (room_id, user_id, joined_at, last_read_id)
messages (id, room_id, user_id, body, send_key, created_at, deleted_at)
presence (session_id, user_id, room_id, heartbeat_at)   -- room_id is unused since v0.1.3
```

- Unique index on `messages (user_id, send_key)`: resending after an error stores the message once.
- `nicknames (nickname PRIMARY KEY, user_id)`: every name ever used, lower case, and its owner.
- Unique index on `lower(nickname)`; index `messages (room_id, id)`.
- Every query that reads or writes messages checks `members` itself. The UI is not the guard.
- Limits on rooms and members are checked while the user and the room row are locked.
- A direct chat is a room with `direct_a < direct_b`, unique per pair.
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
- **Dead connections**: a keepalive every 30 s must be answered within 15 s, or the connection
  is closed.
- **Terminal size**: comes from the client and can be any 32-bit number. Clamped to 200x60 so
  one client cannot make the pod allocate gigabytes.
- **PTY**: emulated by the library. No real `/dev/pts` device is opened.

## Abuse limits

*Proposal.* Counted in memory per pod, so N pods allow up to N times the limit.

| Limit | Default |
|---|---|
| Sessions per IP | 5 |
| New connections per IP | 20 per minute |
| New sessions per IP | 20 per minute, also on one shared connection |
| Refused sessions per connection | 20, then the connection is closed |
| Connection without a session, or session without a shell | 15 s |
| Input that never completes a key or a paste | 128 KiB, then the session ends |
| Input waiting for the screen | 256 KiB, then the connection is closed |
| Requests on a session | 1 KiB each, 8 color variables, anything unknown refused |
| New accounts per IP | 3 per hour |
| Sessions per pod | 70, set by [measured memory](run.md#load) |
| Time to finish the handshake | 60 s, so a first visitor can answer the host key question |
| Messages per user | 5 per 5 s |
| Wrong invite codes per user | 10 per 10 minutes. A code has 32^10 possibilities. |
| New rooms and direct chats per user | 20 per hour |
| Rooms per user | 5 owned, 20 joined |
| Direct chats a user can open | 50 |
| Members per room | 50 |
| Message length | 500 characters, at least one of them visible |
| Log lines with the same message | 5 per 10 s, then only a count |

Anyone can make another key, so a ban stops a person only until they do. The new-account limit
slows that down, and a new key starts without any room.

IPs exist only in memory for these counters. They are neither stored nor logged; the logger also
removes addresses from error texts.

Each session runs one read query at a time. Switching rooms shows the room at once and loads it
after 150 ms, so holding Tab does not reach Postgres.

## Config

| Variable | Required | Default | Notes |
|---|---|---|---|
| `CHAT_SSH_PORT` | | `2222` | Port the app listens on |
| `CHAT_SSH_HOST_KEY` | yes, secret | | Ed25519 private key, OpenSSH format, base64 |
| `CHAT_DATABASE_URL` | yes, secret | | Uses 6 connections per pod. Direct Postgres address, not a transaction-mode pooler |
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

### Pod permissions

The app must work with all of this in place, and CI runs the image under the same limits so a
change that needs more fails there first.

| Limit | Setting | Stops |
|---|---|---|
| Kubernetes API | `automountServiceAccountToken: false`, own ServiceAccount, no Role | Using the pod to control the cluster |
| User | `runAsNonRoot`, UID 65532 | Root in the container |
| Privileges | `allowPrivilegeEscalation: false`, `capabilities.drop: [ALL]`, `seccompProfile: RuntimeDefault` | Gaining rights or using rare system calls |
| Disk | `readOnlyRootFilesystem: true`, no volumes | Leaving tools behind |
| Image | distroless static: no shell, no package manager | Running anything but the app |
| Network out | Postgres and cluster DNS only | Reaching other pods, the node, cloud metadata or the internet |
| Network in | SSH port from anywhere, ops port from Prometheus only | Reading metrics from outside |
| Database | Role that owns only the `chat` database; no superuser, `CREATEDB` or `CREATEROLE` | Reading other apps' data |
| Resources | Memory, CPU and ephemeral storage limits | Starving the node |
| Namespace | Own namespace with Pod Security `restricted` enforced | A later manifest quietly loosening the above |

The app applies its own migrations, so its role can change its own tables. A separate migration
role was left out: a stolen data-only role could still delete every row, so it would add a
second secret for little protection.

The host key and database password are in the process environment. Someone who takes over the
process can read both; the network rule keeps the database reachable only from inside.

### CI

| Step | When | Why here |
|---|---|---|
| Lint, `govulncheck`, `go test -race` with Postgres | PR and `main` | The SSH and crypto libraries face the internet, so known vulnerabilities block a merge |
| Build the image, run it with the pod limits, connect with real OpenSSH | PR and `main` | Go's SSH client behaves differently from the one users have |
| Push the image | `v*` tag only | Nothing deploys untagged images |

Only the push job gets `packages: write`. No job can write to the repository.

### What lab must provide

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

See the [plan](superpowers/plans/2026-12-24-chat-v1.md). One PR per task, every step runnable.

Private rooms: [plan](superpowers/plans/2026-12-24-private-rooms.md).
