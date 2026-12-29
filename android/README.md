# Game Harbor for Android · Companion Preview 3

Choose **Create online account** to join the public preview. Include a one-use friend code during signup to add your friend automatically. Link an existing account from **Friends & chat → Profile → Link a device** on a signed-in PC. Enter the one-use device code on the phone. Alternatively, get a community code from your host and create a new account. Keep your recovery code private.

- Share a private Game Harbor home invitation with the app or paste it under **Open invitation**. Only open links from people you trust, while connected to their home network. Guest access opens in the system browser. It follows the host's approval, sharing and game settings.
- Use **Servers** to save, edit, copy or share a direct address, game version and modpack name. Saved addresses and the recent PC list are local to this phone. Clearing the recent list leaves browser sessions signed in.
- Use **Friends & chat** to manage your profile and devices, find friends, create groups and chat. The community host can read messages. The app checks for new activity while open.
- Use **Invites** to see incoming invitations. Open an invitation for a relay or a matching modpack on the PC where you play. The phone leaves it available for the PC to accept.

This is a phone companion. The Windows or Linux computer hosts the game, prepares modpacks, runs Java or Steam, and manages backups and administrator controls. Phones can use the guest controls that a host has shared. Guest pairing and community login are separate. The phone does not mirror the private host dashboard.

## Build

Use Linux with Java 21, an Android 36 platform jar, SDK build tools 35.0.0, NDK 29.0.14206865 and the Go version used by the desktop build. Set ANDROID_SDK_ROOT, ANDROID_NDK_HOME, JAVA_HOME and GO_BIN for your installation. Run `./android/build.sh` from the repository root. The output supports ARM64 and x86-64, Android 8 and newer.

On first use the script generates a test signing key under `~/.local/share/game-harbor-android-signing`. Keep this directory private and back it up separately to update your own build. An existing installation needs an APK signed with the same key. No signing material belongs in this repository.

## Verification

The client and account tests run in the windows module with `go test ./cmd/androidcommunity ./internal/social`. Use the emulator to check insets, account linking, shared text, saved servers, copy actions, and guest invitation handling. Use disposable test accounts and a test community.
