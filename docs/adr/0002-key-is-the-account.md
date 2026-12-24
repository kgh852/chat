# 0002 The SSH key is the account

## Context

Entering should take one command and no password.

## Options

| Option | For | Against |
|---|---|---|
| Public key is the account | Nothing to remember; proven by SSH itself | Losing the key loses the account; a new key is a new person |
| Nickname and password | Works from any machine | Password storage, guessing, resets |
| Invite codes | Bans hold | Visitors cannot just walk in |

## Decision

The SHA-256 fingerprint of the key that completed authentication. Without a key, a visitor is a
read-only guest.

## Costs

- A banned person can return with a new key. Three new accounts per address per hour slows this.
- One person with two machines has two accounts.

## Revisit when

- Banned people keep coming back: add invites.
