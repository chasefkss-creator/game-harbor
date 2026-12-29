# Game Harbor Pack Helper · local preview

This optional helper opens a matching Minecraft Java modpack in [Prism Launcher](https://prismlauncher.org/download/) on a Windows or Linux x64 PC.

1. Install Prism Launcher in its normal location and set up your own Minecraft account there.
2. Open Game Harbor Pack Helper. Keep the terminal open. If the browser stays closed, open the local link printed in the terminal. Keep that link private.
3. Paste your host’s invite. For a **GH1** code, choose **Download and check pack**. Only the pack IDs and the archive request go to Modrinth. For **GH2**, save the host’s .mrpack attachment from Discord, select it and click **Check this file**. Custom checks run locally.
4. Review the pack, its release, Minecraft version and mod loader. Only run mods you trust. Choose **Open a new import in Prism** and finish creating a separate instance there.
5. Launch that instance in Prism. Use the server address from your host in Minecraft Multiplayer.

The helper uses a private loopback browser session for one import, expiring after 15 minutes without a request. It never reads game accounts, launches Minecraft, updates existing instances or joins a server. To use a changed release, get a new code and repeat the process. This is a one-time import, without continuous updates.

## Extra files in a custom pack

Harbor checks the full attachment against your GH2 code. It reads the required Minecraft Java and Fabric versions and prepares a fresh import with up to 500 mods from the Modrinth CDN and your own approved files. Server-only mods are excluded.

If a file has no Modrinth download, Harbor shows its name and any CurseForge project and file numbers sent by your host. The following options can be used together.

- **Get files from CurseForge** appears when your PC is configured for it and your host supplied file IDs. Review the names and sizes, then click to check up to ten listed files. Harbor contacts CurseForge only after this click. If a download fails, retry or choose the file yourself.
- **Check selected files** works without a key. If a source hint is available, open the linked CurseForge page. Verify the author and version before downloading. Harbor never fetches these links for you. Select one or more .jar files, then click the button.

Both paths require exact file sizes, SHA-512 matches and Fabric descriptors. Your picks stay on this PC. A mismatch keeps import blocked until you provide the correct file.

Review the Modrinth downloads and local files. The final approval places your verified local mods inside a new import under generated names. Choose a new instance in Prism. Cancel any offer to update an existing one.

A matching code verifies that files agree with the host’s list. It cannot establish whether the host or the mods are trustworthy. Custom packs do not include your host’s settings, private data or existing worlds. The helper does not need access to your launcher’s library. The game must still be launched manually.

## Optional CurseForge setup

Use an authorized [CurseForge API](https://docs.curseforge.com/rest-api/) key for this integration. No key is included. On Linux the helper can use the Game Harbor setting at `~/.config/game-harbor/curseforge.key`, a single line in a regular file you own with permissions `0600`. On either OS, `GAME_HARBOR_CURSEFORGE_KEY` in the helper’s environment takes priority. Keep keys out of invites, screenshots, shared builds and source files.

After you request files, the helper sends the project and file IDs to `api.curseforge.com`. It checks that the exact Minecraft mod and file are available, the project permits distribution and the release lists Fabric and the required Minecraft version. It downloads only from a matching [official download URL](https://blog.curseforge.com/introducing-api-key-authentication-for-curseforge-file-downloads/) on `edge.forgecdn.net/files/`. Only these two HTTPS destinations receive the API key, in a request header. Redirects, missing URLs, restrictions and unrecognized hosts leave manual selection available. Live authenticated downloads still need testing.

## Limits

- Requires native Prism in a standard Windows installation folder or /usr/bin or /usr/local/bin on Linux. Flatpak, portable installs and other launchers may need a manual import.
- For GH1, checks the approved Modrinth project, listed release, primary archive size and SHA-512 against the code and Modrinth, plus the Minecraft and loader versions in the manifest. These checks cannot prove a mod is safe. The helper does not sign or audit any third-party code.
- Alongside Fabric, GH1 supports [Magic and rituals](https://modrinth.com/modpack/DrK7FwQ7/version/rQYtNAVI) on Forge 47.2.17 and [Iron’s Magic](https://modrinth.com/modpack/lO7bEBIc/version/Mp1gCapq) on NeoForge 21.1.90. Both are pinned to their exact published archives. Magic and rituals bundles a Fabric-only Friends & Foes build, so the helper omits it and its CTOV add-on. The helper also skips five configuration backups and a tutorial HTML file. Review the exclusions before importing.
- Builds a fresh import archive containing only validated manifest fields and supported text overrides. Supports Modrinth CDN downloads of mods, resource packs and shader packs. Rejects other hosts, hooks, scripts, unusual paths, unsupported overrides and oversized packs. For unsupported content, use the exact Modrinth page to review the pack yourself. On a mismatch, get a fresh code.
- For published GH1 packs, a mod listed as .jar.disabled keeps that exact destination even when marked required. The helper refuses conflicting enabled and disabled paths. It preserves supported shader settings, resource pack settings and text configuration files in the new import.
- Server-only manifest entries stay out of the client import. Before approval the helper shows how many were excluded. For Fabulously Optimized 15.0.0 (TB8JallB) and 16.1.0-alpha.3 (WeBjFcra), it also lists and omits two Crash Assistant blame-mods.jexl scripts and the embedded ModMenuHelper.zip. This can affect crash reports and menu artwork. The Modrinth page offers the original pack for manual review.
- Prism downloads and verifies the Modrinth files. The helper leaves the import archive in a unique GameHarbor- folder in the user cache. After importing you may remove that folder. If you force-close the helper during file selection, a GameHarbor-check- folder can also remain in the cache. Close the helper before removing its temporary folders.
- [Prism command reference](https://prismlauncher.org/wiki/getting-started/command-line-interface/). This helper passes only the import flag and the local archive path.

## Local build

Requires Go 1.23 or newer. There are no third-party Go dependencies. The tests use generated archives, an in-memory HTTP transport and a fake launcher.

    go test ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o Game-Harbor-Pack-Helper-linux-amd64 .
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o Game-Harbor-Pack-Helper-windows-amd64.exe .

The opt-in Fabulously Optimized parser check reads an existing local fo.json release record and fo.mrpack archive from the directory named by HARBOR_FO_FIXTURE. It uses a simulated project response, compares 50 client file entries and 46 text overrides in memory, and checks all three notices. It never runs the pack or writes a copy.

To check both published Ultimate Vanilla+ releases for Minecraft 26.4.1, run `HARBOR_VANILLA_PLUS_CHECK=1 go test -count=1 -run VanillaPlus -v .` on Linux. This optional check contacts Modrinth to verify the release metadata and the pinned .mrpack archives in memory. It neither downloads the listed mods nor opens Prism.

An actual Prism import on each OS and a multiplayer session still need testing. The preview executables are unsigned.
