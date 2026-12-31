# Game Harbor for Windows · Lighthouse Preview 28 · In testing

**Account** lets you change your avatar, Minecraft name and online visibility, hide chat previews for this session, unblock players, link or sign out devices, and replace your recovery code. Save the new code privately. Your Minecraft name is for friends to see. You still sign in to Minecraft through Prism.

**Custom mod invitations** work when both gaming PCs and the community service support Preview 28. With the server running, choose **Friends & chat → Invite → Check server mods**. Approve the Modrinth hash lookup, review the counts and choose **Invite to Minecraft**. Your friend chooses **Join game → View invite → Accept & check pack**, reviews the mods and chooses **Install & join**. Prism needs a signed-in Minecraft account. Only install mods you trust. The community stores client checksums, sizes, any manual CurseForge release identifiers and any display switches you explicitly include. Full configuration files, saves and mod binaries stay on your PC. Share unsupported packs separately. The client supports selected Fabric, Forge, NeoForge and Quilt releases. Game Harbor’s server controls support a smaller set and cannot start Quilt servers. To include client mods, choose **Use my working client profile** and review the additions. On an updated service you can also select the displayed Sodium or Mod Menu switches. Review the values before sending.

On a service with guest mod setup, choose **Create address with mod setup** for a one-time Minecraft address. Anyone with the link can see the shared mods and selected switches. Guests can choose **Open Game Harbor** in the browser or paste the full link in **Join game**, then select **Check required mods**. Review the files and settings before installation. If a CurseForge release requires a manual download, save it from the project page and choose **Find in Downloads** to verify it. Older links and address-only shares still require manual setup.

When a friend or guest pack changes, choose an earlier setup you recognize to compare the mods. Select resource ZIPs, shader ZIPs or custom memory limits to copy into the new profile. These choices stay on this PC. The original remains intact.

**Join game** shows invitations from friends. Open an invite to accept it and review the game or pack. For accepted Minecraft relays, **Check players** requests a live count. For a private Tekkit 2 or Hexxit II link, choose **Paste invite link**. Review the pack, then use the server address in Minecraft. Keep the link private.

**Bring a saved world** · In World tools → Backups, back up a Prism world and choose **Copy to server**. Match the Minecraft version and any required mods before starting the new server. Keep your original backup.

**Preview 28 test build** · On the Servers page, expand the getting-started guide for shortcuts to invitations, Prism and backups. Check public builds on GitHub by channel. The check runs on request or, if enabled, when the dashboard opens. It looks for a platform download and checksum list. Verify your download before running it. A public build can be older than this development build.

**Minecraft Java** · The host can see uptime, processor use, memory and free disk space where supported. A full CPU core is 100%. Low disk space and recent tick delays can trigger warnings. If startup fails, look for a suggested fix before retrying.

**Prism** · Open the profile comparison to check enabled mods between two local instances. Check unmatched files manually. When reviewing a Fabric mod installation or update, inspect required dependencies, version restrictions and declared conflicts. Compatibility depends on the metadata available for each mod.

**If Minecraft stays open in the background**, disconnect in the game and choose **Quit Game** whenever possible. If the window is gone, wait a minute for saves to finish. Ask the host to disconnect you if the server still lists you. Open **Prism instances → Find a stuck game**. For an older, hidden Prism client with no recent writes, Harbor offers **Force quit this game**. Check the profile and process ID before confirming. Force quitting can lose progress or damage a world. Harbor checks the process again after confirmation and never ends a game automatically.

**Prism instances → Crash Detective** checks local evidence for the selected instance. For the clearest result, choose **Watch next launch** before playing once. After closing Minecraft, choose **Check watched run**. Stop the watch before starting another. Without a watch, a missing launch time can leave up to seven days of old evidence in scope. A clean exit alone cannot confirm gameplay.

Crash Detective can flag a damaged archive, a locked save, invalid Java arguments, configuration errors or a registry failure. Use the suggested buttons to inspect memory, mods, shaders or resource packs. Review changes before saving. Keep the original world closed while testing changes to mods or data packs.

