# Prism integrations in the development checkout

Open **World tools → Prism instances** on the gaming PC. These additions are local development changes after the [Prism 12 comparison](prism-comparison.md). Older packages do not include them. Use Prism Launcher 12 for the editor and import shortcuts.

| Area | What to try | Current boundary |
| --- | --- | --- |
| Library discovery | Check the library and group filters, then open a secondary profile in its own Prism installation. | Additional roots are read-only in Harbor. Linux can list Flatpak and custom roots, with direct Harbor changes limited to its native default. Windows follows the configured primary folder. Earlier profiles can shadow a duplicate folder ID. |
| Client Java | Expand **Client Java** for the last recorded runtime, memory and possible conflicts with the game version. | Automatic selection can change the actual runtime. Use Prism’s Java test to verify it. Harbor does not execute a configured Java path or display command text. |
| Pack providers | **Find & install modpacks** supports Modrinth, CurseForge, FTB, Technic, ATLauncher and local archives. Review a release and install a separate client profile, then play through Prism. | Check the platform README for unsupported formats and manual downloads. Prism tools remain available. |
| Managed packs | Open **Pack version and mod loader**. Check a managed Modrinth profile and compare a newer version before updating a copy. | Review covers pack version, game, loader, declared files, overrides and local mod changes. Local config edits are excluded. Apply in Prism. Keep the original and its saves for recovery. |
| More loaders | Check loader labels on enabled files. Make a test copy and use the named editor button for Forge, NeoForge and Quilt. Refresh after closing Prism. | The updater can create reviewed copies for supported Fabric, Forge, NeoForge and Quilt profiles. Adding new standalone mods through the catalog still requires Fabric. A successful copy does not prove gameplay compatibility. |
| Resources | Choose **Download resource packs, shaders or data packs**. Search Modrinth, review a stable ZIP and save it to Downloads. | The search shares content type, search text and game version. Rechecking the release, SHA-512, file size and ZIP directory does not guarantee compatibility. The download limit is 128 MiB. Use the editor for data packs. No world is changed automatically. |
| Crash Detective | Expand **Live log events** or use the option to keep required libraries enabled while testing subsets of Fabric mods. | Event categories come from recent log tails while the panel is open. The guide uses top-level Fabric declarations. Nested libraries, version solving and automatic test launches remain outside it. Test changes manually on a disposable copy. |
| Organization | Filter by Prism group and look for notes indicators. Use the editor for advanced settings. | Notes content stays private. Existing primary profile icons are retained. Custom icon editing, group changes and applying reusable templates are still handled in Prism. |

## Test before wider release

Use a disposable account and profile. Exercise a real Flatpak file transfer, removable drive changes and duplicate IDs. Compare and update a real managed pack in a copy. Check launch and rollback for each loader, inspect the original after cancellation and run a two-network invitation test. Keep raw logs, paths and account details out of shared reports.

## Single-app launch target

On Windows and Linux, choose **Join my server** on a running managed Tekkit 2 or Hexxit II server. Harbor derives the address from its own session and verifies the local client profile. Friends can approve the matching client release in **Invitations**. The server scan checks mod files on disk. It cannot attest to the contents of a running Java process, every mod configuration or a third-party server.

Game Harbor has its own Entra registration and a submitted Minecraft Java API application. The desktop trial keeps account tokens in memory for a single launch. It leaves Prism credentials untouched.

Test on clean Windows and Linux user accounts with no launcher installed. Start with a guest host and a first-time invited player. Verify ownership, expired sign-in, switching accounts, cancellation, insufficient space, server restart, a changed mod, and a second join after reboot. Validate the actual player roster. Repeat the same task from a friend invitation and from a shared link. Keep a manual route for files whose publishers require it.

## Independent launcher preparation

The development-only `windows/cmd/launchercheck` command prepares vanilla files without reading Prism or executing Java. Its `-files` option includes the official client, libraries, Java runtime and every asset object. Game Harbor's normal Join and Play controls still use Prism.

Local verification covered 1.7.10, 1.12.2, 1.16.5, 1.21.4 and the current 26.4.1 release on Linux. The five verified indexes reference 8,493 distinct objects across versions. Shared objects are stored once. The asset tests exercise cache reuse, corruption repair, refusal of altered bytes and refusal of linked object directories. Old resource indexes requesting virtual or resources-directory mappings remain unsupported.

