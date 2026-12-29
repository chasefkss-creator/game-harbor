# Game Harbor for Windows · Lighthouse Preview 12

## [Download Game Harbor for Windows (x64)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.12/Game-Harbor-Lighthouse-Setup-x64.exe)

Run **Game-Harbor-Lighthouse-Setup-x64.exe** on Windows 10 or 11. Choose your trusted home network and click **Install Game Harbor**. The installer opens the lighthouse dashboard and adds Game Harbor to Start. Setup installs Microsoft WebView2 if needed.

- **Minecraft Java** — create a world, choose a pack and add players. Game Harbor chooses an available port. When the server says **Running**, use **Copy address** for players on your home network.
- **Valheim, Project Zomboid and Palworld** — install and launch dedicated server tools through Steam.
- **Terraria** — use a dedicated server or open the game through Steam and select **Host & Play**.

**Play together** · Open Friends & chat, register different usernames with the same private community code, and accept each other's friend requests. Start a server and choose Invite. To play across homes use a community reachable by both players. Valheim uses Crossplay. Keep both apps open. Use matching game versions and client mods. Only use a trusted community as its operator can read messages and relay traffic.

Minecraft Java 26.3 players joined in both directions through an internet relay in testing. Both PCs used the same home internet connection. Other games and separate households still need live tests. This unsigned Windows preview includes Pack Helper. Minecraft requires Java.

## Create a Minecraft server

