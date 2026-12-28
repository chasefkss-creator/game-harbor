# Game Harbor Setup for Windows

This standalone setup preview is built for Windows x64. It opens a private browser wizard on this PC and checks Java, the selected home network, and the available dashboard port. Use a normal Windows user account.

1. Open `Game-Harbor-Setup-Preview-windows-x64.exe`.
2. If your browser does not open, use the private link in the setup window. Keep that window open while you use the wizard.
3. Give the PC a name, select your trusted home connection, and choose **Save setup**.
4. Close setup when finished.

Setup stores its choices in `%LOCALAPPDATA%\Game Harbor Host\settings.json`. It checks for Java on PATH and tests whether it can bind to a guest port on the selected interface. The preview closes that listener after the check. It has no Windows server runtime, game downloads, firewall setup, or system installer registration. The executable is unsigned.

## Build and test

From this folder, run Go 1.22 or newer.

    go test ./...
    go vet ./...
    go build -trimpath -o Game-Harbor-Setup-Preview-windows-x64.exe ./cmd/wizard

Set `GOOS=windows` and `GOARCH=amd64` for a cross-build. Run the executable on a clean Windows user account before distribution. Check first launch, a changed network, saving twice, an occupied port, and a missing Java runtime.