The internal vanilla launch planner now accepts the checked metadata for all five versions, including 26.4.1's Java 25 arguments. Tests use a synthetic identity and never execute the resulting command. The preparation step also verifies Mojang's logging configuration for old clients before accepting their launch plan.

Opus reviewed the asset and logging downloads. The follow-up changes normalize the preparation cache path, distinguish resource write failures from download failures and allow an absent logging section only when the planner's library check accepts the version without it. Neither this planner nor the file downloader establishes a Minecraft session.

This stage passed 35 Linux launcher tests under the race detector, including the real cached metadata check. Dbox passed its base launcher suite and the cached metadata check separately. Three Windows symlink cases were skipped because the test user could not create them. Full asset preparation completed on dbox for Minecraft 1.12.2 and 26.4.1. The planner's current vanilla defaults are a 512 MB initial heap and a 2 GB maximum heap. The direct Fabric review offers 2, 4, 6 or 8 GB. Choose a limit that leaves enough memory for the server and desktop.

The code remains local. No standalone Minecraft game session was launched. Public downloads, website pages and the existing Prism launch path were not replaced by this development tool.

## Direct play trial

The opt-in desktop build adds a vanilla version field and supports accepted vanilla invitations and reviewed Modrinth Fabric invitations. The community supplies the current invite. Only the local client can choose an approved pack and a verified LAN or relay destination. The account exchange checks Xbox, Minecraft login, Java ownership, profile and multiplayer permissions. The player confirms the name before starting. The client polls again on confirmation and rejects a changed or revoked invite. A Game Harbor guest account provides no Minecraft authorization.

Fabric preparation checks the loader profile, library origins and checksums, removes duplicate libraries and selects KnotClient. Java receives the game token on standard input through a small bootstrap class. Its source is in `windows/internal/launcher/bootstrap`. Run `go generate ./internal/launcher` from `windows/` with a JDK supporting `--release 8` to regenerate it. The bootstrap test uses an isolated Java fixture. The simulated desktop test stops at confirmation. Neither test starts Minecraft.

Vanilla releases keep separate game folders. Pick a previous version under **On this PC** to reopen its worlds. A blank version starts the latest release. The list comes from local folder names and stays on this PC.

For a matching direct Fabric profile, Harbor checks the reviewed files and moves `.fabric` to `GameHarbor/packs/.retired-fabric-*` before reuse. Fabric rebuilds its cache on launch. Harbor removes a newly retired processed or remapped JAR only when a previous retirement for that profile contains identical bytes at the same path. Changed files, unknown files, links and older retirement folders are preserved, so disk use can still grow. Other unexpected JARs prevent reuse. Prism profiles keep their existing checks.

To exercise the Java handoff, point `HARBOR_HANDOFF_CHECK` at the prepared launcher cache, put a modern JDK on PATH and run `go test -count=1 -run TestJavaHandoffPublishedReleases ./internal/launcher` from `windows/`. The test can download missing libraries, logging configuration and runtime files. It replaces the game classpath with isolated Java test classes and a dummy ticket.

The direct path requires multiplayer permission even for the main menu, and asks for sign-in each time. Other loaders, Technic and ordinary host controls still use Prism. Live account verification, starting the actual game and connecting two authenticated players with this path remain open.

## Launcher review

The opt-in build supports a local player choice bound to the current desktop session. The community registry has no live proof provider yet. Confirming direct play rechecks the original invitation and destination. A temporarily blank LAN address during a community restart can pause joining while downloads continue.

Java installation caches verified objects during interrupted downloads. When repairing a damaged runtime, Harbor verifies the replacement first and retains the old folder under a private `.damaged-java-…` name. Old quarantined folders can consume additional disk space. Links are refused. The direct path limits game environment variables to desktop and system settings. Test custom GPU, audio and desktop integrations before enabling this path by default.

The Windows game process uses the no-console creation flag. A live desktop session still needs to verify window behavior. Game Pass entitlement behavior also needs live verification. Do not relax the entitlement or multiplayer checks to make a failed sign-in proceed.
