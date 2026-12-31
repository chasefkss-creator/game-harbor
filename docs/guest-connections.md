# Guest connections for desktop hosts

This is a private pilot. The host signs in to Game Harbor, starts a server and opens **Friends & chat → Friends → Guest access**. Guests use their own game without installing Game Harbor or joining a virtual network. They still need compatible game versions, mods and any game accounts or passwords. Send passwords separately. Anyone can forward an invite. There is no directory.

| Game | What to send | What the guest does |
|---|---|---|
| [Minecraft Java](minecraft-sharing.md) | Create a join address and copy the invite | Use the full hostname in Direct Connection. Minecraft still checks sign-in and any approved list. |
| Terraria | Share Terraria and copy the invite | Choose Multiplayer → Join via IP and enter the IP and port separately. |
| Project Zomboid | Share Project Zomboid and copy the invite | Confirm the network, then enter the IP and port in Join. Use a separate in-game username and password. Check the Workshop requirements. |
| Palworld | Share Palworld and copy the invite | Confirm the network, then enter the complete IP and port in Join Multiplayer Game. |
| Valheim | Start Online · Crossplay and copy the Valheim invite | Join with the current Crossplay code and server password. This uses Valheim's own service and ends when the server stops. |

For Palworld and Project Zomboid, open the invitation's HTTP link on the gaming PC and click **Allow game connection**. The page never needs credentials. This confirms the public IPv4 address for UDP replies. Other devices sharing that address also qualify, including on a shared ISP connection. A VPN, proxy or different phone network may confirm the wrong address. The page is unencrypted. Use this pilot with trusted testers only.

Keep the host app and game running. **Stop sharing** disconnects relayed guests. Sharing also ends when the control connection drops, the server stops or two hours pass. The relay can see game traffic. Relayed players appear to the game as connections from the host app, so use game identities for moderation.

## Include mod setup for Minecraft guests

For a supported custom Minecraft server on an updated community, choose **Check server mods**, review the counts, then **Create address with mod setup**. The guest link lets someone without a Game Harbor account paste it under **Join game**, check Modrinth releases, review any display settings, supply required manual downloads, approve the install and join through Prism. **Create address only** still shares no mod list.

Anyone with the link can see the required client mods and shared display settings and forward the link. The link contains the temporary address, the Minecraft version and a random token, not the mods. The service holds the approved list in memory and keeps only a digest of the token. The link ends with the address: on **Stop sharing**, after two hours, when the server or connection stops, or when the server's mods change. It never moves to a new pack. Files a guest already installed stay on their PC. Permanent addresses cannot include mod setup.

Deploy the service first, then the page and apps. Set `GAME_HARBOR_GUEST_MODS=off` on the service and restart it to stop new links without affecting ordinary addresses.

## Share another game server

**Share another game** in the same place shares a TCP or UDP server that already runs on the host's PC. Choose **Find servers**, pick the program and its ports, name it, confirm, and copy the invite. It appears only when the community's service has guest ports. The public service never has them.

- Up to four ports in one share: TCP, UDP, neighbouring numbers, or both protocols on one number. All ports open, or none do. Neighbours stay neighbours and equal numbers stay equal, but the public numbers usually differ from the server's.
- When a share includes UDP, guests first open its private confirmation link. TCP ports in that share also stay closed to them until then. The link ends with the share. The page is plain HTTP for now: someone who can read a guest's traffic can see the link and use it.
- Game Harbor connects only to the program, ports and local addresses that the host confirmed. It checks every two seconds and stops sharing if the program restarts or a port changes hands. A program of another account or a container may show as unknown. The host must confirm that separately, and a restart of an unknown program may go unnoticed.
- Ports below 1024, Game Harbor's own ports and servers, and common administration, database, remote desktop and game console ports are refused. That list cannot be complete. Share only a program you know, and set a game password.

**Games that need the same port number.** Some clients accept only the number the server itself uses. Tick **Guests must use the server's own port numbers**. The relay then opens exactly those numbers or refuses. It owns only its own range, so set the server's ports inside it: with `-guest-port-base 32000`, use 32000 to 32030. No other port is ever opened. After a share ends, only the same host can take those numbers again for two hours.

| Suggested settings | Ports | Same number | Tested with the real game |
|---|---|---|---|
| Satisfactory | TCP and UDP 7777, TCP 8888 | Required, always applied to its server program. Start it with, for example, `-Port=32002 -ReliablePort=32003`. The standard ports cannot be shared. | No |
| Factorio | UDP 34197 | No | No |
| Vintage Story | TCP and UDP 42420 | No | No |
| Minecraft Bedrock | UDP 19132 | No | No |

The suggestions are hints from public documentation. Any other server can be chosen, also untested. A game that announces its own address or extra ports, or that relies on a server list, may not work.

