# Game Harbor Community • Preview 7

This x86-64 Linux build can run either the community service or a companion for players. The service keeps accounts, the last 200 messages of each conversation, and relay connections. A game stays on the player’s PC. This is a small private test release. Use test identities and a trusted operator. Messages are readable by the service operator. Do not post the registration or recovery codes publicly.

## Private trial on a fresh Ubuntu 24.04 VPS

1. Choose a public IPv4 address in a nearby region. Keep your normal SSH access. Enable inbound TCP 18879 for the service in both the provider and OS firewalls, restricting sources to the testers where feasible. No game-server ports need to be opened on the VPS. The installer does not edit firewall rules.
2. Extract the archive on the server, enter its directory, and run `sudo bash install-service.sh YOUR_PUBLIC_IPV4` with the numeric address. The script installs a systemd service, starts it now and enables it at boot. It will refuse to replace a prior installation.
3. Check `sudo systemctl status game-harbor.service` and privately run `sudo cat /var/lib/game-harbor/join-code`. Anyone with this code can register. It identifies the service certificate. Give the same code to trusted testers. Do not share a device or recovery code.
4. In the Windows lighthouse dashboard choose Friends & chat. Paste that code into Community code and choose a username. Skip Start a home community when using this service. Save your recovery code away from the PC.
5. Use Profile to add your Minecraft Java name and set online visibility. Link a second device with a single-use device code. Add a friend by exact username. After they accept, start a world on Windows and invite them from Friends. For separate networks select Invite via relay or use Valheim crossplay. Both sides keep Game Harbor open. The guest accepts in Invitations and pastes the details into the game. Use chat to arrange matching game versions and packs.

## Linux desktop

Run `./harbor-community` without arguments in a terminal as your normal user. It opens a local browser page and saves your device session under your user configuration directory. Keep the terminal open during play. Ctrl+C stops it. This companion accepts invitations and provides social features. It does not manage the original Linux server dashboard.

## Operations

To stop a VPS trial run `sudo systemctl disable --now game-harbor.service`. Close the firewall rule and remove the VPS to end provider charges. Stop the service before backing up its private data. Resolve the state directory with `sudo realpath /var/lib/game-harbor` and back up the contents of that directory, including the service key. With DynamicUser the directory is usually `/var/lib/private/game-harbor`. A copy of the link alone is insufficient. Public signup deployments have a separate state directory and must also preserve public-usage.json. Keep service-key.json with community.json. Losing the key changes the service identity. To change the address update /etc/game-harbor-community.conf and restart the service, then provide the new code via Connection help.

The prototype uses a pinned TLS connection, has no public directory and needs no web domain. Hosts need a reachable service. It does not turn a private home address into a public relay. Game Harbor does not hide network usage from your VPS provider. Keep an eye on transfer limits. Confirm real game connectivity before inviting a larger group. The relay transports application data and has not been tested against live game clients across two homes.
