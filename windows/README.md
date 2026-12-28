# Game Harbor for Windows · Lighthouse Preview 8

## [Download Game Harbor for Windows (x64)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.8/Game-Harbor-Lighthouse-Setup-x64.exe)

Run **Game-Harbor-Lighthouse-Setup-x64.exe** on Windows 10 or 11. Choose your trusted home network and click **Install Game Harbor**. The installer opens the lighthouse dashboard and adds Game Harbor to Start. Setup installs Microsoft WebView2 if needed.

- **Minecraft Java** — create a world, choose a pack and add players. Game Harbor chooses an available port. When the server says **Running**, use **Copy address** for players on your home network.
- **Valheim, Project Zomboid and Palworld** — install and launch dedicated server tools through Steam.
- **Terraria** — use a dedicated server or open the game through Steam and select **Host & Play**.

**Play together** · Open Friends & chat, register different usernames with the same private community code, and accept each other's friend requests. Start a server and choose Invite. To play across homes use a community reachable by both players. Valheim uses Crossplay. Keep both apps open. Use matching game versions and client mods. Only use a trusted community as its operator can read messages and relay traffic.

This unsigned preview supports home network play. Minecraft requires Java. Live multiplayer testing is pending. The Pack Helper bundled with Linux releases is an optional player tool.

## Create a Minecraft server

1. Choose **Minecraft** and **New world**. Name the server, select a pack or version, then click **Create server**.
2. Enter your exact Minecraft Java name and up to seven friends’ names. On each start this list replaces the previous game allowlist. Online account checks remain enabled.
3. Install a suitable [Java runtime](https://adoptium.net/temurin/releases/) if needed. The included 26.x releases need Java 25 or newer. The included 1.20.5–1.21.11 releases need Java 21 or newer. Reopen Game Harbor from Start after installing Java.
4. Review the [Minecraft EULA](https://www.minecraft.net/en-us/eula). Accept only if you agree. Choose **Start server** to download the game files from their providers and launch. Hosting requires internet access for initial downloads and account checks.
5. Wait for **Running**. Players at home can enter the displayed address in Minecraft Java under **Multiplayer → Direct Connection** using the matching game version. Use **Save and stop** before leaving. Run one server at a time and keep this PC awake.

## Versions and packs

- **Vanilla** gives you 21 Minecraft Java releases from 1.20.5 through 26.4.1, including 26.3. Each saved server has its own version and world.
- **[Fabulously Optimized 15.0.0](https://modrinth.com/modpack/fabulously-optimized/version/TB8JallB)** matches the server to vanilla 26.3. The graphics and client mods stay on the players’ PCs. This preset does not include any personal additions to the pack.
- **Fabric performance** selects 26.3, Fabric Loader 0.20.1, [Lithium](https://modrinth.com/mod/lithium/version/W9og9eYF) and [FerriteCore](https://modrinth.com/mod/ferrite-core/version/d5ddUdiB). The server downloads these when you start it.
- **Import .mrpack** reads a trusted Fabric pack and matches Minecraft and Fabric automatically. Only required server JARs with direct Modrinth CDN links and SHA-512 checksums are supported. Client-only and optional mods are skipped. Shared or server overrides, bundled files, Forge, NeoForge, Quilt and manual downloads are unsupported. Mods run with your Windows account’s permissions. Review the source before starting a modded server. Players install their matching client packs separately.

Game Harbor includes no game or mod binaries. Files are downloaded on demand from Mojang, Fabric and Modrinth. This Windows preview focuses on Minecraft Java. Game Night, Open Door and photo sharing are home-network features. No router changes are made. The Linux and Windows mod tools differ.

## Files and removal

The installer puts the application under `%LOCALAPPDATA%\Game Harbor Host\program` and creates a per-user **Game Harbor** Start menu shortcut. Your network preferences are in `settings.json`. Each new server gets a `world-…` directory. The existing Host Preview 1 world stays in `minecraft-1.21.4` and appears as **My preview world**. Back up these folders while the app is closed.

This preview has no automatic uninstaller. To remove the program while keeping worlds, save and stop, close the app, delete the **Game Harbor** shortcut under `%APPDATA%\Microsoft\Windows\Start Menu\Programs` and remove only the `program` subfolder. Remove any manual router rules separately.

## Build and test

See the build script in this folder. Run go test ./... and go vet ./... with the setup payload prepared. Set GH_UI_TEST=1 for the WebView2 dashboard smoke test.
