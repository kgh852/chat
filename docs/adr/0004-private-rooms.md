# 0004 Rooms are private and entered with a code

## Context

Every room was public, so everyone saw every conversation. The owner wants rooms like those in
Discord or KakaoTalk: made by anyone, entered by invitation, plus direct messages.

## Options

| Option | For | Against |
|---|---|---|
| Public rooms and private ones | Strangers can meet | Needs reporting and stronger moderation; two kinds of room to explain |
| Private rooms with an invite code | Nothing is visible without an invitation; a code can be sent anywhere | A leaked code lets people in until it is changed |
| Invite by nickname only | No code to leak | The other person must already have an account |

## Decision

Rooms are private and have one code of 10 random characters. The person who made the room owns
it. Direct messages can be started only with someone who shares a room, so a nickname alone is
not enough to write to a stranger.

Membership is checked in the SQL that reads and writes messages, not only in the UI. Kicking
someone replaces the code.

## Costs

- A visitor without friends here sees an empty screen.
- Without an SSH key there is nothing to read, so guests only see how to make a key.
- Messages are stored as plain text. Whoever can read the database can read private rooms.
- New members see messages from before they joined.
- Someone who left a direct chat can be brought back by the other person while they share a room.
- When a room owner is banned, nobody can manage that room until the owner is unbanned.

## Revisit when

- Members need privacy from the operator: that means end-to-end encryption and a client program.