A service from before this feature can carry one TCP port, one UDP port or two neighbouring UDP ports. The app says so for anything else.

## Automatic address test

After creating an address, the host's app connects to it over the internet as a guest would and shows the result on the **Guest access** card. It takes up to about 10 seconds. **Copy anyway** works while it runs or after it fails. **Test again** repeats it. The result disappears when sharing stops.

| Game | What the test does | Best result |
|---|---|---|
| Minecraft Java | Looks up the name, asks for the server status and compares it with the local server | Your game answered |
| Terraria | Connects and waits for the game's greeting. Without one it offers an invalid version, which the game turns away before any login | Your game answered |
| Project Zomboid | Confirms the network on the `/join` page, then sends a Steam server query to the first UDP port | Your game answered |
| Palworld | Confirms the network, then checks that one of those queries reaches the host app through the relay | The test got through. The game cannot confirm it. |
| Valheim | Not tested. It uses its own join code. | None |
| Another game | Opens the confirmation page when there is one, then connects to each TCP port without sending anything. UDP ports get no traffic | TCP: the test got through. UDP only: not confirmed |

A failure names one cause: DNS, the relay's port or firewall, the relay losing the connection, the local game not answering, or a different server answering. The test is skipped when guests hold all four connections. Two worlds with the same version, description and player limit look alike to the Minecraft comparison. Terraria replies do not identify a world. Project Zomboid's second UDP port is not tested.

The test runs from the host's PC. It cannot check a friend's network, game version, mods or login. A blocked port can also be a rule on the host's own network. For Palworld and Project Zomboid it allows the host's internet address until sharing stops, like any guest approval.

## Keep the same port

Where the community offers it, **Your permanent address → Reserve a port** keeps one IP and port pair for your Terraria, Palworld and Project Zomboid servers. When sharing, choose the permanent port or a temporary one. The port is open only while you share on it. Guests of Palworld and Project Zomboid still confirm their network each time.

Anyone with an old invite can try the same port next time, so use a game password. A temporary port is more private. **Release port** disconnects guests and holds the pair for you for 30 days. If no permanent ports are free, temporary sharing still works.

If you also claimed a [permanent name](minecraft-sharing.md#keep-the-same-address), the invite may show `name:port` as an alternative. The host app shows it only when that name resolves to the relay. Not every game accepts names, so use the IP and port first.

## Private relay setup

Use a separate data directory and a private community. This example uses a documentation IP. Substitute an IPv4 address assigned to the relay and a wildcard DNS suffix configured as in the Minecraft guide.

```sh
./guest-community-linux-amd64 -data "$HOME/guest-pilot" \
  -listen 192.0.2.10:18881 -advertise 192.0.2.10:18881 \
  -minecraft-listen 192.0.2.10:25565 -minecraft-domain play.example.org \
  -guest-port-base 32000
```

Keep the registration code private. Only trusted hosts should register. For this example the relay needs TCP 18881 and 25565 and a dedicated range of 32000–32031. Each pair uses the first TCP port for Terraria or the browser page, the first UDP port for Palworld, or both UDP ports for Project Zomboid. Other games use any ports from 32000 to 32030 that no host has reserved. TCP 32031 always serves their confirmation page, and the service does not start if it is taken. Leave home router settings unchanged. The desktop validates the relay IP against the community address and forwards only to a verified local session. A modified host app could forward elsewhere.

Omitting `-guest-port-base` disables these extra ports. Public signup is incompatible with them. The relay allocates pairs on demand and reserves each for two hours from allocation, even after early disconnect. These temporary reservations reset on service restart. An old IP and port can eventually point to another server. Use game passwords. The relay allows one address per host, eight active addresses and four simultaneous streams per address. Other games get four for each TCP port plus four for UDP, enough for four players. The relay allows 48 streams in total, so about two Satisfactory-sized shares fit beside six small ones. One internet address can hold 32 connections to the service, so two such hosts in one home may run short. Status checks count, and one player may use multiple UDP endpoints. Idle UDP endpoints expire after 90 seconds.

At most 8 of the 16 pairs can be permanent, including released pairs still on hold. The other 8 stay available for temporary use. Permanent pairs are saved in `community.json`, load before any port is allocated and are never leased to another account, even while the owner is offline. Keep the same `-guest-port-base` and relay IP. With a different base, a saved port outside the new range is unavailable until the old base returns or its owner reserves another. A different relay IP changes the address that guests need. See [backup and restore](minecraft-sharing.md#permanent-names).

## Remaining gameplay checks

Use a second household for each title. No game in **Share another game** has been played through it yet: only echo servers on one PC. Verify first join, two concurrent players, reconnect, world interaction and saves. Stop sharing and check the old invitation. For Zomboid check whether the game switches to a different advertised port or Steam relay. For Palworld use the actual game client. A UDP echo or status response alone cannot confirm a playable session.
