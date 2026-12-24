# Private Rooms Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans.

**Goal:** Rooms made by anyone and entered with an invite code, and direct messages, in v0.1.3.

**Spec:** [design.md](../../design.md) (Rooms), [ADR 0004](../../adr/0004-private-rooms.md)

## Global Constraints

- One release, v0.1.3. The owner asked not to split it.
- Limits: 5 rooms owned, 20 joined, 50 members, 50 direct chats, 10 code tries per 10 minutes.
- Existing messages are kept: people who wrote in a room become its members.

## Tasks

1. **Store.** Migration 00006; `members`; `CreateRoom`, `JoinRoom`, `OpenDirect`, `LeaveRoom`,
   `Kick`, `CloseRoom`, `RenewCode`, `MarkRead`, `People`. Messages are read and written only by
   members.
2. **Hub.** Subscriptions know their user. `RoomsChanged` goes to one user; a removed member
   stops receiving the room at once.
3. **Service.** Names, codes, rate limits, owner rights.
4. **UI.** Home screen, room list with direct chats, commands, people list, unread from the
   database, key instructions for guests.
5. **Whole app.** End-to-end tests, load run, docs, release.

## Review Focus

- A person who was kicked, or never joined, reads or writes a room by its ID.
- Two people use the last place in a room at the same moment.
- A direct message sent before the other side has loaded the new chat still counts as unread.
- The owner leaves; the last member leaves.
- Upgrading a database that already has messages.
