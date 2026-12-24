# 0001 Deliver messages through Postgres

## Context

People in one room can be on different pods: always during a rolling update, and permanently
with more than one replica. Messages are stored in Postgres anyway.

## Options

| Option | For | Against |
|---|---|---|
| Channel inside the process, `Recreate` rollout | Least code | Chat is down during a deploy; never more than one pod |
| Postgres `LISTEN/NOTIFY` | No extra dependency; the insert and the notice commit together | One extra connection per pod; needs a direct connection |
| Redis pub/sub | Highest throughput | Second dependency; delivery can stop while history works |

## Decision

`LISTEN/NOTIFY`, carrying only IDs. After a lost connection the pod listens again and then tells
every session to reload, so nothing sent in between is missed.

## Costs

- Does not work through a transaction-mode pooler.
- One history query per session after a lost connection.

## Revisit when

- `chat_delivery_seconds` p99 stays above 500 ms while Postgres itself is healthy.