After reaching gameplay, choose **These settings worked** to save a local comparison. Check changes to Minecraft, loader, instance Java and memory settings, and enabled mod file metadata. Global settings and actual mod contents may differ. **Forget comparison** removes this reference. **Set up a test copy** opens the existing copy controls for review. Saves and personal settings stay with the original.

For a repeatable crash, open **Isolate a mod**. Make a disposable copy, then select the original again in Harbor. In Prism Launcher, change only the copy and avoid opening saved worlds. Reproduce the crash before testing. Exclude required libraries from the checklist and report each result to narrow down the enabled files. A different error can mean a missing dependency. Start over and keep that dependency enabled. Refreshing or switching profiles clears the guide.

The summary uses fixed labels and advice. Preview it before copying it into a support request. Harbor does not upload logs or automatically repair instances.

For a supported Modrinth invitation, Harbor checks a previous profile against the reviewed files. **Repair & join** builds a separate profile and leaves the old one intact. **Resume & join** rechecks saved downloads. If an individual transfer breaks, Harbor requests the remaining bytes when possible and checks the complete file. Cancelling discards any incomplete file.

If your connection drops, Harbor retries temporary relay failures while a friend invitation is active. You may need to rejoin from the game. If public sharing stops, start sharing again and send the current address.

In **Backups → Copies on another drive**, choose **Check copy** before migrating. Harbor checks the recorded file sizes and checksums and reads the Minecraft server settings. **Bring back** checks again and creates a separate world. Keep the original until you have loaded the new world and checked your progress.

Under **Backups**, choose **Verify copy** on a local Prism world backup. New copies have a checksum. Copies without one get a basic readability check. A match cannot guarantee the world will load.

To host a singleplayer save, close the game and Prism, open **World tools → Backups**, expand the Prism world and choose **Back up now**. On the new backup choose **Copy to server**. Game Harbor reads the Minecraft release from the save and lists matching server choices. Choose Vanilla only for worlds that work without gameplay mods. For a modded save, select an existing server with the same pack. Version matching alone cannot verify mod compatibility. A missing mod may remove blocks. The server copy starts with default settings and stays stopped until you choose it in **Servers**. Review access before starting. Singleplayer inventory may differ on a server. The original save, server worlds and backups stay intact.

The home firewall review now reports each server separately. Check blocked rules manually and test connectivity from another device.

## [Download the public Preview 28 for Windows (x64)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.28/Game-Harbor-Lighthouse-Setup-x64.exe)

Run **Game-Harbor-Lighthouse-Setup-x64.exe** on Windows 10 or 11. Choose your trusted home network or **Skip for now**, then click **Install Game Harbor**. The installer opens the lighthouse dashboard and adds Game Harbor to Start. Setup installs Microsoft WebView2 if needed.

- **Minecraft Java** — create a world, choose a pack and add players. Game Harbor chooses an available port. When the server says **Running**, use **Copy address** for players on your home network.
- **Valheim, Project Zomboid and Palworld** — install and launch dedicated server tools through Steam. For Project Zomboid and Palworld, open **Show server password** after startup. Send the new password privately each time, separately from the invite. Zomboid’s server password is separate from a player’s login.
- **Terraria** — use a dedicated server or open the game through Steam and select **Host & Play**. For a missing runtime, choose **Repair server files**. Setup checks Steam for the 32-bit Visual C++ 2010 package and downloads missing Visual C++ 2010 and XNA files from Microsoft as needed. It verifies the files and places them in Game Harbor’s private server folder. The Steam installation and Windows settings stay unchanged. If Visual C++ 2015 or later is missing, use the Microsoft x86 installer offered on the page.

For **Project Zomboid** or **Palworld** running on this PC, open **Save and stop timer**. Choose 15, 30, 60 or 120 minutes from now and confirm. **Auto stop** shows the new time. You can replace the timer or choose **Cancel timer** to keep playing until you stop the server. The saved profile stays unchanged. Warn players yourself before the normal shutdown begins. Palworld may wait up to 65 seconds for an autosave.

**First start** · Windows and Linux x64 can prepare the Java runtime for supported Minecraft servers. You need internet access on first setup. For interrupted client downloads, choose **Install & join** again to recheck completed files and resume. Allow up to 2 GiB of extra space during installation.

