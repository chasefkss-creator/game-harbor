package launcher

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// LinkProfile is the Java profile that just signed in on this computer. It is
// for local review only and proves nothing to a community service.
type LinkProfile struct {
	UUID string // 32 lowercase hexadecimal characters
	Name string
}

// ReviewLink signs in through the system browser and returns the player for the
// user to review. It repeats every ownership and multiplayer check, discards the
// credentials, and saves or registers nothing.
func ReviewLink(ctx context.Context) (LinkProfile, error) {
	if !Enabled() {
		return LinkProfile{}, errors.New("Minecraft account review is awaiting verification.")
	}
	return reviewLink(ctx, openSignIn, http.DefaultTransport)
}

func reviewLink(ctx context.Context, browser func(string) error, auth http.RoundTripper) (LinkProfile, error) {
	fail := func(err error) (LinkProfile, error) {
		// The sign-in helpers can report a cancelled exchange as a failed one.
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return LinkProfile{}, err
	}
	ms, err := signInMicrosoft(ctx, desktopID, browser, auth)
	if err != nil {
		return fail(err)
	}
	player, err := minecraftAccount(ctx, ms, auth)
	if err != nil {
		return fail(err)
	}
	uuid, ok := normalizeUUID(player.uuid)
	if !ok || !launchName.MatchString(player.name) {
		return fail(errors.New("could not verify a Minecraft Java Edition profile"))
	}
	return LinkProfile{UUID: uuid, Name: player.name}, nil
}

// normalizeUUID accepts a plain or dashed UUID in either case, but not the nil
// UUID, and returns it as 32 lowercase hexadecimal characters.
func normalizeUUID(value string) (string, bool) {
	value = strings.ToLower(value)
	if !launchUUID.MatchString(value) {
		return "", false
	}
	value = strings.ReplaceAll(value, "-", "")
	return value, strings.Trim(value, "0") != ""
}

// checkLinkedPlayer requires player to be the expected Minecraft account. Only
// an empty expected UUID means unlinked. A malformed one is refused, so a
// damaged link cannot let another account through. Names are never compared.
func checkLinkedPlayer(expected string, player launchIdentity) error {
	if expected == "" {
		return nil
	}
	want, ok := normalizeUUID(expected)
	if !ok {
		return errors.New("Choose your Minecraft player again in Profile.")
	}
	if got, ok := normalizeUUID(player.uuid); !ok || got != want {
		return errors.New("That sign-in belongs to another player. Sign in as your chosen player or clear the choice in Profile.")
	}
	return nil
}
