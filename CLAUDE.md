# chat

Public terminal chat reached with plain `ssh`, in the style of `ssh terminal.shop`.
Single Go binary that is itself the SSH server; Postgres holds all state.
Runs as a Deployment on k3s. Kubernetes manifests, Vault, DNS and firewall rules live in
the lab repo, not here.

This file is the only project instruction. Ignore `../CLAUDE.md`; it belongs to other projects.
Conventions follow github.com/kgh852/link; look there before inventing a new one.

Status: design only. [docs/design.md](docs/design.md) is a draft until the owner approves it.
Do not write product code before that.

This will face the public internet. Defaults are production values; anything relaxed for
local use must be opt-in and impossible to enable by accident.

## Talking to the owner

- Answer in Korean (해요체). Conclusion first, then the reasons.
- Files in this repo, commits and PRs are in English.

## Planned layout

- cmd/chat: wiring only.
- internal/<pkg>: one concern per package. The UI calls the chat service, never the store.
- migrations/: goose SQL, embedded. Never edit an applied migration; add a new one.
  Old and new pods share the schema during a rollout: expand first, contract a release later.
- docs/: how it works and how to run it. docs/adr/ holds decisions once they are approved.

## Rules

- Config is env only (CHAT_*). A new variable goes into internal/config, .env.example
  and docs/config.md in the same change; a test enforces it.
- The app knows nothing about its environment. Public port, host name and node are lab's.
- Strip control and escape characters from every user-supplied string (message, nickname,
  SSH user name, TERM) before it is stored, logged or drawn. A raw escape sequence runs in
  every reader's terminal.
- Identity is the public key that completed authentication, never one that was only offered.
- Never log message bodies, keys or client IPs. Never store raw client IPs.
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
- One topic per PR. Body: Problem / Cause / Fix / Verification.
- Release: push tag vX.Y.Z on main. lab Image Updater follows the semver image tag.

## Notes

Non-obvious findings. Add one line when something surprises you; delete it when it stops being true.

- OpenSSH tries the `none` auth method first. If the server accepts it, the client never
  offers a key and everyone looks like a guest.
- `*.rlarngus.club` names resolve to Cloudflare's proxy, which does not carry SSH.
  `chat` needs its own DNS-only record.
