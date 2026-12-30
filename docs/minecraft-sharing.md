# Minecraft Java addresses

This feature is in the development source. It requires an updated host app and a community service configured for public Minecraft connections. Existing friend invitations still work on communities without this option.

## Host a world

1. Sign in to a community that offers Minecraft addresses. Only the host needs Game Harbor.
2. For **Anyone with the address**, start an unrestricted world as the host. On Windows, choose **Anyone on my network or with a shared address**. On Linux, start a normal home world from the host dashboard. Starting a world does not create a public address.
3. For **Approved players only**, choose **Only players I list** on Windows. On Linux, open **Game addresses → Minecraft Java → Use Game Harbor**, enter the names, save, reopen Game Harbor and start the world in **Game Night**. Include your own name if you plan to play.
4. Once the world is running, open **Friends & chat → Friends → Create join address**. Review the public access prompt. Under **Guest access**, select **Copy guest invite** to include the version, published modpack link when available, address and expiration. **Copy address** copies only the hostname and optional port. Send either privately to your players.
5. Wait a few seconds for the automatic test on the same card. The app looks up the new address, connects through the relay and asks for the server status. **Your game answered through the relay** means the address works from your PC. A friend's network is still untested. If it fails, follow the step shown and choose **Test again**. See [what the test covers](guest-connections.md#automatic-address-test).
6. Keep Game Harbor and the server running. Choose **Stop sharing** to disconnect players using this address. Private friend invitations are independent. The address expires after two hours or when the host loses the control connection. Create a new address to resume.

Anyone with the address can check the server's Minecraft status. Minecraft authenticates players in both modes and enforces the approved list on restricted worlds. Anyone who receives a forwarded invite can join an unrestricted world. There is no public directory. A public address does not identify a friend. The relay can observe the hostname and game traffic, and the game sees connections coming from the host app. Use Minecraft account names for moderation.

## Keep the same address

On private communities that offer it, **Friends & chat → Friends → Your permanent address** lets an account claim one name, such as `chase.play.example.org`. Names use 3–24 lowercase letters, digits or hyphens. Some words are reserved. A name that is in use or held shows only as taken.

When you share a world, choose the permanent name or a one-time random address. The permanent name works only during a share that uses it. The two-hour limit, **Stop sharing**, sign-out and the running-world checks still apply. At other times it behaves like an unknown name. Starting a share again makes it reachable again.

A one-time address is the more private choice. A permanent name can be guessed or passed on. In an unrestricted world, anyone who learns it can try to join next time as well. Use **Only players I list** for a name you hand out widely.

**Change address** and **Release address** disconnect players using the name. The old name is held for 30 days so an old invite cannot lead to someone else. You can take it back during that time. After that anyone in the community may claim it. An account can choose three new names in 30 days.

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

### Permanent names

Private services with the Minecraft flags offer permanent names to every account. No extra flag is needed, and the public signup service refuses them. The wildcard DNS record already covers every name. Do not add separate records under that suffix for other services unless the label is on the reserved list in `reservations.go`.

Names, held names and reserved guest ports are stored with each account in `community.json` in the data directory.

- **Restart:** reservations load before the service accepts connections. Every live share ends, and each host must share again. A permanent name is unreachable until then.
- **Back up:** copy `community.json` and `service-key.json` together and keep them private. The service replaces `community.json` in one step, so a copy taken while it runs is complete. `service-key.json` holds the identity that installed apps trust.
- **Restore:** stop the service, put both files back with owner-only permissions and start it. Changes since the backup are lost. A name claimed after the backup becomes free, and a name released after it returns to its earlier owner. Ask hosts to check their address.
- **Older versions:** they open the same file but drop reservations the next time they save. Back up before going back to one.
- **Different domain:** names keep their label under the new suffix. Old invites stop working.

## Verification before rollout

- Exercise handshake forwarding and revocation with `go test -race ./internal/social -run TestMinecraftAddress`. With a separate local Crazy Craft QA server available on Linux, set `HARBOR_QA_JAVA_PORT` and run `go test -count=1 -v ./internal/social -run TestMinecraftLiveStatus`. Both use loopback listeners.
- From a second household, test DNS resolution, an authenticated approved player joining with the matching pack, rejection of an unapproved player, simultaneous players, reconnect and world saves. Confirm that stopping sharing disconnects players and invalidates the old address. Verify expiry and traffic accounting on the target VPS.
- The local status test checks protocol 754, Forge networking version 2 and the advertised mod list. It does not exercise account login, mod negotiation or gameplay.
