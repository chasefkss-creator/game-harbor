# Game Harbor

Host and join game servers with friends. Game Harbor is a standalone tool for hosting on your own PC. Downloads are public and require no GitHub account.

## Download Game Harbor

Choose a game under the lighthouse or open a saved server. For Minecraft, use **Find a modpack** and search by name. Game Harbor sets the Minecraft version from the pack. Search covers all versions and loaders by default. Some results are available only as files for a separate launcher.

### [Download Game Harbor for Windows (x64)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.12/Game-Harbor-Lighthouse-Setup-x64.exe)

Run **Game-Harbor-Lighthouse-Setup-x64.exe** on Windows 10 or 11. Choose your trusted home network and click **Install Game Harbor**. The installer opens the lighthouse dashboard and adds Game Harbor to Start. Setup installs Microsoft WebView2 if needed.

- **Minecraft Java** — create a world, choose a pack and add players. Game Harbor chooses an available port. When the server says **Running**, use **Copy address** for players on your home network.
- **Valheim, Project Zomboid and Palworld** — install and launch dedicated server tools through Steam.
- **Terraria** — use a dedicated server or open the game through Steam and select **Host & Play**.

**Play together** · Open Friends & chat, register different usernames with the same private community code, and accept each other's friend requests. Start a server and choose Invite. To play across homes use a community reachable by both players. Valheim uses Crossplay. Keep both apps open. Use matching game versions and client mods. Only use a trusted community as its operator can read messages and relay traffic.

Minecraft Java 26.3 players joined in both directions through an internet relay in testing. Both PCs used the same home internet connection. Other games and separate households still need live tests. This unsigned Windows preview includes Pack Helper. Minecraft requires Java.

[Windows setup and supported packs](windows/README.md) · [Connection help](docs/windows-host.md)

### [Download Game Harbor for Linux (.zip)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.12/Game-Harbor-Lighthouse-Preview-12-linux-x64.zip)

Extract the ZIP and run `Install Game Harbor.sh`. [Pack Helper for Linux](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.12/Game-Harbor-Pack-Helper-linux-amd64) is optional. Windows includes Pack Helper.

### [Game Harbor for Android · Companion Preview 2](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.12/Game-Harbor-Android-Preview-2.apk)

Use the Android companion for friends, chat, invitations and saved server addresses. Open the guest controls your host shared in your browser. Use the gaming PC for hosting, mod installation and accepting relay invitations. [Phone setup and limitations](android/README.md).

## Join with a modpack

For a supported Minecraft pack, open **Friends & chat → Invitations** on your gaming PC. Choose **Accept & check pack** to check the exact Modrinth release. Review the publisher’s pack, version, size and any skipped extras. Choose **Install & join** only if you trust it. The mods run with your permissions. Sign in to [Prism Launcher](https://prismlauncher.org/download/) first and leave Game Harbor open. A matching Game Harbor profile can be reused. Otherwise, the app creates a separate profile and checks each file. Your existing profiles remain intact.

Both players need Preview 12 for automatic setup. It works with supported published Modrinth Fabric packs selected in the catalog and the Fabulously Optimized 15.0.0 preset. Custom packs, old saves that lack a release reference, local file imports, manually added mods and packs requiring unsupported files still need manual setup. You can use **Play in Prism** to choose an existing matching profile. A Minecraft version alone cannot guarantee that mods match.

Older Fabric versions can generate files that Game Harbor cannot verify for reuse. In that case another installation may create a full second profile. Settings, screenshots and saves remain in the original.

## Linux host features

- Minecraft Java (vanilla and Fabric modpacks), Valheim, Project Zomboid and Palworld servers
- Invitations, approvals and Game Night planning
- Friends, optional profiles and Open Door for saved Minecraft Java worlds on the home network
- Safe Copy trials for saved Minecraft Java worlds
- Private World Story timelines with local session summaries and moderated photos
- World backups you can restore
- Mods come straight from Modrinth, CurseForge or the Steam Workshop. Game Harbor never hosts or re-uploads mod files, credits each author with a link, and sends you to the official page when an author does not allow third-party downloads. CurseForge needs your own approved API key; none is included.

Nothing in this tree enables remote access on its own. No account or key is supplied.

- [Install and host](portable/README.md)
- [Open Door and accounts](portable/README.md#let-a-friend-start-a-saved-world)
- [Optional Discord sign-in](portable/Discord%20sign-in.md)
- [World Story, screenshots and privacy](portable/README.md#world-story)
- [Connect with friends](portable/Connection%20guide.md)
- [Set up a player](client/README.md)
- [Windows desktop app](windows/README.md)

## Development

For Windows, see [Build and test](windows/README.md#build-and-test). For Linux, use Python 3.11 or later. After reviewing a change to the explicit runtime file list, refresh the integrity manifest. The release tool extracts and tests the exact host archive in an isolated home directory. Browser tests use Firefox. The Go helper is a separate module with no external Go dependencies.

    python3 -B tools/release.py --refresh-manifest
    python3 -B tools/release.py
    python3 -B -m unittest discover -s tools
    cd client
    go test ./...
    go vet ./...

The generated archives in dist are unsigned. Review release rights, provider terms and the test gates before any public distribution. Keep settings, personal pack files, screenshots of real profiles, API credentials, private handoffs and application materials out of public artifacts.

## Licence

[MIT](LICENSE). Game Harbor is not affiliated with Mojang, Microsoft, Valve, CurseForge, Modrinth or any game publisher.
