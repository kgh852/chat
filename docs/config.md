# Config

All configuration comes from environment variables, read once at startup. If a value is
missing or malformed, the process prints every problem and exits with status 1. Error messages
name the variable, never its value.

| Variable | Required | Default | Notes |
|---|---|---|---|
| `CHAT_SSH_HOST_KEY` | yes, secret | | Base64 of an unencrypted Ed25519 private key in OpenSSH format. `chat keygen` prints one. Keep it forever: a new key makes every returning user see a warning. |
| `CHAT_DATABASE_URL` | yes, secret | | `postgres://user:password@host:5432/chat`. Needs a direct connection, not a transaction-mode pooler. |
| `CHAT_SSH_PORT` | | `2222` | Port the app listens on. Keep it at 1024 or above. |
| `CHAT_OPS_PORT` | | `9090` | `/healthz`, `/readyz` and `/metrics`. Never expose it publicly. |
| `CHAT_ADMIN_FINGERPRINTS` | | empty | Comma-separated `SHA256:...` as printed by `ssh-keygen -lf key.pub` |
| `CHAT_MESSAGE_RETENTION` | | `720h` | Older messages are deleted |
| `CHAT_SHUTDOWN_DRAIN_DELAY` | | `5s` | Time between failing `/readyz` and closing sessions |
| `CHAT_LOG_LEVEL` | | `info` | `debug`, `info`, `warn`, `error` |
| `CHAT_LOG_FORMAT` | | `json` | `json`, `text` |
