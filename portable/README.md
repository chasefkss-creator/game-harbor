# Game Harbor

Host a game on your Linux PC. Use the dashboard in a browser on a trusted home network. For friends elsewhere, use Friends & chat in Game Harbor and a compatible copy of the game.

## Lighthouse Preview 28 · In testing · Linux x64

**Account** lets you change your avatar, Minecraft name and online visibility, hide chat previews for this session, unblock players, link or sign out devices, and replace your recovery code. Save the new code privately. Your Minecraft name is for friends to see. You still sign in to Minecraft through Prism.

**Custom mod invitations** work when both gaming PCs and the community service support Preview 28. With the server running, choose **Friends & chat → Invite → Check server mods**. Approve the Modrinth hash lookup, review the counts and choose **Invite to Minecraft**. Your friend chooses **Join game → View invite → Accept & check pack**, reviews the mods and chooses **Install & join**. Prism needs a signed-in Minecraft account. Only install mods you trust. The community stores client checksums, sizes, any manual CurseForge release identifiers and any display switches you explicitly include. Full configuration files, saves and mod binaries stay on your PC. Share unsupported packs separately. The client supports selected Fabric, Forge, NeoForge and Quilt releases. Game Harbor’s server controls support a smaller set and cannot start Quilt servers. To include client mods, choose **Use my working client profile** and review the additions. On an updated service you can also select the displayed Sodium or Mod Menu switches. Review the values before sending.

On a service with guest mod setup, choose **Create address with mod setup** for a one-time Minecraft address. Anyone with the link can see the shared mods and selected switches. Guests can choose **Open Game Harbor** in the browser or paste the full link in **Join game**, then select **Check required mods**. Review the files and settings before installation. If a CurseForge release requires a manual download, save it from the project page and choose **Find in Downloads** to verify it. Older links and address-only shares still require manual setup.

When a friend or guest pack changes, choose an earlier setup you recognize to compare the mods. Select resource ZIPs, shader ZIPs or custom memory limits to copy into the new profile. These choices stay on this PC. The original remains intact.

**Join game** shows invitations from friends. Open an invite to accept it and review the game or pack. For accepted Minecraft relays, **Check players** requests a live count. For a private Tekkit 2 or Hexxit II link, choose **Paste invite link**. Review the pack, then use the server address in Minecraft. Keep the link private.

**Bring a saved world** · In World tools → Backups, back up a Prism world and choose **Copy to server**. Match the Minecraft version and any required mods before starting the new server. Keep your original backup.

**Preview 28 test build** · On the Servers page, expand the getting-started guide for shortcuts to invitations, Prism and backups. Check public builds on GitHub by channel. The check runs on request or, if enabled, when the dashboard opens. It looks for a platform download and checksum list. Verify your download before running it. A public build can be older than this development build.

**Minecraft Java** · The host can see uptime, processor use, memory and free disk space where supported. A full CPU core is 100%. Low disk space and recent tick delays can trigger warnings. If startup fails, look for a suggested fix before retrying.

**Prism** · Open the profile comparison to check enabled mods between two local instances. Check unmatched files manually. When reviewing a Fabric mod installation or update, inspect required dependencies, version restrictions and declared conflicts. Compatibility depends on the metadata available for each mod.

**Prism instances → Crash Detective** checks local evidence for the selected instance. For the clearest result, choose **Watch next launch** before playing once. After closing Minecraft, choose **Check watched run**. Stop the watch before starting another. Without a watch, a missing launch time can leave up to seven days of old evidence in scope. A clean exit alone cannot confirm gameplay.

Crash Detective can flag a damaged archive, a locked save, invalid Java arguments, configuration errors or a registry failure. Use the suggested buttons to inspect memory, mods, shaders or resource packs. Review changes before saving. Keep the original world closed while testing changes to mods or data packs.

After reaching gameplay, choose **These settings worked** to save a local comparison. Check changes to Minecraft, loader, instance Java and memory settings, and enabled mod file metadata. Global settings and actual mod contents may differ. **Forget comparison** removes this reference. **Set up a test copy** opens the existing copy controls for review. Saves and personal settings stay with the original.

