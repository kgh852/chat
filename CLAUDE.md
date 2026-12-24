# chat

Public terminal chat reached with plain `ssh`, in the style of `ssh terminal.shop`.
Single Go binary that is itself the SSH server; Postgres holds all state.
Runs as a Deployment on k3s. Kubernetes manifests, Vault, DNS and firewall rules live in
the lab repo, not here.

This file is the only project instruction. Ignore `../CLAUDE.md`; it belongs to other projects.
github.com/kgh852/link is a reference, not a template. Take an idea from it only when this
app needs it, and never copy its CI, Dockerfile or packages over as they are.

Status: built, not deployed. Design: [docs/design.md](docs/design.md). Decisions: docs/adr/.

This will face the public internet. Defaults are production values; anything relaxed for
local use must be opt-in and impossible to enable by accident.

## Talking to the owner

- Answer in Korean (해요체). Conclusion first, then the reasons.
- Files in this repo, commits and PRs are in English.

## Commands

    cp .env.example .env && go run ./cmd/chat keygen >> .env
    docker compose up --build        # ssh -p 2222 localhost, ops on 127.0.0.1:19090
    go test ./...                    # needs CHAT_TEST_DATABASE_URL, skips without it

Compose Postgres for tests: `postgres://chat:chat@127.0.0.1:15432/chat?sslmode=disable`

## Layout

- cmd/chat: wiring only.
- internal/<pkg>: one concern per package. The UI calls the chat service, never the store.
- migrations/: goose SQL, embedded. Never edit an applied migration; add a new one.
  Old and new pods share the schema during a rollout: expand first, contract a release later.
- docs/: how it works and how to run it. docs/adr/ holds decisions.

## Rules

- Config is env only (CHAT_*). A new variable goes into internal/config, .env.example
  and docs/config.md in the same change; a test enforces it.
- The app knows nothing about its environment. Public port, host name and node are lab's.
- Strip control and escape characters from every user-supplied string (message, nickname,
  SSH user name, TERM) before it is stored, logged or drawn. A raw escape sequence runs in
  every reader's terminal.
- Identity is the public key that completed authentication, never one that was only offered.
- Never log message bodies, keys or client IPs. Never store raw client IPs.
- Assume the process can be taken over: strangers connect straight to this pod. It gets no
  Kubernetes token, no capabilities, no writable disk and no route except Postgres and DNS.
  A change that needs more than that needs an ADR.
- No shell, exec, SFTP or port forwarding. A session is the chat UI and nothing else.
- Metric labels never contain nicknames, room names or key fingerprints.
- Test first. Store tests hit real Postgres; SSH tests use a real SSH client connection.
- No comments in code, YAML or SQL. Names and small functions carry the meaning.
- Short functions, errors wrapped with context, no package-level mutable state,
  dependencies passed in through constructors.
- A behavior change updates its docs/ page in the same PR. A new choice gets an ADR.

## Git

- `feat|fix|chore: summary`, no scope, `!` for breaking.
- Author kgh852 <162582453+kgh852@users.noreply.github.com>. No Co-Authored-By trailers.
- Merge each PR as soon as its checks pass, before starting the next. Do not stack PRs:
  squash merging makes the next one conflict.
- One topic per PR. Body: Problem / Cause / Fix / Verification.
- Release: push tag vX.Y.Z on main. lab Image Updater follows the semver image tag.

## Notes

Non-obvious findings. Add one line when something surprises you; delete it when it stops being true.

- OpenSSH tries the `none` auth method first. If the server accepts it, the client never
  offers a key and everyone looks like a guest.
- charm.land/ssh logs the client address when it recovers a panic (`remote` attribute), so the
  default slog handler must drop that key.
- charm.land/ssh `IdleTimeout` is extended by our own writes. It never closes a dead client that
  we keep writing to; only a keepalive that waits for the reply does.
- One SSH connection can open many sessions. Limit sessions, not only connections.
- `*.rlarngus.club` names resolve to Cloudflare's proxy, which does not carry SSH.
  `chat` needs its own DNS-only record.
- Every Bubble Tea program installs its own SIGTERM handler. Without `WithoutSignalHandler` all
  sessions quit at once on a deploy, before the drain and without the notice.
- bubbles textinput binds ctrl+v to the clipboard of the machine it runs on, here the server.
- Bubble Tea keeps two screen buffers per session: about 1.3 MiB at 120x40, growing with the
  terminal. Terminal size and sessions per pod decide the memory limit.
- `-race` needs cgo. On Windows run it in a Linux container; CI always runs it.
- The sweep runs at startup and deletes closed rooms, also the empty lobby the migrations make.
- Without CHAT_TEST_DATABASE_URL the database tests skip and still print `ok`.
