package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	xboxUserURL       = "https://user.auth.xboxlive.com/user/authenticate"
	xboxXSTSURL       = "https://xsts.auth.xboxlive.com/xsts/authorize"
	minecraftServices = "https://api.minecraftservices.com"
	maxAccountReply   = 256 << 10
	// Allow time for game preparation and player confirmation before launch.
	minLaunchSeconds = 5 * 60
)

type xboxReply struct {
	Token         string
	NotAfter      time.Time
	DisplayClaims struct {
		XUI []struct{ UHS string }
	}
}

func (r xboxReply) valid() bool {
	users := r.DisplayClaims.XUI
	return r.NotAfter.After(time.Now()) && launchToken.MatchString(r.Token) &&
		len(users) == 1 && launchToken.MatchString(users[0].UHS)
}

// minecraftAccount obtains an in-memory identity for one immediate launch.
// Require multiplayer access even without a target server, since the player
// can join a server from the game menu. Never accept a cached profile as proof.
func minecraftAccount(ctx context.Context, ms microsoftSession, transport http.RoundTripper) (launchIdentity, error) {
	var empty launchIdentity
	fail := func(message string) (launchIdentity, error) {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		return empty, errors.New(message)
	}
	if ms.access == "" || len(ms.access) > 64<<10 || strings.ContainsAny(ms.access, " \t\r\n") {
		return fail("sign in to Microsoft before launching Minecraft")
	}
	client := &http.Client{
		Transport:     transport,
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var user, xsts xboxReply
	if accountRequest(ctx, client, xboxUserURL, map[string]any{
		"RelyingParty": "http://auth.xboxlive.com", "TokenType": "JWT",
		"Properties": map[string]string{
			"AuthMethod": "RPS", "SiteName": "user.auth.xboxlive.com", "RpsTicket": "d=" + ms.access,
		},
	}, "", &user) != http.StatusOK || !user.valid() {
		return fail("could not verify Xbox sign-in")
	}
	if accountRequest(ctx, client, xboxXSTSURL, map[string]any{
		"RelyingParty": "rp://api.minecraftservices.com/", "TokenType": "JWT",
		"Properties": map[string]any{"SandboxId": "RETAIL", "UserTokens": []string{user.Token}},
	}, "", &xsts) != http.StatusOK || !xsts.valid() || user.DisplayClaims.XUI[0].UHS != xsts.DisplayClaims.XUI[0].UHS {
		return fail("could not authorize Minecraft with Xbox. Check your Xbox profile and family settings")
	}

	var login struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	start := time.Now()
	status := accountRequest(ctx, client, minecraftServices+"/authentication/login_with_xbox", map[string]string{
		"identityToken": "XBL3.0 x=" + xsts.DisplayClaims.XUI[0].UHS + ";" + xsts.Token,
	}, "", &login)
	if status == http.StatusForbidden {
		return fail("Minecraft declined sign-in. Game Harbor may still be awaiting Mojang approval. You can choose Prism Launcher instead")
	}
	if status != http.StatusOK || !strings.EqualFold(login.TokenType, "Bearer") || login.ExpiresIn <= minLaunchSeconds ||
		len(login.AccessToken) > 8192 || !launchToken.MatchString(login.AccessToken) {
		return fail("could not verify Minecraft sign-in")
	}

	// Trust only a fresh response from the authenticated HTTPS endpoint.
	// A subscription label alone does not establish access to Java Edition.
	var store struct{ Items []struct{ Name string } }
	if accountRequest(ctx, client, minecraftServices+"/entitlements/mcstore", nil, login.AccessToken, &store) != http.StatusOK {
		return fail("could not check Minecraft Java Edition ownership")
	}
	owned := false
	for _, item := range store.Items {
		if item.Name == "game_minecraft" || item.Name == "product_minecraft" {
			owned = true
			break
		}
	}
	if !owned {
		return fail("no Minecraft Java Edition license was confirmed for this account")
	}

	var profile struct{ ID, Name string }
	if accountRequest(ctx, client, minecraftServices+"/minecraft/profile", nil, login.AccessToken, &profile) != http.StatusOK ||
		!launchName.MatchString(profile.Name) {
		return fail("could not verify a Minecraft Java Edition profile")
	}

	uuid, ok := normalizeUUID(profile.ID)
	if !ok {
		return fail("could not verify a Minecraft Java Edition profile")
	}
	var attributes struct {
		Privileges struct{ MultiplayerServer struct{ Enabled bool } }
		BanStatus  struct{ BannedScopes map[string]json.RawMessage }
	}
	if accountRequest(ctx, client, minecraftServices+"/player/attributes", nil, login.AccessToken, &attributes) != http.StatusOK ||
		attributes.BanStatus.BannedScopes == nil {
		return fail("could not verify Minecraft multiplayer access")
	}
	if !attributes.Privileges.MultiplayerServer.Enabled || len(attributes.BanStatus.BannedScopes) != 0 {
		return fail("Minecraft multiplayer is restricted for this account")
	}
	if ctx.Err() != nil || login.ExpiresIn <= int64(time.Since(start)/time.Second)+minLaunchSeconds {
		return fail("Minecraft sign-in is expiring. Sign in again")
	}
	return launchIdentity{name: profile.Name, uuid: uuid, accessToken: login.AccessToken}, nil
}

// Provider and transport errors may echo credentials. Report only the
// HTTP status, or zero on a transport failure or unreadable success reply.
func accountRequest(ctx context.Context, client *http.Client, endpoint string, payload any, bearer string, result any) int {
	if ctx.Err() != nil {
		return 0
	}
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0
		}
		method, body = http.MethodPost, bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if endpoint == xboxUserURL || endpoint == xboxXSTSURL {
		req.Header.Set("x-xbl-contract-version", "1")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAccountReply+1))
	if err != nil || len(raw) > maxAccountReply || json.Unmarshal(raw, result) != nil || ctx.Err() != nil {
		return 0
	}
	return http.StatusOK
}
