# Game Harbor for Windows • independent host plan

Internal design based on the Windows Go source and the standalone Linux package. No native Windows build or playtest was performed in this review.

## What is usable

- The native Go interface, Start menu registration and removal, per-user secret protection, power management and shutdown prompts live in `cmd/harbor`, `internal/shortcut` and `internal/winsecret`. The Harbor code directly imports Windows APIs through `golang.org/x/sys`. Start a separate module containing only reviewed Harbor components.
- `internal/harbor/dedicated_runtime*.go` already finds installed Steam servers, checks local paths, manages Palworld and Project Zomboid processes and maintains recovery snapshots. These adapters currently accept LAN rooms only. Valheim has Steam discovery, saved worlds and join-code parsing in `valheim_windows.go` and `valheim.go`.

## What blocks distribution

- `build-harbor.sh` and `harbor_release.py` require one LAN origin and approved modpack. The executable expects an appended invitation and pairs with a particular coordinator during install. The updater also assumes that origin and a private signing workflow. Keep the existing installer, tokens, keys, custom packs and personal UI strings out of the public release.
- `main_windows.go` polls a guest API. Existing Windows Steam hosting requires a coordinator offer, approval and lease. `minecraft_versions.go` requests a server elsewhere. `game_night.go` supports guest participation only. Windows needs its own local owner, launcher and scheduler.
- The Linux package uses a different guest cookie. Its supervisor and network selection depend on systemd, file locks, Linux network interfaces and bubblewrap. Copying the Python package into a Windows installer would leave these dependencies unresolved.

## Recommended first slice

1. Build a separate per-user Go host with a local owner store and the existing native controls. Start with **Host on this PC** and **Join a friend**. Opening the browser invite remains sufficient for guests. Separate storage and uninstall registration keep existing installations intact.
2. Start one vanilla Minecraft Java world independently. Check the runtime version, obtain explicit EULA acceptance, verify the official server download, show startup status and support graceful save, stop, backup and resume. Reuse the Linux behavior as acceptance criteria. Defer mods and unattended hosting.
3. Offer invitations on a selected private network only. Keep management local. Test an optional game-only relay separately. Add approved Steam adapters and scheduling incrementally. Introduce a separate signed release channel with verified updates and rollback.

## Native acceptance tests

- Clean Windows 11 standard account, no existing coordinator, Java or Steam. Check missing dependencies, offline startup, cancelled setup, Unicode paths and a second launch.
- Use two PCs. Test a real player joining, blocked firewall, changed network and expired invite. Verify guest isolation.
- Close during saving, reboot, interrupt updates, run out of disk space, recover a saved world and uninstall while preserving saves. Repeat alongside an existing private install.