1. Choose **Minecraft → Find a modpack**. Select a compatible release and choose **Use this pack**. Game Harbor sets the Minecraft version. For an unmodded server, choose Vanilla and pick the version. Give your world a name and choose **Create server**.
2. Enter your exact Minecraft Java name and up to seven friends’ names. On each start this list replaces the previous game allowlist. Online account checks remain enabled.
3. Install a suitable [Java runtime](https://adoptium.net/temurin/releases/) if needed. The included 26.x releases need Java 25 or newer. The included 1.20.5–1.21.11 releases need Java 21 or newer. Reopen Game Harbor from Start after installing Java.
4. Review the [Minecraft EULA](https://www.minecraft.net/en-us/eula). Accept only if you agree. Choose **Start server** to download the game files from their providers and launch. Hosting requires internet access for initial downloads and account checks.
5. Wait for **Running**. Players at home can enter the displayed address in Minecraft Java under **Multiplayer → Direct Connection** using the matching game version. Use **Save and stop** before leaving. Run one server at a time and keep this PC awake.

## Versions and packs

- **Vanilla** gives you 21 Minecraft Java releases from 1.20.5 through 26.4.1, including 26.3. Each saved server has its own version and world.
- **[Fabulously Optimized 15.0.0](https://modrinth.com/modpack/fabulously-optimized/version/TB8JallB)** matches the server to vanilla 26.3. The graphics and client mods stay on the players’ PCs. This preset does not include any personal additions to the pack.
- **Fabric performance** selects 26.3, Fabric Loader 0.20.1, [Lithium](https://modrinth.com/mod/lithium/version/W9og9eYF) and [FerriteCore](https://modrinth.com/mod/ferrite-core/version/d5ddUdiB). The server downloads these when you start it.
- **Import .mrpack** reads a trusted Fabric pack and matches Minecraft and Fabric automatically. Only required server JARs with direct Modrinth CDN links and SHA-512 checksums are supported. Disabled, optional and client-only mods stay off the server. The host uses default settings for supported packs that include configuration, texture and shader files. Packs requiring server overrides, custom datapacks, embedded server downloads, scripts, Forge, NeoForge, Quilt or manual downloads are unsupported. Mods run with your Windows account’s permissions. Review the source before starting a modded server. Players install their matching client packs separately.

Game Harbor includes no game or mod binaries. Files are downloaded on demand from Mojang, Fabric and Modrinth. This Windows preview focuses on Minecraft Java. Game Night, Open Door and photo sharing are home-network features. No router changes are made. Steam Workshop support depends on the game. The Prism tools are for Minecraft Java.

## Mods and friend packs

**Use this pack** saves the pack information under **Game settings → Modpack** even if you close the app before creating a world. An existing world keeps its own pack. Select **Create new world with this pack** to use the download. **Save pack file** keeps an archive for manual import in Downloads and shows its location. A Forge download requires a compatible launcher and cannot be hosted by this Fabric server setup.

**World rules & performance → Saved settings** is optional. Give the settings a name only if you want to reuse this combination of pack, rules and memory settings. Applying a preset to a saved world does not replace its pack. Player lists and worlds are separate.

Install Prism Launcher separately and select an existing Fabric profile. Close Prism and Minecraft before editing mods or memory. Review files from Modrinth, an approved CurseForge key or your Downloads folder. Add mods to a new copy. Only install code from authors you trust. Windows protects the optional key for your Windows account.

Use **Manage mods → Prepare & share** to review the player and server files. Share the published GH1 code, or send a custom GH2 code with its matching .mrpack file. A code identifies the pack and grants no server access. Only mods and loader versions are covered. Extra configuration, worlds, accounts and mod binaries stay on the host. On Windows choose **Use a friend’s pack** and follow Pack Helper. Close the helper when done. Some files require a manual download from the author.

For a supported Minecraft pack, open **Friends & chat → Invitations** on your gaming PC. Choose **Accept & check pack** to check the exact Modrinth release. Review the publisher’s pack, version, size and any skipped extras. Choose **Install & join** only if you trust it. The mods run with your permissions. Sign in to [Prism Launcher](https://prismlauncher.org/download/) first and leave Game Harbor open. A matching Game Harbor profile can be reused. Otherwise, the app creates a separate profile and checks each file. Your existing profiles remain intact.

Both players need Preview 12 for automatic setup. It works with supported published Modrinth Fabric packs selected in the catalog and the Fabulously Optimized 15.0.0 preset. Custom packs, old saves that lack a release reference, local file imports, manually added mods and packs requiring unsupported files still need manual setup. You can use **Play in Prism** to choose an existing matching profile. A Minecraft version alone cannot guarantee that mods match.

## Accounts and invitations

Use separate **Friends & chat** accounts for internet invites, chat and recovery codes. For **Game Night** on a trusted home network, a guest can save a profile in their browser, choose whether others see them online, mark favorite worlds or move to a different device. Give the new browser the transfer link and the six digits separately within two minutes. A successful move signs out the original browser. Invitations and transfers on the local network use HTTP. Keep those links private. The host can re-invite a player or revoke access.

Discord sign-in for saved home profiles is optional. For experienced hosts, configure a Discord public client, an HTTPS origin and its `/discord/callback` redirect. Put `{"origin":"https://harbor.example.org","client_id":"YOUR_NUMERIC_ID"}` in `%LOCALAPPDATA%\Game Harbor Host\discord.json` with your own values. On the same machine proxy that origin to `127.0.0.1:8799`, preserve Host and set X-Forwarded-Proto to https. Keep the dashboard private. Restart home sharing. No client secret is needed.

## Files and removal

The installer puts the application under `%LOCALAPPDATA%\Game Harbor Host\program` and creates a per-user **Game Harbor** Start menu shortcut. Your network preferences are in `settings.json`. Each new server gets a `world-…` directory. The existing Host Preview 1 world stays in `minecraft-1.21.4` and appears as **My preview world**. Back up these folders while the app is closed.

This preview has no automatic uninstaller. To remove the program while keeping worlds, save and stop, close the app, delete the **Game Harbor** shortcut under `%APPDATA%\Microsoft\Windows\Start Menu\Programs` and remove only the `program` subfolder. Remove any manual router rules separately.

## Build and test

The build script in this folder also builds the Windows helper from ../client. Use a signed WebView2 bootstrapper. Run go test ./... and go vet ./... with the setup payload prepared. Set GH_UI_TEST=1 for the WebView2 dashboard smoke test.
