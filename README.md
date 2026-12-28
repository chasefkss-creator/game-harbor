# Game Harbor

Host and join game servers with friends. Game Harbor is a standalone tool for hosting on your own PC. Downloads are public and require no GitHub account.

## Download Game Harbor

**On Windows, use the Host Preview to run a Minecraft server.** It includes the setup wizard. The older **Setup Wizard Preview** only saves settings.

| Your PC | Download |
| --- | --- |
| **Windows x64** | **[Download Windows Host Preview (.exe)](https://github.com/chasefkss-creator/game-harbor/releases/download/windows-host-v0.1.0-preview.1/Game-Harbor-Host-Preview-windows-x64.exe)** · Start here to set up and run a Minecraft Java server. [Setup and requirements](https://github.com/chasefkss-creator/game-harbor/releases/tag/windows-host-v0.1.0-preview.1). |
| **Linux** | **[Download the Linux setup wizard](https://github.com/chasefkss-creator/game-harbor/releases/download/v0.4.0-alpha.1/Game-Harbor-0.4.0-alpha.1-linux.zip)** · Extract the ZIP and run `Install Game Harbor.sh`. |

The Windows x64 preview is unsigned and currently hosts vanilla Minecraft Java 1.21.4 on a home network. Native Windows playtesting is pending. Optional player helpers for Windows and Linux are listed on the [Linux alpha release page](https://github.com/chasefkss-creator/game-harbor/releases/tag/v0.4.0-alpha.1).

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
- [Windows host work](docs/windows-host.md)

## Development

From this folder, use Python 3.11 or later. After reviewing a change to the explicit runtime file list, refresh the integrity manifest. The release tool extracts and tests the exact host archive in an isolated home directory. Browser tests use Firefox. The Go helper is a separate module with no external Go dependencies.

    python3 -B tools/release.py --refresh-manifest
    python3 -B tools/release.py
    python3 -B -m unittest discover -s tools
    cd client
    go test ./...
    go vet ./...

The generated archives in dist are unsigned. Review release rights, provider terms and the test gates before any public distribution. Keep settings, personal pack files, screenshots of real profiles, API credentials, private handoffs and application materials out of public artifacts.

## Licence

[MIT](LICENSE). Game Harbor is not affiliated with Mojang, Microsoft, Valve, CurseForge, Modrinth or any game publisher.
