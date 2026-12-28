# Optional Discord sign-in

Guests can always use a private invitation. Discord lets a returning friend sign in to an account they already linked on this host. The host still decides who can start each world. The PC needs to be running Game Harbor. Game connections use the separate [game address and relay setup](Connection%20guide.md).

## For friends

1. On the home network, open your private invitation and set up a Harbor profile. Open Friends and choose to connect Discord.
2. Keep the original screen open. Copy its six-digit code. Follow the link to the host's HTTPS sign-in site and enter that code within two minutes. Keep the link and code private.
3. Check the account on Discord’s consent screen and again in Harbor. Confirm within five minutes. If the name looks wrong, cancel and switch accounts in Discord.
4. Next time, sign in on that same HTTPS site. To reconnect a home browser, follow the return link and enter the new code while on the host’s network. This replaces your previous home session. If the host removed your access, ask for a fresh invitation.

## For the host

This is an opt-in setup for hosts who already manage HTTPS. Leave it disabled for ordinary home-network invitations. The alpha includes no managed domain or proxy.

1. Reserve a dedicated hostname you control, such as `friends.example.org`. In the [Discord Developer Portal](https://discord.com/developers/applications), create an application. Copy its numeric application ID. In OAuth2, register exactly `https://friends.example.org/discord/callback`, replacing the sample hostname with yours.
2. On the host PC, save the following settings in `~/.config/game-harbor/discord.json`. Replace both sample values. Use lowercase HTTPS on the standard port with no trailing slash. The folder must belong to the host’s Linux user with mode `0700` and the file with mode `0600`.

   ```json
   {
     "origin": "https://friends.example.org",
     "client_id": "123456789012345678"
   }
   ```

3. At the next host startup, check the friends listener on `127.0.0.1:8799`. Use a reverse proxy on that PC with a valid TLS certificate for the chosen hostname. Forward only that HTTPS site to the friends listener. Preserve the configured Host, overwrite `X-Forwarded-Proto` with `https` and keep the original Origin header. Disable caching and query-string logging, keep cookies private and limit incoming request rates. Keep the owner dashboard and LAN service private.
4. Test with a separate invited account before inviting others. To disable the integration, remove the configuration file and reopen Game Harbor after saving and stopping any running worlds.

## What Discord shares

Harbor uses Discord’s [authorization code flow with S256 PKCE](https://docs.discord.com/developers/topics/oauth2#pkce). The application ID is public. Keep client secrets and bot tokens out of this file. Discord allows this exchange without a client secret. Harbor asks for [identity only](https://docs.discord.com/developers/resources/user#get-current-user), uses the Discord ID for account matching and shows the username for confirmation. It discards the provider tokens after verification. It cannot read messages or send invitations on your behalf with that scope.
