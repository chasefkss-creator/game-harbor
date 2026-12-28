# Game Harbor

Host a game from your Linux PC and invite people from their own browsers. This is a local preview for testing on a trusted home network. Friends on Windows, phones and other computers need a browser to join Harbor and a compatible copy of the game to play.

## Start here

1. On the Linux PC that will host games, extract the entire ZIP. Open the extracted **Game-Harbor-Setup** folder.
2. Right-click **Install Game Harbor.sh** and choose **Run as a Program**. If your file manager opens a text editor, right-click the folder, choose **Open Terminal Here** and run `sh "Install Game Harbor.sh"`. Use your regular desktop account. Opening **setup.html** by itself shows a demo.
3. Give the PC a short name people will recognize. Choose your home Wi-Fi or Ethernet. If you see two choices, use the one connected to the same router as your friends. Leave public or shared Wi-Fi off. Review the folder and click **Install Game Harbor**.
4. Open **Game Harbor** in your applications menu. Keep the terminal open. Its private owner link expires after two minutes. Press Enter in that terminal to open the host dashboard again. Keep this link to yourself.
5. Choose **Invite a friend**, enter their name, then send that link privately. It works once, for 15 minutes. Your friend connects to the same home network, opens the link in a browser and chooses **Accept invite**. They can browse games, request a server or RSVP. Use **Approvals** to review requests. Use **Invite a friend** again to remove access or invite a returning guest.

If you don't see an app shortcut, run `"$HOME/.local/share/game-harbor/Game Harbor"` in a terminal. Run **Game Harbor Setup** again to choose a different home network. This installer never changes your router, firewall or operating system packages and never starts a game by itself.

## Pick a game

- **Minecraft Java** — Use OpenJDK 21 or Temurin 21 for setup. Install Java 27 as well for 26.x. In **Set up Minecraft**, read the official EULA and continue only if you accept. Harbor checks the server download before saving it. **Java versions** lists supported stable releases. **Play now** needs a relay and approved player names. Scheduled games require a paired friend to confirm ten minutes ahead. A scheduled plain world may replace an empty plain world after a fresh player check and backup. Modded sessions and Play now need a free server.
- **Minecraft Bedrock** — Open **Bedrock** for setup help and a copyable invitation to an existing Bedrock Dedicated Server. Start that server separately. Java mods, the Java player list and Pack Helper apply only to Java Edition.
- **Valheim** — Install the Linux Valheim Dedicated Server tool using Steam. For friends away, select **Crossplay** to get a join code. Send the password separately.
- **Project Zomboid and Palworld** — Install SteamCMD from your distribution or put a complete executable SteamCMD installation at `~/Steam/steamcmd.sh`. Choose the game and use its install button to fetch that game’s server. Use a password for online play.

The standard dashboard, invitations and chat are for the trusted home network. An away friend uses the game’s own connection screen. Open **Connection help** and select the game for instructions. See [Connection guide](Connection%20guide.md). Setting an address only tells Harbor what to copy into an invite. It does not buy a relay or open a port.

## Find and add mods

Open **My mods → Add mods** and pick Modrinth or CurseForge. Select an installed Fabric instance first. Review the exact release, required downloads and author pages, then give the copy a new name. Harbor checks files before creating a separate profile. This preserves the original. The copy includes the selected version and enabled mods. Configuration changes, worlds and disabled files stay with the original. Verify that any libraries reused across providers meet the author's requirements. Files added directly from Downloads need a manual dependency check.

**My mods → Mod sources** is the only place to enter an approved CurseForge developer key on the Linux host. It is optional. The setting is a plain-text file restricted to your Linux account. Other programs running as you may read it. Startup environment credentials take precedence. Reopen Pack Helper after a change. Do not distribute a key or put it in an invitation. Without a key or if the creator requires direct downloads, open the official CurseForge page, save the matching Fabric file, and choose it in Harbor from Downloads. Modrinth public search and Steam item lookup work without a key.