For a repeatable crash, open **Isolate a mod**. Make a disposable copy, then select the original again in Harbor. In Prism Launcher, change only the copy and avoid opening saved worlds. Reproduce the crash before testing. Exclude required libraries from the checklist and report each result to narrow down the enabled files. A different error can mean a missing dependency. Start over and keep that dependency enabled. Refreshing or switching profiles clears the guide.

The summary uses fixed labels and advice. Preview it before copying it into a support request. Harbor does not upload logs or automatically repair instances.

For a supported Modrinth invitation, Harbor checks a previous profile against the reviewed files. **Repair & join** builds a separate profile and leaves the old one intact. **Resume & join** rechecks saved downloads. If an individual transfer breaks, Harbor requests the remaining bytes when possible and checks the complete file. Cancelling discards any incomplete file.

If your connection drops, Harbor retries temporary relay failures while a friend invitation is active. You may need to rejoin from the game. If public sharing stops, start sharing again and send the current address.

In **Backups → Copies on another drive**, choose **Check copy** before migrating. Harbor checks the recorded file sizes and checksums and reads the Minecraft server settings. **Bring back** checks again and creates a separate world. Keep the original until you have loaded the new world and checked your progress.

Under **Backups**, choose **Verify copy** on a local Prism world backup. New copies have a checksum. Copies without one get a basic readability check. A match cannot guarantee the world will load.

Type `network` in the host terminal to see which local game ports are listening. This leaves firewall rules alone. Test connectivity from another device.

Choose **Minecraft → Find a modpack** and search by name across Minecraft versions and loaders. Select a supported pack and choose **Download and add to Game settings**. The pack chooses its Minecraft version. For unsupported releases, **Download file only** saves the verified archive to Downloads/Game Harbor. For previously saved Game Harbor archives, use **Review download** to check a supported release and add it to Game settings.

**First start** · Windows and Linux x64 can prepare the Java runtime for supported Minecraft servers. You need internet access on first setup. For interrupted client downloads, choose **Install & join** again to recheck completed files and resume. Allow up to 2 GiB of extra space during installation.

**Play across homes** · In **Friends & chat**, choose **Create online account**. If you see **Home network only**, choose **Play across homes** first. Enter your Minecraft Java name for restricted worlds. Keep your recovery code private. Choose **Create a one-use friend code** and send it privately to your friend. They enter it during signup and you appear in each other’s friends list. Each code expires in 24 hours or when replaced. If you both already have accounts, add each other by username.

Start your server and use **Invite** next to your friend. On Linux, approve their Minecraft name in advance for a restricted world. Keep both apps open. The relay connects your PCs without router changes. Each accepted invitation shows whether it is connected. A copied home address works only on the host’s network. Valheim uses Crossplay. If a friend can’t join, choose **Connection help → Test my connection** in **Friends & chat**.

The limited public preview uses the Toronto service, separate from any private community. The operator can read messages and relayed game traffic. Signup is limited to 5 accounts per source address and 100 total per rolling day, with 250 accounts overall. The service allows eight active relay pairs with up to four per account. Each account can receive up to 20 GiB of relay game data monthly, subject to a shared 200 GiB UTC monthly outbound allowance. The last 10 GiB is reserved for non-game traffic. The service may refuse new connections when full. Use a private community code instead if you already have one.

