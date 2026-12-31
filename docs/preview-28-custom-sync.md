# Preview 28 custom mod sync

## Invite a friend

Use Preview 28 on both gaming PCs and a community service that supports custom invitations. Start a supported Fabric server, Forge 47.x on 1.20.1 or NeoForge 21.1.x on 1.21.1. In **Friends & chat**, choose **Invite** beside a friend, then **Check server mods**. Confirm the Modrinth hash lookup. Review the client and server-only counts, choose **Invite to Minecraft**, and confirm the person and pack. On a restricted server, check the approved Java names too.

On the receiving gaming PC, open **Join game → View invite → Accept & check pack**. Review the client mod list, download size, and publisher information on Modrinth if needed. Choose **Install & join** only if you trust the host and mods. Sign in to Minecraft in Prism when prompted. A previous matching installation offers **Verify & join**. A mismatch offers a separate repair that preserves the original profile. Interrupted downloads can reuse verified files.

Choose **Invite without mod setup** for a manual invitation. Older services and plain guest addresses require manual setup.

## Include client-only mods

Choose **Use my working client profile**, select a local Prism installation with the same game and loader versions, and choose **Compare with server**. Confirm the additional lookup. Review each addition. Dependencies can be preselected. Unrelated personal mods are off by default. Resolve any conflicts before sharing. The host can start over before sending. Scripts, worlds and full configuration files stay on the host.

If your profile has CurseForge-only mods, save an approved CurseForge key in **Mod sources** and choose **Compare with CurseForge too** in the profile picker. This works even when every server mod comes from Modrinth. Confirm the lookup to send CurseForge fingerprints for files Modrinth didn’t recognize in either folder and the matching project IDs. Only exact, compatible releases appear as choices. Select the additions you want, then choose **Review invitation**. Each player downloads the selected CurseForge files by hand. Unidentified personal files stay out of the pack. An unidentified server file blocks sharing.

### Include client display settings