For **Project Zomboid**, open **Steam Workshop mods** under server settings and paste a public Steam item or collection link. Click **Review**, check Build 42 compatibility, map folders, required items and order, then add the selected IDs to the draft. Descriptions may be incomplete. You can correct the entries manually. The server uses the list on launch. Harbor does not subscribe your Steam account or change an active game.

## Play with the same mods

**My mods** opens Mod workshop. This Linux preview works with native Prism Launcher profiles for Minecraft Java with Fabric. Use it for customized profiles. **Java modpacks** finds published Modrinth releases, including the original version behind an installed profile. A published client-only pack gets a matching plain server. Supported releases include 1.20.5, 1.20.6, 1.21.x and 26.x.

1. Select the profile. Review which mods run on players’ PCs, on the server, or on both. Use **Make a copy** before experimenting. It copies the game version, enabled mods and their index entries. Worlds, options and accounts stay in the original profile. Close Prism and Minecraft before changing mods or memory. Harbor backs up each edited file. **Play on this PC** hands the selected instance to native Prism for sign-in and game launch.
2. **Make a friend pack** exports enabled mods as a small .mrpack file listing download references and checksums. This works offline. **Prepare server & friend pack** also stages required mods separately and may download a Fabric launcher. Neither button starts a server. Review the result before choosing home or online play.
3. Download the file, copy the Discord message and attach the file to the same private message. The code can be reused by every invited friend. It identifies a pack and grants no access to your PC. Published releases use a GH1 code alone. Custom releases use a GH2 code plus the matching file.
4. Friends on Windows or Linux x64 open the separate **Game Harbor Pack Helper** preview, paste the message, and select the attachment if asked. Some files need separate downloads from the mod author. The helper checks a local copy against the file size and SHA-512. Only import mods you trust. Review the file list and confirm a new instance in Prism. Prism downloads the listed mods. If all mods run on the server, use the matching Minecraft version directly.
5. Launch the instance and join using the game address. When the host changes the pack, get a fresh export and repeat the import. Existing profiles are left intact. An invitation cannot silently update another PC. A published pack’s extra config files can affect compatibility. The custom export covers mods, game version and Fabric loader only. Test new worlds before relying on a pack.

Game Harbor is independent and has no affiliation with Mojang, Microsoft, Prism Launcher or the mod platforms.

## Requirements and maintenance

- Use a Linux desktop with systemd user services, Python 3.11 or newer at `/usr/bin/python3`, iproute2, a supported physical Ethernet or Wi-Fi interface and a private IPv4 network. Check the game’s own storage and memory needs. Optional non-default Minecraft releases use bubblewrap and the matching JDK.
- Keep the dashboard open for scheduling. Worlds run separately and can continue after you close it. Save and stop them in Game Harbor first, close the host with Ctrl+C, then run a new installer to update. Your settings and worlds stay in `~/.local/share/game-harbor/`. Old release folders are retained for recovery.
- If your IP address, network or gateway changes, open **Game Harbor Setup** and select the trusted network again. The detector can’t distinguish two networks with identical settings. Only use networks you trust. Home browser traffic uses HTTP.
- If setup shows no networks, reconnect your home cable or Wi-Fi and refresh. Virtual adapters, many VM cards, VPN tunnels, overlapping networks and public IPv4 addresses are excluded. This version has no Windows host installer. A Windows guest can use the invitation directly.
- Keep sessions, settings and downloaded game files private. Back up the entire data folder before uninstalling. Once games and the dashboard have stopped, remove the two Game Harbor menu entries and move the installation folder to a safe archive. Do not remove unrelated games or Steam installations.

## Local verification

From the extracted folder run `PYTHONPATH=runtime python3 -B -m unittest discover -s tests -v`. Tests use synthetic network information, temporary homes and loopback listeners. The source bundle contains no game server binaries, player accounts, configured real networks or pre-paired devices. The included checksum list detects accidental changes and does not authenticate the publisher.
