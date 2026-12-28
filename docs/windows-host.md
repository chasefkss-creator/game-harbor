# Connect friends on Windows

[Install Game Harbor for Windows](../windows/README.md) and choose a trusted home connection. To change a saved connection or port, stop your server and open **My servers → Network settings**.

## Everyone is at home

Leave **On my home network** selected. There is no need for router changes. Start the server in Game Harbor. Once the game is running, give friends on your home network the address shown by **Copy address**. Everyone needs the matching Minecraft Java version and any required client mods.

If a connection fails, confirm the exact player name and check that both devices are on the same home network. Guest Wi-Fi can isolate devices. Keep your firewall on. If it prompts you, restrict any game access to the trusted private network.

## Friends are elsewhere

Setup can display the values for a manual game port rule. It cannot log into your router, change the firewall or verify public access. Forwarding exposes the game port to internet traffic. Use an updated server and approve only players you trust.

1. In setup, select **From another home** and open **Router instructions**. Note this PC’s local IP and TCP game port.
2. Check whether the router has a public IPv4 address. If the provider shares addresses or a second router sits upstream, ask the provider about a public address or use a separately configured game relay.
3. In the router’s DHCP settings, reserve this PC’s local address. Find **Port forwarding**. For ASUS, see the [manufacturer’s instructions](https://www.asus.com/support/faq/1037906/).
4. Add one **TCP** rule for the local address shown in Game Harbor. Use the selected game port as both the external and internal port. Leave remote administration, DMZ and management ports alone.
5. Start the server in the desktop app. Give a trusted friend your public address and game port privately. Have them test from outside your Wi-Fi. The local address shown in Game Harbor works only inside your home network.
6. Remove the router rule when you finish. Stopping a game, changing the setup option or uninstalling Game Harbor leaves manual router rules in place.
