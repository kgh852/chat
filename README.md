# chat

Terminal chat over SSH for chat.rlarngus.club. No client to install:

    ssh -p 2222 chat.rlarngus.club

Status: built, not deployed yet.

## Local

    cp .env.example .env && go run ./cmd/chat keygen >> .env
    docker compose up --build
    ssh -p 2222 localhost

## Docs

- [design.md](docs/design.md): what it is and why it is built this way
- [config.md](docs/config.md): every `CHAT_*` variable
- [run.md](docs/run.md): pod settings, release, measured load
- [adr/](docs/adr/): decisions
