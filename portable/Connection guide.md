# Help a friend connect

**In the host dashboard, open Connection help and choose your game.** The page uses the PC and network you selected during setup. Opening the HTML file directly shows example values. Never use example addresses for real router rules.

## If everyone is at home

1. Connect the host PC and the other device to the same home network. The router’s guest Wi-Fi may isolate devices.
2. Send a fresh **Invite a friend** link privately. Each person opens their own link once. Avoid forwarding the owner link.
3. If that page won’t open, check that the dashboard is running. On the host PC allow inbound TCP on the port in your invitation (normally 8798, or 8808 if 8798 is busy) only from your selected home subnet if the firewall blocks it. Keep the firewall on. Do not forward this port on the router.
4. Start the game and wait for **Running**. Use **How to join** under Active servers to check the actual address and version. A regular Java world here uses TCP 25576. An approved Game Night with a configured relay uses TCP 25577. Check game traffic separately from access to the dashboard.

## If friends are somewhere else

Only the host needs to set up a game route. Keep Harbor’s owner controls, chat, pairing links and admin ports private. Give friends the game details in a private message. Send any game password separately.

| Game | Easiest way to play away |
| --- | --- |
| Valheim | Start a Crossplay world. Share its join code. The [developer’s guide](https://www.valheimgame.com/support/a-guide-to-dedicated-servers/) explains how Crossplay uses a relay. |
| Minecraft Java | Point a hosted TCP game relay to the selected PC on 25577. Enter the public hostname and exact Java names you approve in **Game addresses**. Include a port only when supplied. Reopen Harbor and choose **Play now**. Scheduling for later also requires a paired friend to RSVP and an explicit choice to play online. Once live, click **Invite friends to play**. Attach the matching .mrpack for a custom world. |
| Minecraft Bedrock | Follow the Bedrock guide for your existing server. Give each player its address and port separately. Use the server’s own player list. |
| Project Zomboid | Use an Online world with a dedicated password. Choose a UDP service that supports both game ports 16261 and 16262. See [the developer’s connection notes](https://projectzomboid.com/blog/news/2022/09/upstairs-downstairs/). |
| Palworld | Use a password-protected Online world and a UDP game relay for port 8211. See [the developer’s requirements](https://docs.palworldgame.com/getting-started/requirements/). |

**Game addresses** accepts a public hostname for Minecraft Java. Use the assigned port with a public IPv4 address. Omit the protocol prefix. A relay may assign a different public port. Save your settings, stop games safely and reopen Game Harbor. The host still needs a working relay or manual rule. No relay account, billing or public DNS is configured by setup.

## If you choose manual forwarding for Zomboid or Palworld

A forwarded game port makes that game reachable from the internet. Use a supported, updated server with a private game password. Prefer a supported relay where available.

1. Confirm the router has its own public IPv4 address. If there is another router upstream or your provider shares a public address between customers, ask the provider about double NAT or CGNAT. Use a relay if you’re unsure.
2. Reserve this PC’s home address under DHCP in your router. Choose **Connection help → Elsewhere**, pick your game and expand **Set up port forwarding manually**. Use **Copy router settings** for a field-by-field list.
3. Enter only the listed UDP game rules for that PC in your router's forwarding page. On ASUS, see [Virtual Server and Port Forwarding](https://www.asus.com/support/faq/1037906/). Keep the Harbor dashboard port, the owner page, remote commands, file sharing and router administration private. Leave DMZ and automatic port mapping off.
4. Ask a trusted friend outside your Wi-Fi to join in the game using the public address and game port. The home address belongs in the router rule. It won’t work for an outside player.
5. Remove forwarding after play, including after a failed test. Closing a game or removing an invite does not remove a router rule. Clear saved game addresses when you stop using them.
