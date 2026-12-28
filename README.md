# Game Harbor

Host and join game servers with friends without the technical setup. Game Harbor runs on a Linux PC at home and gives friends one page to join from. A small Pack Helper for Windows and Linux gets each player the right Minecraft mods.

**[Download the Linux installer](https://github.com/chasefkss-creator/game-harbor/releases)** · unzip it and run `Install Game Harbor.sh`.

**Status: early alpha.** Free, non-commercial, no ads, no accounts. It has been tested on one home network so far. Expect rough edges.

- Minecraft Java (vanilla and Fabric modpacks), Valheim, Project Zomboid and Palworld servers
- Invitations, approvals and Game Night planning
- World backups you can restore
- Mods come straight from Modrinth, CurseForge or the Steam Workshop. Game Harbor never hosts or re-uploads mod files, credits each author with a link, and sends you to the official page when an author does not allow third-party downloads. CurseForge needs your own approved API key; none is included.

Nothing in this tree enables remote access on its own. No account or key is supplied.

- [Install and host](portable/README.md)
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
