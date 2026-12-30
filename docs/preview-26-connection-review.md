# Preview 26 connections · second review

**30 December 2026.** This review covers the first connection changes in the combined Preview 25 test package. The Preview 26 label identifies the roadmap item. The remaining scope is listed in [the rollout checklist](rollout.md).

## What counts as a join

An invitation is accepted when the friend accepts it. A relay can connect during a server-list check before a player joins. The host can separately see whether the running Minecraft server has reported the Java name entered in a friend's profile. This is a local observation. It cannot establish who controls the account or which route they took to the server.

- Only an accepted, outgoing Minecraft invitation for a matching active session can get a player observation. The local page gets a state per invitation. Other players' names are excluded.
- A missing report is unknown. A missing profile name and a name shared by multiple friends are distinct cases. A lost refresh hides a previous confirmation. On Linux the companion rejects reports older than 15 seconds for this check.
- Individual log events are reconciled with complete server lists when available. A duplicate, decorated or incomplete list suspends confirmation until a valid list arrives. The feature adds no continuous polling command to a server.

## Independent review

Astra reproduced missed joins and leaves after a nonempty list, pre-ready events on Windows and blocked reads of a Linux named pipe. Opus traced decorated display names, duplicate self-declared profiles, stale direct statuses and reuse of an old reader. The changes include parser and browser regressions, per-reader state, one lookup per room per refresh, and checks against a prepared Linux world with online mode disabled.

## Recorded session replay

Both the Python reader and the Go parser used by the Windows host replayed three earlier local LAN console logs independently. Each reader saw the ready signal, reported the same sequence of player counts and ended with an empty roster. The replay checked counts only. No log excerpts, player names or network addresses are included.

| Earlier session | Changes in player count |
| --- | --- |
| UV | 1 → 0 |
| Adrenaline | 1 → 2 → 1 → 0 |
| Smooth | 1 → 2 → 1 → 0 |

## Before release

Repeat with two signed-in clients on separate networks, testing chat, invite links and a direct connection. Include a server-list ping without a login, disconnect while others remain, stopped and restarted sessions, a changed Java name and a modded server that decorates player names. Unexpected server logs, nicknames and localized messages may still leave the display stale or unknown. Test external reachability and relay fallback separately.
