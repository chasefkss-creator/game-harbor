# Temporary Minecraft Java addresses

This feature is in the development source. It requires an updated host app and a community service configured for public Minecraft connections. Existing friend invitations still work on communities without this option.

## Host a world

1. Sign in to a community that offers Minecraft addresses. Only the host needs Game Harbor.
2. For **Anyone with the address**, start an unrestricted world as the host. On Windows, choose **Anyone on my network or with a shared address**. On Linux, start a normal home world from the host dashboard. Starting a world does not create a public address.
3. For **Approved players only**, choose **Only players I list** on Windows. On Linux, open **Game addresses → Minecraft Java → Use Game Harbor**, enter the names, save, reopen Game Harbor and start the world in **Game Night**. Include your own name if you plan to play.
4. Once the world is running, open **Friends & chat → Friends → Create join address**. Review the public access prompt. Under **Guest access**, select **Copy guest invite** to include the version, published modpack link when available, address and expiration. **Copy address** copies only the hostname and optional port. Send either privately to your players.
5. Wait a few seconds for the automatic test on the same card. The app looks up the new address, connects through the relay and asks for the server status. **Your game answered through the relay** means the address works from your PC. A friend's network is still untested. If it fails, follow the step shown and choose **Test again**. See [what the test covers](guest-connections.md#automatic-address-test).
6. Keep Game Harbor and the server running. Choose **Stop sharing** to disconnect players using this address. Private friend invitations are independent. The address expires after two hours or when the host loses the control connection. Create a new address to resume.

Anyone with the address can check the server's Minecraft status. Minecraft authenticates players in both modes and enforces the approved list on restricted worlds. Anyone who receives a forwarded invite can join an unrestricted world. There is no public directory. A public address does not identify a friend. The relay can observe the hostname and game traffic, and the game sees connections coming from the host app. Use Minecraft account names for moderation.

## Join a world

Sign in to Minecraft Java and start the version and mods agreed with your host. For Crazy Craft use the [matching Chaos Edition release](https://modrinth.com/modpack/XwZZEnUI/version/3GU7BA0G). Choose **Multiplayer → Direct Connection**, paste the full hostname including any port and join. Keep the hostname intact because it selects the world. No guest VPN, Game Harbor account or router change is required. This feature carries Java TCP traffic only. Separate UDP voice mods need another route.

## Operate the relay

Use an isolated private test community first. Configure a wildcard DNS A record such as `*.play.example.org` pointing directly to the relay's IPv4 address. Replace the example domain and IP below with values you control. Allow TCP on the two service ports at the VPS. If the game port is closed there, hosts still receive an address but its automatic test reports that the port cannot be reached. Do not expose the dashboard, RCON, query or any extra port on the home router.

From the `windows` Go module on Linux, build and run the standalone service in a private directory. Use a new data directory and keep its registration code private.

```sh
go build -o community ./cmd/community
./community -data "$HOME/harbor-java-test" -listen 0.0.0.0:18880 \
  -advertise 192.0.2.10:18880 -code-file "$HOME/harbor-java-test/join.code" \
  -minecraft-listen 0.0.0.0:25565 -minecraft-domain play.example.org
```

Both Minecraft flags are optional as a pair. Omit them to disable public game addresses. Use a dedicated DNS suffix without SRV rewrites or HTTP proxies. A different TCP port appears in the copied address. The public signup service also supports these flags, but enabling them changes the service's exposure. Every signed-in host can request an address. A modified host client could forward traffic elsewhere, so limit registrations to trusted testers during evaluation.

Each host opens a pinned TLS control connection. The gateway checks the first Minecraft handshake for an active hostname, then requests a separate authenticated stream for that socket. It forwards the original bytes, including Forge markers. The desktop selects the destination from the running world. The guest cannot specify a local IP or port. Stopping the server, losing the live world report or signing out ends sharing.

The gateway allows eight addresses and one per host account. The desktop handles up to four simultaneous sockets, including server-list checks. Public deployments share the existing relay limits of eight active pairs overall and four per account. Both directions count toward the host's traffic allowance. Private service mode does not have public monthly metering.

## Verification before rollout

- Exercise handshake forwarding and revocation with `go test -race ./internal/social -run TestMinecraftAddress`. With a separate local Crazy Craft QA server available on Linux, set `HARBOR_QA_JAVA_PORT` and run `go test -count=1 -v ./internal/social -run TestMinecraftLiveStatus`. Both use loopback listeners.
- From a second household, test DNS resolution, an authenticated approved player joining with the matching pack, rejection of an unapproved player, simultaneous players, reconnect and world saves. Confirm that stopping sharing disconnects players and invalidates the old address. Verify expiry and traffic accounting on the target VPS.
- The local status test checks protocol 754, Forge networking version 2 and the advertised mod list. It does not exercise account login, mod negotiation or gameplay.
