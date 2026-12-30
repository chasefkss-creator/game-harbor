# Game Harbor for Windows · Lighthouse Preview 18 · In testing

## [Download Game Harbor for Windows (x64)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.18/Game-Harbor-Lighthouse-Setup-x64.exe)

Run **Game-Harbor-Lighthouse-Setup-x64.exe** on Windows 10 or 11. Choose your trusted home network and click **Install Game Harbor**. The installer opens the lighthouse dashboard and adds Game Harbor to Start. Setup installs Microsoft WebView2 if needed.

- **Minecraft Java** — create a world, choose a pack and add players. Game Harbor chooses an available port. When the server says **Running**, use **Copy address** for players on your home network.
- **Valheim, Project Zomboid and Palworld** — install and launch dedicated server tools through Steam.
- **Terraria** — use a dedicated server or open the game through Steam and select **Host & Play**.

**First start** · Windows and Linux x64 can prepare the Java runtime for supported Minecraft servers. You need internet access on first setup. For interrupted client downloads, choose **Install & join** again to recheck completed files and resume. Allow up to 2 GiB of extra space during installation.

**Play across homes** · In **Friends & chat**, choose **Create online account**. If you see **Home network only**, choose **Play across homes** first. Enter your Minecraft Java name for restricted worlds. Keep your recovery code private. Choose **Create a one-use friend code** and send it privately to your friend. They enter it during signup and you appear in each other’s friends list. Each code expires in 24 hours or when replaced. If you both already have accounts, add each other by username.

Start your server and use **Invite** next to your friend. On Linux, approve their Minecraft name in advance for a restricted world. Keep both apps open. The relay connects your PCs without router changes. Each accepted invitation shows whether it is connected. A copied home address works only on the host’s network. Valheim uses Crossplay. If a friend can’t join, choose **Connection help → Test my connection** in **Friends & chat**.

The limited public preview uses the Toronto service, separate from any private community. The operator can read messages and relayed game traffic. Signup is limited to 5 accounts per source address and 40 total per rolling day, with 250 accounts overall. The service allows eight active relay pairs with up to four per account. Each account can receive up to 20 GiB of relay game data monthly, subject to a shared 200 GiB UTC monthly outbound allowance. The last 10 GiB is reserved for non-game traffic. The service may refuse new connections when full. Use a private community code instead if you already have one.

Windows joined Iron’s Magic hosted on Linux, and Linux joined Magic and rituals hosted on Windows, using the Toronto relay. Both PCs shared a home internet connection. An additional process on the Toronto relay VPS read the Windows server’s Minecraft status. Full gameplay from two households remains untested. This unsigned Windows preview includes Pack Helper. Minecraft requires Java.

## Create a Minecraft server

