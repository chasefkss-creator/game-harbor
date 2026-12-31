# Automatic mod setup beyond Preview 28

Research and proposed release gates, 30 December 2026. No change to deployed services.

## 1. Bring Discord guests through the same review as friends

Today `windows/internal/social/community.js` creates a v2 link with a temporary hostname, game version and broad pack category. Its readDiscord branch has no custom file identities. The matching landing page is `tools/join/index.html`. The private service in `windows/internal/social/service.go` releases a custom manifest only to the accepting device. Keep that boundary.

* Offer **Include mod setup** when creating a temporary Minecraft guest address. Explain that anyone with the link can inspect the required mods and forward it. Use the existing host scan and consent. Keep **Copy address only**.
* Add a separate guest share record on Toronto. Bind a random, revocable, short-lived token to one live share, host session, exact address, game, loader, loader version and approved pack digest. Store only a digest of the token. Never use a permanent hostname or friend invitation ID as permission. Cap lookups and storage.
* Use a short boof.life/play/#v3/… link. Never include a mod list, credentials, arbitrary download URLs or a target server supplied by the guest. Keep the fragment out of telemetry, error reports and third-party scripts. Link previews must neither redeem invitations nor start downloads. Start with paste in Join game on both platforms. Add **Open Game Harbor** through a registered desktop link handler after validating the same input in native code. Keep copy and install instructions for unregistered devices.
* After explicit guest action, fetch the approved manifest from the configured service over authenticated TLS. Permit guest access only to that share. Return no friend information. Reuse guest-side provider resolution, review, verification and isolated profile repair. Check the same share and digest again immediately before starting Prism. Preserve the server's Minecraft authentication and player restrictions.
* Revoke on stop, expiry, loss of host session or changed inventory. Pause approvals during uncertain state. Never silently move an old link to a new pack. Cache verified bytes independently of permission to join. A revoked link cannot remove files already downloaded.
* Test two guests, preview bot, expired and forwarded links, tampering, revocation during download, stale host after restart, unauthorized private manifest access, old v1/v2 links, and old services. Ship service capability first, then landing page and clients. Disable new share creation independently for rollback.

## 2. Capture what the client actually needs

Prefer a pinned publisher release when available. At creation or import, save a local record of the selected client files and the corresponding server inventory. For hand-built servers offer **Use my working client profile**. Compare both sets, explicitly review optional additions and warn about conflicts. Recheck after changes. Do not include unrelated personal mods by default.

Use published client overrides from a verified release only under an explicit file policy. Never mirror the host config directory. Keep local settings, keys, worlds and server administration files private. Treat scripts and executable overrides as separate review work. Show unresolved items before the host shares. Missing required dependencies block launch. Never silently substitute a newer version.

The [Modrinth format](https://support.modrinth.com/en/articles/8802351-modrinth-modpack-format-mrpack) distinguishes shared and side-specific overrides. The [bulk lookup API](https://docs.modrinth.com/api/operations/versionsfromhashes/) can identify known files but cannot recover files missing from the host.

## 3. Expand supported files and loaders independently

* Replace first-error reporting in `windows/internal/customsync/resolve.go` with per-file outcomes. Keep an overall readiness gate. Show verified, server-only, needs download, unknown and conflicting files. For manual items, offer an official project page when known and **Choose downloaded file**. Verify exact size and SHA-512 against the approved record. A match with a host-provided hash alone does not establish publisher trust. Keep unknown executable files out of automatic installation.
* Reuse the fingerprint and SHA-1 checks from `portable/runtime/installed_mods.py` and the Windows indexer for identification. Require approved [CurseForge API access](https://docs.curseforge.com/rest-api/) and honor [author distribution choices](https://support.curseforge.com/support/solutions/articles/9000207877). Confirm API terms for the intended deployment before enabling shared access. Never embed a private key. Only download through permitted provider responses. Verify resulting bytes against SHA-512. Preserve manual selections and verified downloads on retry.
* The resolver recognizes Fabric, Forge, NeoForge and Quilt. The current host filters, preparation, manifest digest, Pack Helper archive and verification policy still assume Fabric for customs. Version the manifest and bind loader family plus exact version, game, provider file identifiers and hashes. Preserve old Fabric decoding. Keep the reviewed exceptions in `client/internal/packverify/policy.go` isolated.
* Introduce one real fixture per family, starting with Forge 1.20.1 and NeoForge 1.21.1, then Quilt. Confirm loader availability, Java runtime, Prism component creation, clean install, repair and multiplayer entry independently. Reject mismatched families and unsupported versions. Do not assume a Fabric release works on Quilt.

## 4. Prove the path before enabling it publicly

Stage an isolated service on the VPS with the same protocol settings. Check dbox activity first. Use separate test worlds, clean app data and two licensed accounts. Start with dbox hosting, Linux joining, then reverse. Force the guest route through the VPS and confirm relay use from both ends. Keep authentication on the gaming PCs. This verifies the external route. Two independent residential connections remain a separate test.

For each supported path record the build, provider release, exact loader, host and guest OS, invitation type, relay evidence and server-confirmed player entry. Check an in-game action visible to both players, disconnect and reconnect. Verify the original profile survives repair. Include a corrupt download, interrupted install, restricted player, stopped server and revoked link. Record failures with redacted diagnostics. [Prism's CLI](https://prismlauncher.org/wiki/getting-started/command-line-interface/) supports instance and server selection. A successful process start alone cannot prove entry.

Before public rollout, test a Preview 27 client against the new service and a Preview 28 client against the old service. Back up service state and rehearse rollback. Keep public downloads unchanged until the supported combinations pass.
