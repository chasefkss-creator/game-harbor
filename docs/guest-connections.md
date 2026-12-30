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

## Private relay setup

Use a separate data directory and a private community. This example uses a documentation IP. Substitute an IPv4 address assigned to the relay and a wildcard DNS suffix configured as in the Minecraft guide.

```sh
./guest-community-linux-amd64 -data "$HOME/guest-pilot" \
  -listen 192.0.2.10:18881 -advertise 192.0.2.10:18881 \
  -minecraft-listen 192.0.2.10:25565 -minecraft-domain play.example.org \
  -guest-port-base 32000
```

Keep the registration code private. Only trusted hosts should register. For this example the relay needs TCP 18881 and 25565 and a dedicated range of 32000–32031. Each pair uses the first TCP port for Terraria or the browser page, the first UDP port for Palworld, or both UDP ports for Project Zomboid. Other games use any ports from 32000 to 32030. TCP 32031 always serves their confirmation page, and the service does not start if it is taken. Leave home router settings unchanged. The desktop validates the relay IP against the community address and forwards only to a verified local session. A modified host app could forward elsewhere.

Omitting `-guest-port-base` disables these extra ports. Public signup is incompatible with them. The relay allocates pairs on demand and reserves each for two hours from allocation, even after early disconnect. Reservations reset on service restart. An old IP and port can eventually point to another server. Use game passwords. The relay allows one address per host, eight active addresses and four simultaneous streams per address. Other games get four for each TCP port plus four for UDP, enough for four players. The relay allows 48 streams in total, so about two Satisfactory-sized shares fit beside six small ones. One internet address can hold 32 connections to the service, so two such hosts in one home may run short. Status checks count, and one player may use multiple UDP endpoints. Idle UDP endpoints expire after 90 seconds.

## Remaining gameplay checks

Use a second household for each title. No game in **Share another game** has been played through it yet: only echo servers on one PC. Verify first join, two concurrent players, reconnect, world interaction and saves. Stop sharing and check the old invitation. For Zomboid check whether the game switches to a different advertised port or Steam relay. For Palworld use the actual game client. A UDP echo or status response alone cannot confirm a playable session.