On a service that supports this feature, **Optional client settings** appears when the working profile has supported switches for [Sodium](https://modrinth.com/mod/sodium) or [Mod Menu](https://modrinth.com/mod/modmenu). Review the values shown under each filename and tick only the settings you want to share. Also select the corresponding mod if it is a client-only addition. No settings are selected by default.

Game Harbor reads only the matching `config/sodium-options.json` and `config/modmenu.json` files, up to 64 KiB each. It sends only the displayed on/off switches for rendering and menu display. Unknown fields, paths, addresses, credentials, and free text stay local. The recipient checks the matching Modrinth project and sees the same switches before installation. A new profile gets a small JSON file with those values. Existing matching profiles retain edits. Each invitation keeps the values you approved. Editing them during play leaves the connection open. Review and send a new invitation to share different values. Both players and the service need the updated build for this option.

## Mods that players must download themselves

Some CurseForge authors only allow downloads from their project page. With a CurseForge key saved in Mod sources, choose **Check with CurseForge too** after a failed server check. If every remaining file is an exact CurseForge release, **Share with manual downloads** repeats the checks and lists those files for approval. Unknown files still block sharing. A pack can have up to 50 manual files, and every mod in it can be one. CurseForge does not say which side needs a mod, so all of them go to players. The service needs an update first. Packs with only manual files also need the updated app on both PCs.

Choose **Add mods from my client profile first** to include client-only mods and display settings in the same pack. Modrinth releases work as described above. Exact CurseForge releases in that profile are also offered, and each player downloads them by hand. Nothing is selected for you unless another shared mod needs it. Sodium and Mod Menu settings need the Modrinth release of that mod.

On Linux, Friends & chat asks the dashboard for the key over a private connection each time it needs it. Saving or removing the key applies at once. The key is not passed as an option or environment variable, and Prism and Minecraft never receive that connection.

On the receiving PC, choose **Open project page** beside each file and save it. **Find in Downloads** looks for that exact size and SHA-512 in your Downloads folder, or you can enter the full path. Game Harbor never downloads these files. **Install & join** appears once every file matches, and asks you to confirm them. Game Harbor caches verified files locally so you can close the app and continue later. A later manual setup can clean up unused cache files older than 24 hours. Installed profiles stay intact.

A matching checksum shows that the file is the one the host approved. It does not show who published it. With a saved CurseForge key, **Check these with CurseForge** also compares the files with the publisher’s record. Without it, the confirmation says that this PC has not checked the publisher.

## Discord guests

On the updated Toronto service, open Guest access and check the server mods before creating a one-time address with mod setup. Wait for the connection test, then copy the Discord link. Anyone with that link can inspect the client mod list and included display switches until the share ends. Share privately. Use an approved player list for restricted servers.

On the guest PC, open the private link in your browser and choose **Open Game Harbor**. Check the Minecraft version and address, then choose **Review invite**. If nothing opens, choose **Copy invite link** and paste it into **Join game → Paste invite link**. For a link with mod setup, choose **Check required mods** and review the files and settings before choosing **Install & join**. Guests still need Minecraft Java and a Prism sign-in. Stop sharing to revoke the link. Files already installed remain local.

Preview 28 Setup registers the `gameharbor` protocol for your Windows account or Linux apps menu. Only exact v1, v2 and v3 links for boof.life/play are accepted. Opening an invitation never installs files or joins the server. On Linux keep the terminal open while reviewing the invitation. If you remove the menu shortcuts, use the paste option until you run Setup again.

Service operators must update the community service and boof.life/play page before distributing v3 links. The service keeps only a digest of the guest token in memory alongside the live share. Restarting with GAME_HARBOR_GUEST_MODS=off disables new setup links. No change is needed for v1 and v2 links.

## What is shared

The host sends enabled JAR hashes to Modrinth after confirming. An optional CurseForge check sends fingerprints of unrecognized files and matching project IDs to CurseForge with the host’s saved key. The community receives client file checksums, sizes and any explicitly selected display switches only when the host sends the reviewed invitation or creates a guest setup link. It retains that list with the invitation and makes it available to the accepting device. Manual downloads also include the CurseForge project ID, file ID and project slug. The recipient independently checks Modrinth metadata. A separate publisher check for manual files is optional and requires a CurseForge key. Host paths, other settings, JARs, access tokens and saves stay local. A local receipt lets the host recheck existing invitations after a restart without contacting Modrinth.

Game Harbor includes optional client mods from the host and excludes server-only mods. It cannot infer client-only additions absent from the server or guarantee compatibility with custom settings. Restart the server after changing mods, then check again and send a new invitation. A detected inventory change invalidates the previous invitation.

## Try a local scan

Run from the windows directory on Linux or Windows with Go installed. Use a stable copy of the server’s mods directory. Scanning reads files without loading the mods.

```sh
go run ./cmd/syncpack -mods /path/to/server/mods
```

## Build a pack

Replace the example Minecraft and Fabric versions with the exact server versions. The command trusts these supplied versions. Choose a new output filename.

```sh
go run ./cmd/syncpack -mods /path/to/server/mods -minecraft 1.21.1 -fabric 0.16.14 -check-modrinth -out friends.mrpack
```

Use one of these flags instead of `-fabric` for another loader. Every mod must list that exact loader on Modrinth. A Fabric-only release does not count for Quilt.

| Flag | Minecraft versions |
| --- | --- |
| `-fabric 0.16.14` | 1.20.1 through 1.20.6, 1.21.x and 26.x |
| `-quilt 0.27.1` | 1.20.1 through 1.20.6 and 1.21.x |
| `-forge 47.2.17` | 1.20.1 |
| `-neoforge 21.1.90` | 1.20.6 and 1.21.x, using the NeoForge line named after that version |

Pack Helper and the friend setup accept every combination above. Game Harbor’s own server hosting is narrower. It starts Fabric on 1.20.5 and later, Forge 47.2.17 and NeoForge 21.1.90. It also hosts the verified Quilt pair Minecraft 1.21.1 with Quilt Loader 0.27.1. Other Quilt versions can be prepared from an existing server with this command. Friends and guests need this version, and the community service needs an update.

Quilt writes a cache when Minecraft starts. Game Harbor cannot match it to published files, so a profile with generated Quilt caches is rebuilt separately using verified mod files. The existing profile and its cache are left intact, including when the game may still be running. Quilt creates a fresh cache on launch.

The online option sends SHA-512 hashes of enabled mods, including server-only mods, to Modrinth and looks up matching project IDs. The export contains provider download references and checksums. It excludes local filenames, JAR contents, settings, accounts and worlds. Use the resulting GH2 code with the matching file in Pack Helper. Only install mods from publishers you trust.

### Check mods that are not on Modrinth

After a failed server check, **Check individual files** lists unresolved mods. With a saved key you can also choose **Check with CurseForge too**. The command below gives the same report outside the app.

Use `-report` to list the result for every enabled mod without creating a pack. A failed export prints the same list. Add `-check-curseforge` to look up files missing from Modrinth with your own approved CurseForge API key. Set the key in the `GAME_HARBOR_CURSEFORGE_KEY` environment variable. Never pass it as an option.

```sh
go run ./cmd/syncpack -mods /path/to/server/mods -minecraft 1.21.1 -check-modrinth -check-curseforge -report
```

This sends CurseForge only the fingerprints of files Modrinth did not recognize, then the IDs of matching projects. A match requires the published size and SHA-1. Matches are marked **manual required**, with the official project page and the exact size and SHA-512 to check. Game Harbor does not download them, even if the author permits distribution. This command does not add them to a pack. Any manual, unknown or conflicting file blocks its export. The command exits with an error until every file is verified or server-only.

The scanner accepts 1–500 active top-level JARs up to 256 MiB each and 1,536 MiB total. Choose exactly one loader flag for export. Use -quilt, -forge or -neoforge instead of -fabric for the supported versions above. Reports default to Fabric. The builder includes both required and optional client mods for parity and omits projects marked unsupported on the client. Missing or conflicting required releases, unrecognized files, ambiguous matches, unsupported download paths and changes detected during lookup stop the export. Provider metadata cannot establish complete runtime compatibility or discover all client-only mods.

## Return after a pack change

Ask for a fresh invitation. The review can compare the new list with up to three previous setups. Friend suggestions come from the same community, recipient and inviter. A host can run multiple servers. Guest links carry no host identity, so only choose an earlier guest setup you recognize. Check the additions, removals and updates before choosing **Update & join**. Declining to compare does not alter the new list.

After choosing a previous setup, use **Copy from this setup** to bring its resource packs, shader packs or custom memory limits into the new profile. Each choice starts off. Check compatibility before enabling visual packs in Minecraft. This step leaves saves, launcher commands and private configuration files in the original profile. The same three options are available when making an updated copy in the Prism library.

The app copies only visible top-level ZIPs with supported names, up to 256 MiB each and up to 512 files or 1 GiB per folder. It skips links and unpacked folders. It rechecks files during copying and cancels if a selected file changes. Only active memory overrides in the Prism editor’s range are offered, with a minimum of at least 256 MiB and a maximum of 1024–16384 MiB. These local choices never travel through the invitation.

The app keeps the last 12 verified custom installs in a local file called `custom-installs.json`. It records profile IDs, versions, approved file identities and installation times. It does not store link tokens. Previously installed profiles need a successful verification and join through this version to enter the history. A changed pack creates a separate profile unless that exact pack already exists. Previously approved files can be reused across profiles only after verifying the size and both checksums again. The download estimate can change if local files change.

## Validation record, 30 December 2026

A temporary build of the community service ran on Toronto with isolated storage and loopback listeners. SSH carried the test connections from Linux to the VPS. The production service, public DNS path, public firewall ports and landing page were outside this test.

1. Started a local Minecraft Java 1.21.1 server with Fabric Loader 0.16.14, Fabric API and Lithium. Compared its status to the answer routed through the staged Minecraft relay.
2. Registered a temporary host, approved the live Modrinth check and issued a guest setup link. An unsigned-in guest installed both public mods into a temporary Prism folder. A launcher stub recorded the expected server address. Stopping sharing ended the guest link.
3. Stopped the server, removed Lithium, restarted and issued a different link. The same guest's review showed one removed file and one reusable file. Installation created a second profile with one mod, retained the original two files, and passed the new address to the stub.
4. Shut down the test world and staging service and removed the temporary VPS data. Verified that the existing Toronto services were active.

The packaged Linux tests, browser checks, Go race tests and focused Windows tests under Wine cover additional cases. The changed-pack fixture checks download counts, local edits and revocation. No live CurseForge key, native Windows gameplay, multiplayer login, two-player interaction or independent household connection was exercised in this run. Dbox's paired Orca endpoint was unavailable. The next live check should use a fresh native Windows install and a Linux client, reverse the host roles and confirm actual player entry on the server.


## Additional checks for links, settings and loaders

Windows and Linux OS link handlers were tested for cold starts, running apps, malformed links, replayed handoffs and an older tab trying to control a newer guest review. The landing page offers a review action. Receiving a link alone starts no download. Windows native registry and handoff checks ran under Wine.

A disposable Minecraft 1.21.1 server with Quilt 0.27.1 and a Quilt test mod booted using Java 21 and the verified library list. It answered the console and saved all dimensions during a graceful stop. Multiplayer sign-in was outside this check.

The settings regressions use local TLS friend and guest shares. Editing an approved display setting while playing preserves the original shared values and running invitation. Editing a shared mod still requires a fresh scan. Manual download tests cover an entirely CurseForge pack, mixed providers, selected client additions, interrupted/repeated verification and a concurrent setup's files. Previously downloaded manual files remain available for 24 hours and are verified again before use.

The TLS tests also cover a Modrinth-only server with a selected CurseForge client addition and Sodium display settings. They use simulated provider responses. Cross-provider metadata cannot establish every runtime conflict. Test a new pack before inviting players.