1. Choose **Minecraft → Find a modpack**. Select a compatible release and choose **Use this pack**. Game Harbor sets the Minecraft version. For an unmodded server, choose Vanilla and pick the version. Give your world a name and choose **Create server**.
2. Enter your exact Minecraft Java name and up to eleven friends’ names. On each start this list replaces the previous game allowlist. Online account checks remain enabled.
3. Keep the PC online for the first start. Game Harbor checks for a suitable Java runtime and, if needed, downloads a verified private copy of Eclipse Temurin 17 for Minecraft 1.20.1, 21 for 1.20.5 through 1.21.11, or 25 for 26.x. This leaves the Windows Java default alone.
4. Review the [Minecraft EULA](https://www.minecraft.net/en-us/eula). Accept only if you agree. Choose **Start server** to download the game files from their providers and launch. Hosting requires internet access for initial downloads and account checks.
5. Wait for **Running**. Players at home can enter the displayed address in Minecraft Java under **Multiplayer → Direct Connection** using the matching game version. Use **Save and stop** before leaving. Run one server at a time and keep this PC awake.

## Versions and packs

- **Vanilla** gives you 22 Minecraft Java releases from 1.20.1 through 26.4.1, including 26.3. Each saved server has its own version and world.
- **[Fabulously Optimized 15.0.0](https://modrinth.com/modpack/fabulously-optimized/version/TB8JallB)** matches the server to vanilla 26.3. The graphics and client mods stay on the players’ PCs. This preset does not include any personal additions to the pack.
- **Fabric performance** selects 26.3, Fabric Loader 0.20.1, [Lithium](https://modrinth.com/mod/lithium/version/W9og9eYF) and [FerriteCore](https://modrinth.com/mod/ferrite-core/version/d5ddUdiB). The server downloads these when you start it.
- **Import .mrpack** reads a trusted Fabric pack and matches Minecraft and Fabric automatically. Only required server JARs with direct Modrinth CDN links and SHA-512 checksums are supported. Disabled, optional and client-only mods stay off the server. The host uses default settings for supported packs that include configuration, texture and shader files. Packs requiring server overrides, custom datapacks, embedded server downloads, scripts, Quilt or manual downloads are unsupported. Mods run with your Windows account’s permissions. Review the source before starting a modded server. Players install their matching client packs separately.

Game Harbor includes no game or mod binaries. Game Harbor downloads the selected files on demand from their providers. This Windows preview focuses on Minecraft Java. Game Night, Open Door and photo sharing are home-network features. No router changes are made. Steam Workshop support depends on the game. The Prism tools are for Minecraft Java.

## Mods and friend packs

**Use this pack** saves the pack information under **Game settings → Modpack** even if you close the app before creating a world. An existing world keeps its own pack. Select **Create new world with this pack** to use the download. If you downloaded a pack with an earlier preview, select its name in the Modpack list and choose **Check and use this pack**. Game Harbor compares it with the publisher’s release first. **Save file only** keeps a separate archive in Downloads.

**World rules & performance → Saved settings** is optional. Give the settings a name only if you want to reuse this combination of pack, rules and memory settings. Applying a preset to a saved world does not replace its pack. Player lists and worlds are separate.

Open **World tools → Prism instances** on the host PC. Select an instance to see its version, loader and play history. **Play on this PC** starts it through Prism Launcher, which handles sign-in. Only launch instances you trust.

Close Prism and Minecraft before editing. **Resource packs** and **Shaders** let you hide or show ZIP files up to 256 MiB. Harbor backs up the file before changing its name. Select packs in Minecraft to use them. **Worlds** shows local save folders and **Screenshots** previews PNGs up to 12 MiB. Both are read-only and stay on this PC.

**Mods → Check for updates** looks for newer releases that fit the instance’s Minecraft version and loader, for enabled mods only. It sends their file hashes to Modrinth, and CurseForge project IDs if you saved a key. Betas are offered only for mods you already run as betas, and are never ticked for you. If an update requires one particular beta of another mod, the review labels it. Mods locked in Prism are left alone. Harbor makes no copy if an update would need to change a locked mod or clearly breaks a version rule that a mod declares. For Fabric instances, **Review** lists each replaced and newly required file before **Make updated copy** builds a separate instance. The original stays as it is. The copy gets your enabled mods, the mod settings in `config` and your game options in `options.txt`. Worlds, resource packs, shader packs and turned-off mods stay in the original. Settings files can hold private details, such as server addresses or a mod’s access key; they stay on this PC. Links and very large settings files are left behind and counted. Forge, NeoForge and Quilt instances can check for updates but not apply them yet. CurseForge updates are checked for Fabric only.

To add mods, select an existing Fabric profile. Review files from Modrinth, an approved CurseForge key or your Downloads folder. Add mods to a new copy. Only install code from authors you trust. Windows protects the optional key for your Windows account.

Use **Manage mods → Prepare & share** to review the player and server files. Share the published GH1 code, or send a custom GH2 code with its matching .mrpack file. A code identifies the pack and grants no server access. Only mods and loader versions are covered. Extra configuration, worlds, accounts and mod binaries stay on the host. On Windows choose **Use a friend’s pack** and follow Pack Helper. Close the helper when done. Some files require a manual download from the author.

For a supported Minecraft pack, open **Friends & chat → Invitations** on your gaming PC. Choose **Accept & check pack** to check the exact Modrinth release. Review the publisher’s pack, version, size and any skipped extras. Choose **Install & join** only if you trust it. The mods run with your permissions. Sign in to [Prism Launcher](https://prismlauncher.org/download/) first and leave Game Harbor open. A matching Game Harbor profile can be reused. Otherwise, the app creates a separate profile and checks each file. Your existing profiles remain intact.

Supported packs include published Fabric releases in the catalog and Fabulously Optimized 15.0.0. These two additional releases set up their own Minecraft mod loader.

- [Magic and rituals](https://modrinth.com/modpack/magic-n-dungeons/version/rQYtNAVI) · The archive calls itself Magic n’ Dungeons. It uses Minecraft 1.20.1 and Forge 47.2.17. Game Harbor excludes the Fabric-only Friends & Foes file and its dependent village add-on from both computers.
- [Iron’s Magic 1.0.1](https://modrinth.com/modpack/irons-magic/version/Mp1gCapq) · Minecraft 1.21.1 with NeoForge 21.1.90.

For first-time Forge setup on Linux x64, close Prism, including its tray icon, before selecting **Install & join**. On systems with zlib-ng, Game Harbor uses a verified compression library for the installer. If Prism was open, quit it and retry **Play in Prism**.

Other Forge and NeoForge releases remain file downloads. The server uses default settings and omits client-only files. The player profile includes verified supported client settings. Both players should use Preview 18. Custom packs, old saves that lack a release reference, local file imports, manually added mods and packs requiring unsupported files still need manual setup. You can use **Play in Prism** to choose an existing matching profile. A Minecraft version alone cannot guarantee that mods match.

## Accounts and invitations

Use separate **Friends & chat** accounts for internet invites, chat and recovery codes. For **Game Night** on a trusted home network, a guest can save a profile in their browser, choose whether others see them online, mark favorite worlds or move to a different device. Give the new browser the transfer link and the six digits separately within two minutes. A successful move signs out the original browser. Invitations and transfers on the local network use HTTP. Keep those links private. The host can re-invite a player or revoke access.

Discord sign-in for saved home profiles is optional. For experienced hosts, configure a Discord public client, an HTTPS origin and its `/discord/callback` redirect. Put `{"origin":"https://harbor.example.org","client_id":"YOUR_NUMERIC_ID"}` in `%LOCALAPPDATA%\Game Harbor Host\discord.json` with your own values. On the same machine proxy that origin to `127.0.0.1:8799`, preserve Host and set X-Forwarded-Proto to https. Keep the dashboard private. Restart home sharing. No client secret is needed.

## Backups

Open **World tools → Backups** to see each world's last good save and its copies. Restore one as a new world, keep it forever, or save it to a different disk and bring it back later. Restoring never changes the original world.

Game Harbor copies a world when its server starts or stops. It keeps the six newest good saves of each world, plus any you keep forever and any you made by hand. Minecraft, Project Zomboid and Palworld copies made before this version are never cleaned up. Copies on another drive leave out Harbor's passwords and invitations. A game's own save files can still contain player names, and a Project Zomboid save includes its player accounts, so keep that drive private.

Prism singleplayer worlds appear here too. Close Prism and Minecraft before choosing **Back up now** or starting a new session with **Play on this PC**. Playing through Game Harbor makes a copy before launch, then copies changed saves after Minecraft exits if Game Harbor is still running and Prism recorded the play time. The Prism panel shows the date of a Minecraft crash report from the latest recorded session. To restore a copy, set up the original Prism instance first and give the new save folder a different name. Minecraft may still display the original world name.

## Files and removal

The installer puts the application under `%LOCALAPPDATA%\Game Harbor Host\program` and creates a per-user **Game Harbor** Start menu shortcut. Your network preferences are in `settings.json`. Each new server gets a `world-…` directory. The existing Host Preview 1 world stays in `minecraft-1.21.4` and appears as **My preview world**. Back up these folders while the app is closed.

This preview has no automatic uninstaller. To remove the program while keeping worlds, save and stop, close the app, delete the **Game Harbor** shortcut under `%APPDATA%\Microsoft\Windows\Start Menu\Programs` and remove only the `program` subfolder. Remove any manual router rules separately.

## Build and test

The build script in this folder also builds the Windows helper from ../client. Use a signed WebView2 bootstrapper. Run go test ./... and go vet ./... with the setup payload prepared. Set GH_UI_TEST=1 for the WebView2 dashboard smoke test.
