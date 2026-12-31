# Game Harbor 1.0 rollout checklist

Preview 28 is the current testing release. The numbers below identify workstreams. The remaining feature ideas are a backlog. The release candidate checklist below records what we still need to verify.

## Preview 28 desktop changes

- Custom client setup follows accepted friend invitations and temporary Discord links. Review required files before installation. The original profiles stay available.
- Working-profile comparison can explicitly check CurseForge client additions even when every server mod is on Modrinth. Hosts need their approved API key. Files restricted to manual distribution are verified locally.
- Updated copies offer selected resource and shader ZIPs and custom memory limits. Hosts can separately include reviewed Sodium and Mod Menu display switches.
- Quilt hosting supports Minecraft 1.21.1 with Quilt Loader 0.27.1. Other client-loader combinations remain subject to exact provider metadata.
- Account brings profile visibility, devices, recovery and blocked players together.

## Preview 27 desktop changes

- Friends & chat now puts search, friend requests, incoming games and recent conversations together. Choose **Invite** beside a friend to review the server and connection. Use **•••** for more actions or to invite an offline friend.
- On a fresh desktop setup, Game Harbor checks both public relay ports before sign-in. Signed-in public accounts also check game capacity. Existing home and private communities keep their saved choice. To move from a home profile to online play, choose **Play across homes**.
- **Online** indicates the service is reachable. **Limited connection** uses the backup port. If neither route works, **LAN only** offers local hosting with **Try online again**. **Service unavailable** explains capacity or service problems. A failed identity check stops online setup. An invitation and a player actually joining remain separate events.
- These checks do not open router ports, change the firewall, create an account or change a saved server. Public signup allows five accounts per network and 100 overall in a rolling 24 hours. Linking another device to an existing account uses no signup slot.

| Area | Included in this build | Remaining work |
| --- | --- | --- |
| 24 · Server health | Minecraft Java uptime, CPU, memory, disk space, tick delay warnings, crash hints, history and sizing advice | Other servers, network and player latency, TPS and bounded restart recovery |
| 25 · Updates and recovery | Manual and opt-in startup release checks, Linux saved-version switching and shortcut removal, existing installer repair flow, confirmed Windows removal that retains data | Signed in-app installation, Windows rollback, Linux program removal and cleanup of owned firewall rules |
| 26 · Connections | Invitation failure advice, retries and [local Minecraft player observation](preview-26-connection-review.md) for accepted invitations | Cross-household play, interrupted relay recovery and verification of real firewall prompts |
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
