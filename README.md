# Game Harbor

Host and join game servers with friends. Game Harbor is a standalone tool for hosting on your own PC. Downloads are public and require no GitHub account.

## Preview 28 · In testing

Preview 28 adds automatic custom-pack setup through friend and Discord invitations, guided manual downloads, selected client settings, update carryover, an Account page and verified Quilt hosting.

**Join game** shows invitations from friends. Open an invite to accept it and review the game or pack. For accepted Minecraft relays, **Check players** requests a live count. For a private Tekkit 2 or Hexxit II link, choose **Paste invite link**. Review the pack, then use the server address in Minecraft. Keep the link private.

**Bring a saved world** · In World tools → Backups, back up a Prism world and choose **Copy to server**. Match the Minecraft version and any required mods before starting the new server. Keep your original backup.

This combined test build adds Minecraft server health, setup and recovery tools, invitation troubleshooting, mod dependency checks, server timers, Prism comparison and a getting-started guide. See the [1.0 rollout checklist](docs/rollout.md) for coverage and limitations. Preview 25 added health history, optional release checks on opening the dashboard, Linux recovery, invitation player status, optional pack copying, backup limits, guided mod isolation and saved-server search. See the [Prism comparison](docs/prism-comparison.md) and [integration progress](docs/prism-integration-progress.md).

## Download Game Harbor · Preview 28 · In testing

