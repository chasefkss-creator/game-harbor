# Game Harbor for Windows

**[Download the Windows installer (x64)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.2/Game-Harbor-Setup-Windows-x64.exe)**

One download includes the installer and the standalone desktop app. No GitHub account, browser dashboard, command prompt or separate host download is needed. This is an unsigned test release for 64-bit Windows 10 and 11.

## Install

1. If you used a previous preview, save and stop its server and exit the preview. Back up any worlds you want to keep.
2. Run **Game-Harbor-Setup-Windows-x64.exe**. Choose your home Wi-Fi or Ethernet connection and confirm you trust it. Keep the suggested TCP game port unless setup reports a conflict.
3. Leave **On my home network** selected to play at home. For guests elsewhere, choose **From another home** and read **Router instructions**. See the [network guide](../docs/windows-host.md).
4. Click **Install Game Harbor**. Wait for **Game Harbor is installed**, then click **Open Game Harbor**. The installer closes. Any time later use **Start → Game Harbor**. Removing the downloaded installer will leave the app in place.

## Create a server in the app

1. From **My servers**, click **Create server**. Name the server, choose a modpack or vanilla Minecraft Java, and check the version. Click **Create server** to save it. Creating a server does not start a game.
2. Enter your exact Minecraft Java name and up to seven friends’ names. On each start this list replaces the previous game allowlist. Online account checks remain enabled.
3. Install a suitable [Java runtime](https://adoptium.net/temurin/releases/) if needed. The included 26.x releases need Java 25 or newer. The included 1.20.5–1.21.11 releases need Java 21 or newer. Reopen Game Harbor from Start after installing Java.
4. Review the [Minecraft EULA](https://www.minecraft.net/en-us/eula). Accept only if you agree. Choose **Start server** to download the game files from their providers and launch. Hosting requires internet access for initial downloads and account checks.
5. Wait for **Running**. Players at home can enter the displayed address in Minecraft Java under **Multiplayer → Direct Connection** using the matching game version. Use **Save and stop** before leaving. Run one server at a time and keep this PC awake.

## Versions and packs

- **Vanilla** gives you 21 Minecraft Java releases from 1.20.5 through 26.4.1, including 26.3. Each saved server has its own version and world.
- **[Fabulously Optimized 15.0.0](https://modrinth.com/modpack/fabulously-optimized/version/TB8JallB)** matches the server to vanilla 26.3. The graphics and client mods stay on the players’ PCs. This preset does not include any personal additions to the pack.
- **Fabric performance** selects 26.3, Fabric Loader 0.20.1, [Lithium](https://modrinth.com/mod/lithium/version/W9og9eYF) and [FerriteCore](https://modrinth.com/mod/ferrite-core/version/d5ddUdiB). The server downloads these when you start it.
- **Import .mrpack** reads a trusted Fabric pack and matches Minecraft and Fabric automatically. Only required server JARs with direct Modrinth CDN links and SHA-512 checksums are supported. Client-only and optional mods are skipped. Shared or server overrides, bundled files, Forge, NeoForge, Quilt and manual downloads are unsupported. Mods run with your Windows account’s permissions. Review the source before starting a modded server. Players install their matching client packs separately.

Game Harbor includes no game or mod binaries. Files are downloaded on demand from Mojang, Fabric and Modrinth. This Windows preview focuses on Minecraft Java. It has no built-in game relay, automatic router changes or Linux host feature parity.

## Files and removal

The installer puts the application under `%LOCALAPPDATA%\Game Harbor Host\program` and creates a per-user **Game Harbor** Start menu shortcut. Your network preferences are in `settings.json`. Each new server gets a `world-…` directory. The existing Host Preview 1 world stays in `minecraft-1.21.4` and appears as **My preview world**. Back up these folders while the app is closed.

This preview has no automatic uninstaller. To remove the program while keeping worlds, save and stop, close the app, delete the **Game Harbor** shortcut under `%APPDATA%\Microsoft\Windows\Start Menu\Programs` and remove only the `program` subfolder. Remove any manual router rules separately.

## Build and test

Build on Linux with Bash, Go 1.22 or newer and MinGW-w64 windres. The installer embeds the desktop executable produced by the first build step. Use the script to build both.

    go test -race ./...
    go vet ./...
    GOOS=windows GOARCH=amd64 go vet ./...
    ./build.sh

Set WINDRES if the resource compiler has a different name. The optional GAME_HARBOR_DOWNLOAD_TEST=1 test downloads and validates the 26.3 performance preset into a temporary folder without launching Java. Run the Windows-specific tests on Windows with `go test ./...`.

The installer, Start menu relaunch, saved server library and version matching have been exercised under Wine. Native Windows installation, real Java hosting, joining from a second PC and saving a live world still need testing. Windows may warn about the unsigned download.