For a supported Minecraft pack, open **Friends & chat → Invitations** on your gaming PC. Choose **Accept & check pack** to check the exact client release. The host checks the server’s mod files against the managed release before offering automatic setup. This works for supported Modrinth releases and two paired Technic packs, Tekkit 2 1.2.6 and Hexxit II 1.6.1. Only the release reference travels with the invitation. The guest gets the client pack from its publisher. If server mods have changed or the pack is unknown, check with the host before joining. Review the publisher’s pack, version, size and any skipped extras. Choose **Install & join** only if you trust it. The mods run with your permissions. Sign in to [Prism Launcher](https://prismlauncher.org/download/) first and leave Game Harbor open. A matching Game Harbor profile can be reused. Otherwise, the app creates a separate profile and checks each file. Your existing profiles remain intact.

Supported packs include published Fabric releases in the catalog and Fabulously Optimized 15.0.0. These two additional releases set up their own Minecraft mod loader.

- [Magic and rituals](https://modrinth.com/modpack/magic-n-dungeons/version/rQYtNAVI) · The archive calls itself Magic n’ Dungeons. It uses Minecraft 1.20.1 and Forge 47.2.17. Game Harbor excludes the Fabric-only Friends & Foes file and its dependent village add-on from both computers.
- [Iron’s Magic 1.0.1](https://modrinth.com/modpack/irons-magic/version/Mp1gCapq) · Minecraft 1.21.1 with NeoForge 21.1.90.

For first-time Forge setup on Linux x64, close Prism, including its tray icon, before selecting **Install & join**. On systems with zlib-ng, Game Harbor uses a verified compression library for the installer. If Prism was open, quit it and retry **Play in Prism**.

Other Forge and NeoForge releases remain file downloads. The server uses default settings and omits client-only files. The player profile includes verified supported client settings. Both players should use Preview 27. Custom packs, old saves that lack a release reference, local file imports, manually added mods and packs requiring unsupported files still need manual setup. You can use **Play in Prism** to choose an existing matching profile. A Minecraft version alone cannot guarantee that mods match.

This preview includes Terraria dedicated hosting, Minecraft server controls, and alternate game ports when the usual ones are busy. An explicitly configured external forward still needs its original port. Home invitations, Game Night, Open Door and shared photos remain separate from the online community. No router changes are made. Keep compatible game versions and mods on both devices.

## Start here

1. On the Linux PC that will host games, extract the entire ZIP. Open the extracted **Game-Harbor-Setup** folder.
2. Right-click **Install Game Harbor.sh** and choose **Run as a Program**. If your file manager opens a text editor, right-click the folder, choose **Open Terminal Here** and run `sh "Install Game Harbor.sh"`. Use your regular desktop account. Opening **setup.html** by itself shows a demo.
3. Give the PC a short name people will recognize. Choose your home Wi-Fi or Ethernet. If you see two choices, use the one connected to the same router as your friends. Leave public or shared Wi-Fi off. Review the folder and click **Install Game Harbor**.
4. Open **Game Harbor** in your applications menu. Keep the terminal open. Its private owner link expires after two minutes. Press Enter in that terminal to open the host dashboard again. Keep this link to yourself.
5. Choose **World tools → Invite a friend** and enter a name. Use **Copy for Discord** to prepare a private message. Send it to one person. The link works once for 15 minutes on the same home network. Your friend chooses **Accept invite**, then **Play as guest** or **Save account**. Either option lets them request a game or RSVP.

If you don't see an app shortcut, run `"$HOME/.local/share/game-harbor/Game Harbor"` in a terminal. Run **Game Harbor Setup** again to choose a different home network. This installer never changes your router, firewall or operating system packages and never starts a game by itself.

## Let a friend start a saved world

Open Door is for Minecraft Java worlds saved by the host on the home network. The host PC must be awake with Game Harbor running. Your browser can be closed. Guests still need their own game, compatible mods and Minecraft login.

1. Start a Minecraft world on the host PC. Save and stop it normally. Go to **Friends → Open Door**. Use **Name world** to give the save a name everyone recognizes.
2. Have your friend choose **Save account** in Friends. Check that the invite reached the right person. Beside their name choose **Manage → Trust friend**.
3. Choose **Choose players** on the world and allow that friend. They can favourite that world and press **Start world**. Once it is ready, they can copy the address into Minecraft Java's Multiplayer screen under **Direct Connection**.
4. To schedule a session, plan a Game Night on the main screen. Choose **Invite** next to a paired friend in Friends to flag that event on their Harbor screen. They still choose their RSVP. A Game Night invite gives no standing permissions.

The friend can start the shared save with its existing settings. They cannot replace a running world, manage players, change the pack or operate the console. **Edit access** removes permission for one world. **Remove trust** clears all their starts. These controls govern Harbor. Existing connections, known game addresses and the game's own player list are separate.

Open Door waits 20 minutes after a successful launch, then saves and stops after 10 minutes of confirmed inactivity. A manual stop or the host's own game timer can still end the session. On the next Open Door start, friends continue the latest clean shared save. **Resume world** from Requests creates a separate copy. If sharing is paused, inspect the last good save, resume a copy, check it in game, then save, stop and share that copy.

## Account choices

- **Play as guest** skips account creation. **Save account** keeps your preferences on this host. No email or password is required. Home invitations and sessions use private-network HTTP. Use a network and browser you trust. Keep invitation links private.
- Under **Your account**, choose whether to share online status with other saved profiles here. It starts hidden. The host can see who is paired and can remove access. Sign out on shared computers.
- **Switch devices** moves a saved profile to another browser on the same home network. Open the private link on the new device, then enter the six digits from the old one within two minutes. Keep the code separate. The previous browser signs out.
- After signing out, use a linked Discord account or ask the host to choose **Invite again**. A new invitation restores the reserved profile name and worlds, resets trust and disconnects Discord. The host can approve individual worlds again.
- **Delete account** removes your profile, Discord link, preferences and permissions. You remain a guest. **Revoke access** also ends the guest pairing. Saved worlds, historical game records and the reserved player name stay on the host.
- **Discord sign-in** is optional and starts disabled. Copying an invitation into Discord works without it. The [Discord guide](Discord%20sign-in.md) covers setup for hosts who already manage HTTPS.

## World Story

Open **World tools → World Story** on the dashboard, or pick a world in **Friends → Open Door**. This version covers host-owned Minecraft Java worlds on the home network. The story lives on your Linux host. Friends can use a browser on a phone, Windows or Linux.

1. **Revisit a session.** The first card appears once the server is ready. Refresh after saving and stopping to see time hosted, observed players and milestones. Open **Player details** to see in-game names as the host. Older saves can have notes right away. Session tracking starts with this version.
2. **Add a memory.** Write a note, choose a PNG or JPEG screenshot, or do both. Zoom in to crop out private chat, names or coordinates. Review the actual picture before saving. The browser prepares a smaller copy and the host removes image metadata. Harbor leaves the original file alone and never takes screenshots automatically.
3. **Check who can see it.** The story and host memories start private. Use **Sharing → Preview as friend**. To enable sharing, first give at least one trusted player Open Door access to that world. Current and future trusted players with that grant can see past and future session summaries, selected milestone titles and the memories you share. Observed game names stay on the host. The author's Harbor name accompanies a shared memory.
4. **Review submissions.** A friend can send a note or photo for review. Only the host and author see it until the host approves it. Open **Review** to approve or delete. Authors can delete their own memories while they have access.
5. **Change access.** Turn off sharing or remove a player's Open Door grant to block future reads, including image links. Removing a grant also removes that player's pending submissions on that world. Removing the last grant closes sharing. Turning it back on restores earlier shared memories. Approved memories and their attribution remain until deleted, even after an account is removed. Harbor cannot recall copies people saved.

Open Door sessions stay together through a rename or a new permission grant. Manual **Resume world** starts a new, private story. The host can follow **Earlier story** to the source. A standalone game save contains no timeline. For a full backup, stop the games and Harbor and preserve the complete data folder.

**How to read the numbers.** Time hosted runs from ready through a confirmed shutdown. The local summary reads a bounded portion of the current Minecraft server output for recognized joins, departures and advancements. A player name here describes a game character. Harbor makes no match to account names or RSVPs. It never copies the chat or raw console into the story. Modded or localized output, long logs, crashes and missing events can leave gaps. A missing end contributes no time to totals.

**Limits.** Each world holds up to 300 memories. A friend can have eight new submissions awaiting review per world. Captions allow up to 400 characters. Choose screenshots up to 16 MiB. Harbor stores a cleaned PNG up to 1,280 pixels per side. All worlds share 512 MiB of photo space. If space is low, save a text note instead.

## Backups

Open **World tools → Backups**. Each world shows its last good save, how much space its copies use and a warning if the last session ended unexpectedly.

- **Restore as a new copy** makes a new world from that save. The original stays as it is.
- **Keep forever** protects a save from clean-up. Each world can have up to ten. Valheim, Project Zomboid and Palworld default to six good saves and six copies made before a start or after a crash. For a local Project Zomboid or Palworld world, open its backups and choose **Change limit** to keep 6, 12 or 24 copies per group. Lowering the limit removes older automatic copies at the next backup cleanup. Terraria keeps six and three. Copies you make by hand and Minecraft sessions are always kept.
- **Save to another drive** writes the world into a **Game Harbor Backups** folder on a different disk. It leaves out Harbor's passwords and invitations. A game's own save files can still contain player names, and a Project Zomboid save includes its player accounts, so keep that drive private. Use **Check my drives**, then **Bring back**, to make a new world from it. Harbor checks every file first and refuses a damaged copy.

A copy made on Linux comes back on Linux, and one made on Windows comes back on Windows. World Story photos and notes are not part of these copies.

Prism singleplayer worlds appear here too. Close Prism and Minecraft before choosing **Back up now** or starting a new session with **Play on this PC**. Playing through Game Harbor makes a copy before launch, then copies changed saves after Minecraft exits if Game Harbor is still running and Prism recorded the play time. The Prism panel shows the date of a Minecraft crash report from the latest recorded session. To restore a copy, set up the original Prism instance first and give the new save folder a different name. Minecraft may still display the original world name.

To host a singleplayer save, close the game and Prism, open **World tools → Backups**, expand the Prism world and choose **Back up now**. On the new backup choose **Copy to server**. Game Harbor reads the Minecraft release from the save and lists matching server choices. Choose Vanilla only for worlds that work without gameplay mods. For a modded save, select an existing server with the same pack. Version matching alone cannot verify mod compatibility. A missing mod may remove blocks. The server copy starts with default settings and stays stopped until you choose it in **Servers**. Review access before starting. Singleplayer inventory may differ on a server. The original save, server worlds and backups stay intact.

After a restore or drive import, **Play restored world** requests that exact save folder through Prism. Check the folder and title before playing. If your game lacks singleplayer Quick Play, use **Launch normally** and choose the world in Minecraft. The shortcut lasts until the next backup operation or restart.

When joining a Minecraft invitation, optionally enter a Java player name already signed in to Prism on this PC. Leave it blank to use Prism’s default. A launch request does not confirm you joined the server.

## Safe Copy

Open **Safe Copy** from the host shortcuts. Select a saved Minecraft Java world and keep its original pack or choose a prepared pack for the same Minecraft version. **Compare mods** counts added and removed server files when the original manifest is available. **Start trial** stages a separate world copy and shows the local address when ready. Join from Minecraft on the host PC. Save and stop the trial there, or let its one-hour timer end it.

Trials use the same Minecraft server slot as normal sessions. Keep the slot free and schedule trials around Game Night. Recent trials show startup time when a server reaches Ready. Treat that as a startup check. Performance depends on what happens after you join. Results and copies stay on the host. To play the original again, resume its save from Harbor. Trial progress stays separate.

## Pick a game

- **Minecraft Java** — On Linux x64, Game Harbor can prepare its own verified copy of Java 17, 21 or 25 if a compatible runtime is missing. Keep the PC online for the first setup. In **Set up Minecraft**, read the official EULA and continue only if you accept. Harbor checks the server download before saving it. **Java versions** lists supported stable releases. **Play now** needs a relay and approved player names. Scheduled games require a paired friend to confirm ten minutes ahead. A scheduled plain world may replace an empty plain world after a fresh player check and backup. Modded sessions and Play now need a free server.
- **Minecraft Bedrock** — Open **Bedrock** for setup help and a copyable invitation to an existing Bedrock Dedicated Server. Start that server separately. Java mods, the Java player list and Pack Helper apply only to Java Edition.
- **Valheim** — Install the Linux Valheim Dedicated Server tool using Steam. For friends away, select **Crossplay** to get a join code. Send the password separately.
- **Project Zomboid and Palworld** — Install SteamCMD from your distribution or put a complete executable SteamCMD installation at `~/Steam/steamcmd.sh`. Choose the game and use its install button to fetch that game’s server. Choose **Online** for friends in other homes. Game Harbor generates a fresh server password on each start. Send it privately, separately from the invitation. Home games have no password and cannot use the built-in online relay.

For **Project Zomboid** or **Palworld** running on this Linux host, the owner can open **Your worlds → Save and stop timer**. Choose 15, 30, 60 or 120 minutes from now and confirm. Check the stop time after the server responds. You can replace the timer or choose **Cancel timer** to keep playing until you stop the server. The saved profile stays unchanged. Warn players yourself before the normal shutdown begins. Palworld may wait up to 65 seconds for an autosave.

The dashboard, invitations and chat are for the trusted home network. If TCP 8798 is already in use, the host tries TCP 8808 on the same interface. Use the address and port in the invitation. An away friend uses the game’s own connection screen. Open **Connection help** and select the game for instructions. See [Connection guide](Connection%20guide.md). Setting an address only tells Harbor what to copy into an invite. It does not buy a relay or open a port.

## Find and add mods

Open **Manage mods → Add mods** and pick Modrinth or CurseForge. Select an installed Fabric instance first. Review the exact release, required downloads and author pages, then give the copy a new name. Harbor checks files before creating a separate profile. This preserves the original. The copy includes the selected version and enabled mods. Configuration changes, worlds and disabled files stay with the original. Verify that any libraries reused across providers meet the author's requirements. Files added directly from Downloads need a manual dependency check.

**Manage mods → Mod sources** is the only place to enter an approved CurseForge developer key on the Linux host. It is optional. The setting is a plain-text file restricted to your Linux account. Other programs running as you may read it. Startup environment credentials take precedence. Reopen Pack Helper after a change. Do not distribute a key or put it in an invitation. Without a key or if the creator requires direct downloads, open the official CurseForge page, save the matching Fabric file, and choose it in Harbor from Downloads. Modrinth public search and Steam item lookup work without a key.

For **Project Zomboid**, open **Steam Workshop mods** under server settings and paste a public Steam item or collection link. Click **Review**, check Build 42 compatibility, map folders, required items and order, then add the selected IDs to the draft. Descriptions may be incomplete. You can correct the entries manually. The server uses the list on launch. Harbor does not subscribe your Steam account or change an active game.

## Play with the same mods

Open **World tools → Prism instances** on the host PC. Select an instance to see its version, loader and play history. **Play on this PC** starts it through Prism Launcher, which handles sign-in. Only launch instances you trust.

Close Prism and Minecraft before editing. **Resource packs** and **Shaders** let you hide or show ZIP files up to 256 MiB. Harbor backs up the file before changing its name. Select packs in Minecraft to use them. **Worlds** shows local save folders and **Screenshots** previews PNGs up to 12 MiB. Both are read-only and stay on this PC.

**Manage mods** opens the same page. On Linux, use native Prism Launcher. Adding mods and sharing custom packs require Fabric. **Java modpacks** finds published Modrinth releases, including the original version behind an installed profile. A published client-only pack gets a matching plain server. Supported releases include 1.20.1, 1.20.5, 1.20.6, 1.21.x and 26.x.

For a supported published pack, start the server and choose **Friends & chat → Invite to Minecraft**. On their gaming PC, friends sign in to Prism Launcher, open **Invitations → Accept & check pack** in Game Harbor, review the release and choose **Install & join** if they trust it. A copied address or Discord message alone uses manual setup.

**Mods → Check for updates** looks for newer releases that fit the instance’s Minecraft version and loader, for enabled mods only. It sends their file hashes to Modrinth, and CurseForge project IDs if you saved a key. Betas are offered only for mods you already run as betas, and are never ticked for you. If an update requires one particular beta of another mod, the review labels it. Mods locked in Prism are left alone. Harbor makes no copy if an update would need to change a locked mod or clearly breaks a version rule that a mod declares. For supported Fabric, Forge, NeoForge and Quilt instances, **Review** lists each replaced and newly required file before **Make updated copy** builds a separate instance. The original stays as it is. The copy gets your enabled mods, the mod settings in `config` and your game options in `options.txt`. You can include visible resource and shader ZIPs separately, up to 256 MiB each and 512 files or 1 GiB per folder, whichever comes first. Choose **Copy custom memory limits** to keep an active Prism memory override. Leave it unchecked to use Prism defaults. Worlds, unpacked packs and turned-off mods stay in the original. Settings files can hold private details, such as server addresses or a mod’s access key; they stay on this PC. Links and very large settings files are left behind and counted. Mixed loaders and unsupported metadata can prevent a copy. CurseForge checks require your approved API key. Test the copy before moving any worlds.

### Share a custom pack manually

1. Select the profile. Review which mods run on players’ PCs, on the server, or on both. Use **Make a copy** before experimenting. It copies the game version, enabled mods and their index entries. Worlds, options and accounts stay in the original profile. Close Prism and Minecraft before changing mods or memory. Harbor backs up each edited file. **Play on this PC** hands the selected instance to native Prism for sign-in and game launch.
2. **Make a friend pack** exports enabled mods as a small .mrpack file listing download references and checksums. This works offline. **Prepare server & friend pack** also stages required mods separately and may download a Fabric launcher. Neither button starts a server. Review the result before choosing home or online play.
3. Download the file, copy the Discord message and attach the file to the same private message. The code can be reused by every invited friend. It identifies a pack and grants no access to your PC. Custom releases use a GH2 code plus the matching file. For a published release shared manually, a GH1 code is enough.
4. Friends on Windows or Linux x64 open the separate **Game Harbor Pack Helper** preview, paste the message, and select the attachment if asked. Some files need separate downloads from the mod author. The helper checks a local copy against the file size and SHA-512. Only import mods you trust. Review the file list and confirm a new instance in Prism. Prism downloads the listed mods. If all mods run on the server, use the matching Minecraft version directly.
5. Launch the instance and join using the game address. When the host changes the pack, get a fresh export and repeat the import. Existing profiles are left intact. An invitation cannot silently update another PC. A published pack’s extra config files can affect compatibility. The custom export covers mods, game version and Fabric loader only. Test new worlds before relying on a pack.

Game Harbor is independent and has no affiliation with Mojang, Microsoft, Prism Launcher or the mod platforms.

## Requirements and maintenance

- Use a Linux desktop with systemd user services, Python 3.11 or newer at `/usr/bin/python3`, iproute2, a supported physical Ethernet or Wi-Fi interface and a private IPv4 network. Check the game’s own storage and memory needs. Optional non-default Minecraft releases use bubblewrap and the matching JDK.
- Keep the dashboard open for scheduling. Worlds run separately and can continue after you close it, except Terraria, which is saved and stopped when Game Harbor or its terminal closes. Save and stop them in Game Harbor first, close the host with Ctrl+C, then run a new installer to update. Your settings and worlds stay in `~/.local/share/game-harbor/`. Old release folders are retained for recovery.
- If your IP address, network or gateway changes, open **Game Harbor Setup** and select the trusted network again. The detector can’t distinguish two networks with identical settings. Only use networks you trust. Home browser traffic uses HTTP.
- If setup shows no networks, reconnect your home cable or Wi-Fi and refresh. Virtual adapters, many VM cards, VPN tunnels, overlapping networks and public IPv4 addresses are excluded. This version has no Windows host installer. A Windows guest can use the invitation directly.
- Keep sessions, settings and downloaded game files private. Back up the entire data folder before uninstalling. Once games and the dashboard have stopped, remove the two Game Harbor menu entries and move the installation folder to a safe archive. Do not remove unrelated games or Steam installations.

## Local verification

From the extracted folder run `PYTHONPATH=runtime python3 -B -m unittest discover -s tests -v`. Tests use synthetic network information, temporary homes and loopback listeners. The source bundle contains no game server binaries, player accounts, configured real networks or pre-paired devices. The included checksum list detects accidental changes and does not authenticate the publisher.

### Home firewall review

With your server running, type `firewall` in the Game Harbor terminal. Check the home network, game and port. Type `check` if UFW asks to inspect the current rules, then `allow` only for the rules you want. The terminal prints the removal commands. UFW rules persist. Firewalld rules expire after four hours. If you use a different firewall, review the displayed ports manually. No guest or browser can approve a firewall change.

### Local mod details and download retries

When Prism has no verified record, **Identify installed files** reads supported Fabric, Quilt, Forge, NeoForge and legacy metadata inside the JAR. Search by name, ID, version or loader. These labels come from the file and do not verify its publisher. Online provider checks still require your approval.

When adding or updating mods in a copy, Game Harbor can reuse complete downloads after verifying the approved checksums again. The local cache keeps up to 256 files and 512 MiB. Manual downloads still require the author’s download page.

### Your Prism library

Open Prism instances and search by profile name, loader or Minecraft version. Star a profile to keep it in Favourites on this PC. Recent shows up to ten profiles using Prism’s recorded launch times. Play checks the selected profile again and asks before opening Prism. If a profile disappears, its star stays until you choose to forget missing favourites.

When switching to a saved version, Setup checks local file hashes. These checks detect damage and do not authenticate the publisher. Setup blocks switching to older versions with a fixed six-copy limit if a Palworld or Project Zomboid world uses a larger or unreadable limit. Keep separate backups before changing versions. Reopen Setup from the latest download to switch again.

### Installing client modpacks

Open **World tools → Prism instances → Find & install modpacks**. Pick Modrinth, CurseForge, FTB, Technic or ATLauncher and search by pack name. For a local import, save a Modrinth MRPACK, CurseForge ZIP or Prism instance ZIP in Downloads and choose **Local archive → Scan Downloads**.

Choose **Show releases**, select a version, then choose **Review files**. Review can download archives to inspect them. Read any warnings, choose optional files and save any required manual downloads under the listed filenames in Downloads. Close Prism and Minecraft before choosing **Install new instance**. Harbor checks the reviewed release again and creates a separate profile. Choose **Play** to launch through Prism. Install only trusted packs because mods and scripts can run code.

CurseForge metadata needs an approved API key in Mod sources. FTB also uses that key for CurseForge files when available. Technic automatic installs support official Solder packages. Public ATLauncher releases use standard loaders and exclude custom launch actions. Some packs still require a provider launcher. **Import packs & open Prism tools** remains available for other imports. Personal Prism ZIPs carry ordinary mod JARs, pack ZIPs and game options. They omit worlds, accounts, private mod settings and launch commands.

The installer handles client packs with up to 4,096 files and 2 GiB total, with a 256 MiB limit per download or local archive. Keep 1 GiB free beyond the reviewed size. Server setup is separate.

### Hosting Tekkit 2 or Hexxit II

Choose **Continue as guest** for local setup or sign in for online invitations. Use Tekkit 2 1.2.6 or Hexxit II 1.6.1 for paired setup. Review the pack and server settings before installing. Harbor prepares separate client and server files from the publisher. A matching, unchanged Harbor client can be reused. Minecraft Java sign-in in Prism is still required to play.

After startup, use a friend invitation or check the public guest address before copying a Discord link. Only share the link with intended players. The page explains which release to install and how to copy the address into Minecraft. Close guest access when finished.