**Play across homes** · In **Friends & chat**, choose **Create online account**. If you see **Home network only**, choose **Play across homes** first. Enter your Minecraft Java name for restricted worlds. Keep your recovery code private. Choose **Create a one-use friend code** and send it privately to your friend. They enter it during signup and you appear in each other’s friends list. Each code expires in 24 hours or when replaced. If you both already have accounts, add each other by username.

Start your server and use **Invite** next to your friend. On Linux, approve their Minecraft name in advance for a restricted world. Keep both apps open. The relay connects your PCs without router changes. Each accepted invitation shows whether it is connected. A copied home address works only on the host’s network. Valheim uses Crossplay. If a friend can’t join, choose **Connection help → Test my connection** in **Friends & chat**.

The limited public preview uses the Toronto service, separate from any private community. The operator can read messages and relayed game traffic. Signup is limited to 5 accounts per source address and 100 total per rolling day, with 250 accounts overall. The service allows eight active relay pairs with up to four per account. Each account can receive up to 20 GiB of relay game data monthly, subject to a shared 200 GiB UTC monthly outbound allowance. The last 10 GiB is reserved for non-game traffic. The service may refuse new connections when full. Use a private community code instead if you already have one.

Windows joined Iron’s Magic hosted on Linux, and Linux joined Magic and rituals hosted on Windows, using the Toronto relay. Both PCs shared a home internet connection. An additional process on the Toronto relay VPS read the Windows server’s Minecraft status. Full gameplay from two households remains untested. This Windows preview includes Pack Helper. Minecraft requires Java.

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

**Mods → Check for updates** looks for newer releases that fit the instance’s Minecraft version and loader, for enabled mods only. It sends their file hashes to Modrinth, and CurseForge project IDs if you saved a key. Betas are offered only for mods you already run as betas, and are never ticked for you. If an update requires one particular beta of another mod, the review labels it. Mods locked in Prism are left alone. Harbor makes no copy if an update would need to change a locked mod or clearly breaks a version rule that a mod declares. For supported Fabric, Forge, NeoForge and Quilt instances, **Review** lists each replaced and newly required file before **Make updated copy** builds a separate instance. The original stays as it is. The copy gets your enabled mods, the mod settings in `config` and your game options in `options.txt`. You can include visible resource and shader ZIPs separately, up to 256 MiB each and 512 files or 1 GiB per folder, whichever comes first. Choose **Copy custom memory limits** to keep an active Prism memory override. Leave it unchecked to use Prism defaults. Worlds, unpacked packs and turned-off mods stay in the original. Settings files can hold private details, such as server addresses or a mod’s access key; they stay on this PC. Links and very large settings files are left behind and counted. Mixed loaders and unsupported metadata can prevent a copy. CurseForge checks require your approved API key. Test the copy before moving any worlds.

To add mods, select an existing Fabric profile. Review files from Modrinth, an approved CurseForge key or your Downloads folder. Add mods to a new copy. Only install code from authors you trust. Windows protects the optional key for your Windows account.

Use **Manage mods → Prepare & share** to review the player and server files. Share the published GH1 code, or send a custom GH2 code with its matching .mrpack file. A code identifies the pack and grants no server access. Only mods and loader versions are covered. Extra configuration, worlds, accounts and mod binaries stay on the host. On Windows choose **Use a friend’s pack** and follow Pack Helper. Close the helper when done. Some files require a manual download from the author.

