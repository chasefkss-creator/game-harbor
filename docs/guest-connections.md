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

Keep the registration code private. Only trusted hosts should register. For this example the relay needs TCP 18881 and 25565 and a dedicated range of 32000–32031. Each pair uses the first TCP port for Terraria or the browser page, the first UDP port for Palworld, or both UDP ports for Project Zomboid. Leave home router settings unchanged. The desktop validates the relay IP against the community address and forwards only to a verified local session. A modified host app could forward elsewhere.

Omitting `-guest-port-base` disables these extra ports. Public signup is incompatible with them. The relay allocates pairs on demand and reserves each for two hours from allocation, even after early disconnect. These temporary reservations reset on service restart. An old IP and port can eventually point to another server. Use game passwords. The relay allows one address per host, eight active addresses and four simultaneous streams per address. Status checks count, and one player may use multiple UDP endpoints. Idle UDP endpoints expire after 90 seconds.

At most 8 of the 16 pairs can be permanent, including released pairs still on hold. The other 8 stay available for temporary use. Permanent pairs are saved in `community.json`, load before any port is allocated and are never leased to another account, even while the owner is offline. Keep the same `-guest-port-base` and relay IP. With a different base, a saved port outside the new range is unavailable until the old base returns or its owner reserves another. A different relay IP changes the address that guests need. See [backup and restore](minecraft-sharing.md#permanent-names).

## Remaining gameplay checks

Use a second household for each title. Verify first join, two concurrent players, reconnect, world interaction and saves. Stop sharing and check the old invitation. For Zomboid check whether the game switches to a different advertised port or Steam relay. For Palworld use the actual game client. A UDP echo or status response alone cannot confirm a playable session.
