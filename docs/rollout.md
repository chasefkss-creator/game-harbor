# Game Harbor 1.0 rollout checklist

Preview 25 combines the first working changes across the seven planned milestones. The numbers below identify workstreams. Only one test package is being built for each desktop platform.

| Area | Included in this build | Remaining work |
| --- | --- | --- |
| 24 · Server health | Minecraft Java uptime, CPU, memory, disk space, tick delay warnings, crash hints, history and sizing advice | Other servers, network and player latency, TPS and bounded restart recovery |
| 25 · Updates and recovery | Manual and opt-in startup release checks, Linux saved-version switching and shortcut removal, existing installer repair flow, confirmed Windows removal that retains data | Signed in-app installation, Windows rollback, Linux program removal and cleanup of owned firewall rules |
| 26 · Connections | Invitation failure advice, retries and [local Minecraft player observation](preview-26-connection-review.md) for accepted invitations | External reachability checks, NAT diagnosis, relay fallback, transport details and end-to-end validation |
| 27 · Modpacks | Dependency display, pin and lock visibility, declared conflict checks, reviewed Fabric, Forge, NeoForge and Quilt updates, invitation repair and optional resource and shader ZIP copying | Broader standalone mod installs, version controls and rollback, pack import coverage, pack updates and more copy options |
| 28 · Administration | Owner-controlled save-and-stop timers for local Zomboid and Palworld servers and per-world backup limits | Recurring backup and restart schedules, idle shutdown, warnings, admin history, permissions, cloning, and notifications |
| 29 · Prism | Compare enabled mods between local profiles and guide manual isolation on a copy | Java selection, launch arguments, download queue and broader client/server checks |
| 30 · Usability | Saved server search, guided shortcuts, release help and cross-platform UI review | Unified library, presence, notifications, Android, accessibility, controller and Steam Deck validation |

## Release candidate evidence to collect

Use disposable profiles and consenting test accounts. Keep personal logs and tokens out of reports.

- [ ] Install cleanly and upgrade an older copy on Windows and Linux. Check preserved worlds, settings and account boundaries. Verify uninstall cancellation and removal with unrelated files present.
- [ ] Restore an exported backup after a failed update or interrupted write. Start the restored copy and confirm the original world still loads.
- [ ] Use separate signed-in accounts on two physical networks. Send an invitation from chat, accept a link, disconnect, reconnect and verify the player appears in the server list. Repeat with an expired invitation and a blocked port.
- [ ] Test multiple Minecraft and loader versions, including Crazy Craft, and at least one large pack requiring manual downloads. Record the exact pack release and each unsupported combination.
- [ ] Test real firewall prompts and cleanup on both hosts. Confirm a declined prompt leaves the rules unchanged.
- [ ] Run an extended server session with players, a timed shutdown and a restart. Check saves, logs, resource use and memory after each cycle.
- [ ] Repeat the two independent reviews against the exact release candidate. Resolve significant issues and rerun platform and browser suites.
- [ ] Sign the Windows installer with a publicly trusted certificate. Verify release checksums and both GitHub downloads from boof.life after publication.
