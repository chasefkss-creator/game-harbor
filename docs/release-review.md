# Game Harbor · Local alpha review

**Decision** Keep this build local. The flagship test is whether a first-time host can get a friend on another network into the right world with the right mods and then play the same save again next weekend.

## What we learned from RealmSwap

Reviewed the public [RealmSwap source snapshot](https://github.com/RealmSwap/RealmSwap/tree/77e2e80fff7585ca77a90969d5c48bdc27e8f68a). These are independent design decisions. No RealmSwap code was included.

| Observed behavior | Implication for Harbor |
| --- | --- |
| [Session summaries](https://github.com/RealmSwap/RealmSwap/blob/77e2e80fff7585ca77a90969d5c48bdc27e8f68a/src/lib/sessions.ts) separate the roster count from raw Discord IDs. The [event watcher](https://github.com/RealmSwap/RealmSwap/blob/77e2e80fff7585ca77a90969d5c48bdc27e8f68a/src/bot/watchers/eventWatcher.ts) can announce and start a session. | Keep Play now distinct from a scheduled RSVP. Copy a private game invite without the host dashboard, password or approved player list. A Discord bot can wait. |
| [Tunnel management](https://github.com/RealmSwap/RealmSwap/blob/77e2e80fff7585ca77a90969d5c48bdc27e8f68a/src/lib/tunnels.ts) manages per-server setup. [Connectivity checks](https://github.com/RealmSwap/RealmSwap/blob/77e2e80fff7585ca77a90969d5c48bdc27e8f68a/src/lib/connectivityCheck.ts) consider several possible failures. | Provide game-specific setup, distinguish server readiness from a verified outside join and retain a manual fallback. This alpha doesn't provision a relay. Test a guided provider account flow next. |
| [Backup verification](https://github.com/RealmSwap/RealmSwap/blob/77e2e80fff7585ca77a90969d5c48bdc27e8f68a/src/lib/backupVerify.ts) inspects contents and samples larger archives. | Keep the original world and its mod revision. A successful load and second join on an isolated copy is the release criterion. |

## What changed

* The Linux wizard chooses a home network. Game addresses supports a Minecraft relay hostname and an explicit list of approved players. Dashboard pairing, RSVP and chat remain private. Bedrock has a guide and invitation builder for separately managed servers.
* Minecraft Java supports pinned Fabric packs, the original Modrinth release behind a native Prism profile and an offline custom export of the enabled mods. Vanilla versions come from the Mojang release list. Windows and Linux players can review pack codes and files. See the [client guide](../client/README.md) and [host guide](../portable/README.md).
* [Modrinth](https://docs.modrinth.com/api/operations/getprojectversions/) and [CurseForge](https://docs.curseforge.com/rest-api/) share a review-before-copy workflow. Steam item and collection lookups use the [public Workshop metadata methods](https://partner.steamgames.com/doc/webapi/isteamremotestorage?l=english). No automatic subscriptions, cloud accounts, billing or router changes.
* Claude reviewed source excerpts for the scheduler, pack preparation, dependency selection, helper and provider integrations. Changes include no surprise server replacement, visible unavailable backups, pinned vanilla history, repair of altered pack caches, filtered player-only content, late-response handling, staged additions and recovery from partially unavailable Workshop collections. These reviews covered code, not release certification.

## Before public testing

1. Recheck fresh Debian and Fedora hosts with the actual ZIP. Check Java 21 and 27 discovery, sandbox files, setup, upgrade and removal. Follow the [Windows host plan](windows-host.md). The Windows preview currently prepares player packs.
2. Confirm an actual import on a new Windows PC and Linux PC. Test a real Fabric server, a repeated join after a pack change, a vanilla save restore, mod conflict and interrupted downloads. Exclusive mod variants and third-party configuration can still need manual adjustment.
3. Exercise a real off-network join and a rejected unapproved player. Check relay expiry and saved backup recovery. Test a Build 42 world with maps and Workshop dependencies and a separate Bedrock invitation. Ask five unfamiliar pairs to try, aiming for four successful joins within 15 minutes without coaching.
4. Obtain provider approval for the intended distribution model, audit rights, attribution and fallback links, and agree a support and update policy. Sign builds and publish independent verification information. Never post private fixtures or include a shared developer key in client binaries.
5. Start with free local hosting. Consider optional contributions, help with setup or a managed relay only once repeat use and the costs are measured.
