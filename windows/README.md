# Game Harbor Host Preview for Windows

This private Windows x64 build hosts one persistent vanilla Minecraft Java 1.21.4 world on the selected home network. Use a normal Windows user account. The build is unsigned and awaiting native Windows testing.

1. Install Java 21 or newer and make sure `java.exe` is on PATH. Open `Game-Harbor-Host-Preview-windows-x64.exe`. If your browser does not open, paste the private link from the setup window into your browser.
2. Name the PC, select your trusted home connection, and choose **Save setup**.
3. Enter your exact Minecraft Java player name and any friends you want to approve, separated by commas. Enter an available game port. Read the Minecraft EULA and confirm only if you agree.
4. Choose **Start Minecraft server**. The wizard downloads the pinned official server when needed, checks its SHA-256, and waits for the server to approve every name.
5. In Minecraft Java 1.21.4, open **Multiplayer → Direct Connection** and use the address shown. Friends must be on the same home network. If Windows Firewall blocks Java, allow the game port only on the trusted private network. Keep the management page private.
6. Use **Save now** during play and **Save and stop** before closing. Ctrl+C in the setup window also requests a graceful stop. Keep your PC awake and the setup window open until Minecraft finishes saving.

Settings and the world are under `%LOCALAPPDATA%\Game Harbor Host`. The wizard replaces the server allowlist on each start with the player names you enter. The Minecraft world stays in the versioned folder. This build has no guest management dashboard, firewall automation, modpacks, remote relay, or installer registration.

## Build and test

From this folder, use Go 1.22 or newer.

    go test ./...
    go vet ./...
    go build -trimpath -o Game-Harbor-Host-Preview-windows-x64.exe ./cmd/wizard

Set `GOOS=windows` and `GOARCH=amd64` for a cross-build. Native checks should include saving setup, starting Java from the wizard, connecting a second LAN player, saving and stopping, then reopening that same world.