Use the same preview on both gaming PCs. This is a test release. A full game between two separate households still needs confirmation. [Release notes and checksums](https://github.com/chasefkss-creator/game-harbor/releases/tag/windows-host-v0.1.0-preview.28) · [Previous Preview 27](https://github.com/chasefkss-creator/game-harbor/releases/tag/windows-host-v0.1.0-preview.27)

Choose a game under the lighthouse or open a saved server. For Minecraft, use **Find a modpack** and search by name. Game Harbor sets the Minecraft version from the pack. Search covers all versions and loaders by default. Some results are available only as files for a separate launcher.

### [Download Game Harbor for Windows (x64)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.28/Game-Harbor-Lighthouse-Setup-x64.exe)

Run **Game-Harbor-Lighthouse-Setup-x64.exe** on Windows 10 or 11. Choose your trusted home network or **Skip for now**, then click **Install Game Harbor**. The installer opens the lighthouse dashboard and adds Game Harbor to Start. Setup installs Microsoft WebView2 if needed. The installer uses a self-signed boof.dev test certificate. Windows may show an unknown publisher warning. If Windows displays a SmartScreen warning, check the download source and compare the SHA-256 checksum with the release before deciding whether to install.

- **Minecraft Java** — create a world, choose a pack and add players. Game Harbor chooses an available port. When the server says **Running**, use **Copy address** for players on your home network.
- **Valheim, Project Zomboid and Palworld** — install and launch dedicated server tools through Steam.
- **Terraria** — use a dedicated server or open the game through Steam and select **Host & Play**.

**First start** · Windows and Linux x64 can prepare the Java runtime for supported Minecraft servers. You need internet access on first setup. For interrupted client downloads, choose **Install & join** again to recheck completed files and resume. Allow up to 2 GiB of extra space during installation.

**Play across homes** · In **Friends & chat**, choose **Create online account**. If you see **Home network only**, choose **Play across homes** first. Enter your Minecraft Java name for restricted worlds. Keep your recovery code private. Choose **Create a one-use friend code** and send it privately to your friend. They enter it during signup and you appear in each other’s friends list. Each code expires in 24 hours or when replaced. If you both already have accounts, add each other by username.

Start your server and use **Invite** next to your friend. On Linux, approve their Minecraft name in advance for a restricted world. Keep both apps open. The relay connects your PCs without router changes. Each accepted invitation shows whether it is connected. A copied home address works only on the host’s network. Valheim uses Crossplay. If a friend can’t join, choose **Connection help → Test my connection** in **Friends & chat**.

The limited public preview uses the Toronto service, separate from any private community. The operator can read messages and relayed game traffic. Signup is limited to 5 accounts per source address and 100 total per rolling day, with 250 accounts overall. The service supports 8 active relay pairs overall and up to 4 per account. Each account can receive 20 GiB of game traffic per UTC month. Of the shared 200 GiB monthly outbound allowance, the last 10 GiB is reserved for non-game traffic. The service may refuse new connections when full. Use a private community code instead if you already have one.

Windows joined Iron’s Magic hosted on Linux, and Linux joined Magic and rituals hosted on Windows, using the Toronto relay. Both PCs shared a home internet connection. An additional process on the Toronto relay VPS read the Windows server’s Minecraft status. Full gameplay from two households remains untested. This Windows preview includes Pack Helper. The host can prepare Java automatically. The guest must sign in to Prism Launcher with a Minecraft account.

[Windows setup and supported packs](windows/README.md) · [Connection help](docs/windows-host.md)

### [Download Game Harbor for Linux (.zip)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.28/Game-Harbor-Lighthouse-Preview-28-linux-x64.zip)

Extract the ZIP and run `Install Game Harbor.sh`. [Pack Helper for Linux](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.28/Game-Harbor-Pack-Helper-linux-amd64) is optional. Windows includes Pack Helper.

**Optional Linux diagnostics** · [Game Harbor Troubleshooter](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.28/Game-Harbor-Troubleshooter-linux.tar.gz) compares Steam and Faugus launches with a time you confirmed the game worked. Extract it and run `install.sh`. [Setup and privacy](troubleshooter/README.md).

### Earlier improvements in Preview 18

- Open **World tools → Prism instances** to review your profiles, see recent crash notices and back up singleplayer saves. Restore a backup into its own save folder.
- In **Mods**, identify installed files and review available updates. For supported Fabric profiles, make an updated copy with enabled mods, mod settings and game options.
- Use [guest connections](docs/guest-connections.md) and [Minecraft sharing](docs/minecraft-sharing.md) to choose how friends join. Game Night links work on a trusted home network. Use Friends & chat invitations for internet play.

### Also available

- In **Friends & chat**, open **Connection help → Test my connection**. The result tells you whether you can reach Game Harbor. Your friend still needs a running server.
- In Minecraft mod settings, select **Check a Prism profile** to inspect a profile or compare it with a local .mrpack. In a reviewed invitation choose **Compare my mods**. The check reads your files without changing them.
- In Valheim mod settings, select **Check my Gale profile** and choose an exported profile to compare package versions and enabled mods.

### [Game Harbor for Android · Companion Preview 3](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.13/Game-Harbor-Android-Preview-3.apk)

Use the Android companion for friends, chat, invitations and saved server addresses. Open the guest controls your host shared in your browser. Use the gaming PC for hosting, mod installation and accepting relay invitations. [Phone setup and limitations](android/README.md).

## Join with a modpack

For a supported Minecraft pack, open **Friends & chat → Invitations** on your gaming PC. Choose **Accept & check pack** to check the exact Modrinth release. Review the publisher’s pack, version, size and any skipped extras. Choose **Install & join** only if you trust it. The mods run with your permissions. Sign in to [Prism Launcher](https://prismlauncher.org/download/) first and leave Game Harbor open. A matching Game Harbor profile can be reused. Otherwise, the app creates a separate profile and checks each file. Your existing profiles remain intact.

Supported packs include published Fabric releases in the catalog and Fabulously Optimized 15.0.0. These two additional releases set up their own Minecraft mod loader.

- [Magic and rituals](https://modrinth.com/modpack/magic-n-dungeons/version/rQYtNAVI) · The archive calls itself Magic n’ Dungeons. It uses Minecraft 1.20.1 and Forge 47.2.17. Game Harbor excludes the Fabric-only Friends & Foes file and its dependent village add-on from both computers.
- [Iron’s Magic 1.0.1](https://modrinth.com/modpack/irons-magic/version/Mp1gCapq) · Minecraft 1.21.1 with NeoForge 21.1.90.

For first-time Forge setup on Linux x64, close Prism, including its tray icon, before selecting **Install & join**. On systems with zlib-ng, Game Harbor uses a verified compression library for the installer. If Prism was open, quit it and retry **Play in Prism**.

Other Forge and NeoForge releases remain file downloads. The server uses default settings and omits client-only files. The player profile includes verified supported client settings. Both players should use Preview 27. Custom packs, old saves that lack a release reference, local file imports, manually added mods and packs requiring unsupported files still need manual setup. You can use **Play in Prism** to choose an existing matching profile. A Minecraft version alone cannot guarantee that mods match.

Older Fabric versions can generate files that Game Harbor cannot verify for reuse. In that case another installation may create a full second profile. Settings, screenshots and saves remain in the original.

## Linux host features

- Minecraft Java (vanilla, Fabric and two reviewed Forge and NeoForge releases), Valheim, Project Zomboid and Palworld servers
- Invitations, approvals and Game Night planning
- Friends, optional profiles and Open Door for saved Minecraft Java worlds on the home network
- Safe Copy trials for saved Minecraft Java worlds
- Private World Story timelines with local session summaries and moderated photos
- A Backups page for every world: restore one as a new copy, keep a save forever, or save it to another drive and bring it back
- Mods come straight from Modrinth, CurseForge or the Steam Workshop. Game Harbor never hosts or re-uploads mod files, credits each author with a link, and sends you to the official page when an author does not allow third-party downloads. CurseForge needs your own approved API key; none is included.

Online signup contacts the public Game Harbor endpoint only when selected. No private registration codes or credentials are included.

- [Install and host](portable/README.md)
- [Open Door and accounts](portable/README.md#let-a-friend-start-a-saved-world)
- [Optional Discord sign-in](portable/Discord%20sign-in.md)
- [World Story, screenshots and privacy](portable/README.md#world-story)
- [Connect with friends](portable/Connection%20guide.md)
- [Set up a player](client/README.md)
- [Windows desktop app](windows/README.md)

## Development

For Windows, see [Build and test](windows/README.md#build-and-test). For Linux, use Python 3.11 or later and Go 1.25 or later. The release tool builds the Linux Friends & chat client from the windows module. Use GO_BIN for a custom Go executable or HARBOR_LINUX_CLIENT for an existing x64 build. After reviewing a change to the explicit runtime file list, refresh the integrity manifest. The release tool extracts and tests the exact host archive in an isolated home directory. Browser tests use Firefox. The Go helper is a separate module with no external Go dependencies.

    python3 -B tools/release.py --refresh-manifest
    python3 -B tools/release.py
    python3 -B -m unittest discover -s tools
    cd client
    go test ./...
    go vet ./...

The generated archives in dist are unsigned. Review release rights, provider terms and the test gates before any public distribution. Keep settings, personal pack files, screenshots of real profiles, API credentials, private handoffs and application materials out of public artifacts.

## Licence

[MIT](LICENSE). Game Harbor is not affiliated with Mojang, Microsoft, Valve, CurseForge, Modrinth or any game publisher.