For a supported Minecraft pack, open **Friends & chat → Invitations** on your gaming PC. Choose **Accept & check pack** to check the exact client release. The host checks the server’s mod files against the managed release before offering automatic setup. This works for supported Modrinth releases and two paired Technic packs, Tekkit 2 1.2.6 and Hexxit II 1.6.1. Only the release reference travels with the invitation. The guest gets the client pack from its publisher. If server mods have changed or the pack is unknown, check with the host before joining. Review the publisher’s pack, version, size and any skipped extras. Choose **Install & join** only if you trust it. The mods run with your permissions. Sign in to [Prism Launcher](https://prismlauncher.org/download/) first and leave Game Harbor open. A matching Game Harbor profile can be reused. Otherwise, the app creates a separate profile and checks each file. Your existing profiles remain intact.

Supported packs include published Fabric releases in the catalog and Fabulously Optimized 15.0.0. These two additional releases set up their own Minecraft mod loader.

- [Magic and rituals](https://modrinth.com/modpack/magic-n-dungeons/version/rQYtNAVI) · The archive calls itself Magic n’ Dungeons. It uses Minecraft 1.20.1 and Forge 47.2.17. Game Harbor excludes the Fabric-only Friends & Foes file and its dependent village add-on from both computers.
- [Iron’s Magic 1.0.1](https://modrinth.com/modpack/irons-magic/version/Mp1gCapq) · Minecraft 1.21.1 with NeoForge 21.1.90.

For first-time Forge setup on Linux x64, close Prism, including its tray icon, before selecting **Install & join**. On systems with zlib-ng, Game Harbor uses a verified compression library for the installer. If Prism was open, quit it and retry **Play in Prism**.

Other Forge and NeoForge releases remain file downloads. The server uses default settings and omits client-only files. The player profile includes verified supported client settings. Both players should use Preview 27. Custom packs, old saves that lack a release reference, local file imports, manually added mods and packs requiring unsupported files still need manual setup. You can use **Play in Prism** to choose an existing matching profile. A Minecraft version alone cannot guarantee that mods match.

## Accounts and invitations

Use separate **Friends & chat** accounts for internet invites, chat and recovery codes. For **Game Night** on a trusted home network, a guest can save a profile in their browser, choose whether others see them online, mark favorite worlds or move to a different device. Give the new browser the transfer link and the six digits separately within two minutes. A successful move signs out the original browser. Invitations and transfers on the local network use HTTP. Keep those links private. The host can re-invite a player or revoke access.

Discord sign-in for saved home profiles is optional. For experienced hosts, configure a Discord public client, an HTTPS origin and its `/discord/callback` redirect. Put `{"origin":"https://harbor.example.org","client_id":"YOUR_NUMERIC_ID"}` in `%LOCALAPPDATA%\Game Harbor Host\discord.json` with your own values. On the same machine proxy that origin to `127.0.0.1:8799`, preserve Host and set X-Forwarded-Proto to https. Keep the dashboard private. Restart home sharing. No client secret is needed.

## Backups

Open **World tools → Backups** to see each world's last good save and its copies. Restore one as a new world, keep it forever, or save it to a different disk and bring it back later. Restoring never changes the original world.

Game Harbor copies a world when its server starts or stops. By default it keeps the six newest good saves of each world, plus any you keep forever and any you made by hand. For a local Project Zomboid or Palworld world, open its backups and choose **Change limit** to keep 6, 12 or 24 automatic copies. Lowering the limit removes older automatic copies at the next backup cleanup. Minecraft, Project Zomboid and Palworld copies made before this version are never cleaned up. Copies on another drive leave out Harbor's passwords and invitations. A game's own save files can still contain player names, and a Project Zomboid save includes its player accounts, so keep that drive private.

Prism singleplayer worlds appear here too. Close Prism and Minecraft before choosing **Back up now** or starting a new session with **Play on this PC**. Playing through Game Harbor makes a copy before launch, then copies changed saves after Minecraft exits if Game Harbor is still running and Prism recorded the play time. The Prism panel shows the date of a Minecraft crash report from the latest recorded session. To restore a copy, set up the original Prism instance first and give the new save folder a different name. Minecraft may still display the original world name.

After a restore or drive import, **Play restored world** requests that exact save folder through Prism. Check the folder and title before playing. If your game lacks singleplayer Quick Play, use **Launch normally** and choose the world in Minecraft. The shortcut lasts until the next backup operation or restart.

When joining a Minecraft invitation, optionally enter a Java player name already signed in to Prism on this PC. Leave it blank to use Prism’s default. A launch request does not confirm you joined the server.

## Files and removal

The installer puts the application under `%LOCALAPPDATA%\Game Harbor Host\program` and creates a per-user **Game Harbor** Start menu shortcut. Your network preferences are in `settings.json`. Each new server gets a `world-…` directory. The existing Host Preview 1 world stays in `minecraft-1.21.4` and appears as **My preview world**. Back up these folders while the app is closed.

To uninstall a recognized installation, save and stop all servers, close Game Harbor and run the Preview 27 setup file again. Choose **Uninstall** and review the confirmation. Verified program versions and their shortcut are removed. Worlds, settings, backups, downloads and sign-ins stay on this PC. Check any remaining files, firewall rules and router rules separately. To reinstall the bundled version, choose **Update or repair**.

## Build and test

The build script in this folder also builds the Windows helper from ../client. Use a signed WebView2 bootstrapper. Run go test ./... and go vet ./... with the setup payload prepared. Set GH_UI_TEST=1 for the WebView2 dashboard smoke test.

### Game Night connection checks

Turn on home sharing, then open the displayed address on a second device before sending a private invitation. The address by itself contains no invitation token. If it times out, check the selected network, guest Wi-Fi isolation and Windows Firewall permissions for the current Game Harbor executable on your private network. Different builds can have different paths. Use Friends & chat for internet play.

Choose **Review firewall** beside a running LAN server or Game Night. Check the program paths, ports and home subnet before allowing changes. Windows may request administrator approval. Game Harbor proposes inbound rules only for the current Private network address and home subnet. Rules persist until you remove them from the Game Harbor group in Windows Firewall with Advanced Security. It leaves existing blocks alone. No router forwarding is needed for this home network check.

### Local mod details and download retries

When Prism has no verified record, **Identify installed files** reads supported Fabric, Quilt, Forge, NeoForge and legacy metadata inside the JAR. Search by name, ID, version or loader. These labels come from the file and do not verify its publisher. Online provider checks still require your approval.

When adding or updating mods in a copy, Game Harbor can reuse complete downloads after verifying the approved checksums again. The local cache keeps up to 256 files and 512 MiB. Manual downloads still require the author’s download page.

### Your Prism library

Open Prism instances and search by profile name, loader or Minecraft version. Star a profile to keep it in Favourites on this PC. Recent shows up to ten profiles using Prism’s recorded launch times. Play checks the selected profile again and asks before opening Prism. If a profile disappears, its star stays until you choose to forget missing favourites.

### Installing client modpacks

Open **World tools → Prism instances → Find & install modpacks**. Pick Modrinth, CurseForge, FTB, Technic or ATLauncher and search by pack name. For a local import, save a Modrinth MRPACK, CurseForge ZIP or Prism instance ZIP in Downloads and choose **Local archive → Scan Downloads**.

Choose **Show releases**, select a version, then choose **Review files**. Review can download archives to inspect them. Read any warnings, choose optional files and save any required manual downloads under the listed filenames in Downloads. Close Prism and Minecraft before choosing **Install new instance**. Harbor checks the reviewed release again and creates a separate profile. Choose **Play** to launch through Prism. Install only trusted packs because mods and scripts can run code.

CurseForge metadata needs an approved API key in Mod sources. FTB also uses that key for CurseForge files when available. Technic automatic installs support official Solder packages. Public ATLauncher releases use standard loaders and exclude custom launch actions. Some packs still require a provider launcher. **Import packs & open Prism tools** remains available for other imports. Personal Prism ZIPs carry ordinary mod JARs, pack ZIPs and game options. They omit worlds, accounts, private mod settings and launch commands.

The installer handles client packs with up to 4,096 files and 2 GiB total, with a 256 MiB limit per download or local archive. Keep 1 GiB free beyond the reviewed size. Server setup is separate.

### Hosting Tekkit 2 or Hexxit II

Choose **Continue as guest** for local setup or sign in for online invitations. Use Tekkit 2 1.2.6 or Hexxit II 1.6.1 for paired setup. Review the pack and server settings before installing. Harbor prepares separate client and server files from the publisher. A matching, unchanged Harbor client can be reused. Minecraft Java sign-in in Prism is still required to play.

After startup, use a friend invitation or check the public guest address before copying a Discord link. Only share the link with intended players. The page explains which release to install and how to copy the address into Minecraft. Close guest access when finished.
