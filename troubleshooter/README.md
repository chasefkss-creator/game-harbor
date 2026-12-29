# Game Harbor Troubleshooter for Linux

Compare a failed launch with a time the same game worked. The helper runs separately. You can leave it out and keep playing, hosting and joining normally.

## Start

Use a Linux desktop with Python 3.11 or newer, xdg-utils and a local browser. Extract the folder first. Run **install.sh** to add **Game Harbor Troubleshooter** to the applications menu, or run **launch** directly from the folder. If your file manager opens a script as text, open a terminal in that folder and use `sh install.sh` or `sh launch`.

1. Choose an installed Steam or Faugus game. Select **Start check** before starting the game. If you already saw a problem, repeat the attempt with a check running.
2. Leave the tab open and launch the game in your usual launcher. Return to this tab and choose **I could play** or **It failed**. You decide whether the game actually worked.
3. Run another check before your next attempt. If a previous working run was saved, the helper compares its details with the latest check. An error label is a clue. Changes in build, runner, recognized flags and plugin fingerprints may be unrelated to the failure.
4. **Settings** controls log access and lets you delete all history. You can also delete a single game's history from its report. **Close** stops the local listener.

## What it reads

- Steam installed-game manifests and recognized launch flags under common native, Flatpak and Snap locations. Additional library paths come from libraryfolders.vdf. If multiple users have different options, the helper leaves those options unknown.
- Current Faugus games.json in the native or Flatpak location, supported options, and exact tool version when available. The included Faugus notice accompanies the independent adapter.
- The helper can recognize a version in a new Proton log header. A prefix version can be left behind by an older run and does not establish which runner launched. An unresolved moving alias appears as unknown.
- Valheim's local Steam BepInEx plugin DLLs get a combined content fingerprint. Profiles managed elsewhere and unsupported titles may show unknown. No mods are loaded.
- Only bounded samples of the chosen game's available logs. Steam uses the default steam-APPID.log and gzip location and, for native Valheim, the Unity player logs. Faugus uses title-specific logs. Repeated and appended logs are checked against a starting snapshot. Oversized compressed logs are skipped. If logging is disabled or a launcher uses another location, evidence may be missing.

## Privacy and limits

The tool does not start games, change prefixes, install runtimes or make repairs. It needs no account, network connection or background daemon. It opens a private page on the local loopback address. A temporary, owner-only HTML file passes the session key to your browser and is removed as soon as the browser connects. Use **Close** when finished. The listener exits after four minutes without a browser heartbeat. A suspended tab may require reopening the tool.

The helper stores settings and up to 20 observations per title under `~/.local/state/game-harbor-troubleshooter`. This includes the most recent working comparison even after 20 or more failures. Reports omit log text, commands and paths. The optional launcher and desktop shortcut are installed under `~/.local/share/game-harbor-troubleshooter` and `~/.local/share/applications/game-harbor-troubleshooter.desktop`. Uninstall by removing these two installed items after closing the helper. Delete history in Settings first if you no longer need it.

## Local integration and checks

- `./launch --protocol` returns 1 on standard output for this protocol version.
- `./launch --request '{"v":1,"gameId":"steam:892970"}'` opens the local page with Valheim selected if discovered. Pass the JSON as one argument. The optional launchId is validated as an opaque label and does not identify a log or provide instructions.
- `./launch --check '{"v":1,"gameId":"steam:892970"}'` prints a one-time metadata check without the browser or history writes. Exit 2 means incompatible input, 3 means unavailable title.
- From the source directory, run `python3 -B -m unittest -v`. Test fixtures live in disposable home directories. The headless UI test needs Firefox. The tests simulate launcher events and user feedback, so proving real gameplay still needs a player.
