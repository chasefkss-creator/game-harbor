package packhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

func permitted(link string, hosts ...string) bool {
	u, err := url.Parse(link)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Fragment == "" && u.Opaque == "" && slices.Contains(hosts, u.Host) && !strings.ContainsAny(link, "\\\r\n\t")
}

func (c Client) stream(ctx context.Context, link string, api bool, hosts ...string) (io.ReadCloser, error) {
	if !permitted(link, hosts...) {
		return nil, errors.New("The pack points to an unsupported download host.")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, errors.New("Invalid pack address.")
	}
	req.Header.Set("User-Agent", "chasefkss-creator/game-harbor/0.3 (https://github.com/chasefkss-creator/game-harbor)")
	if api && req.URL.Host == "api.curseforge.com" {
		if c.Key == "" {
			return nil, errors.New("Add your approved CurseForge key in Mod sources, then try again.")
		}
		req.Header.Set("x-api-key", c.Key)
	}
	var client http.Client
	if c.HTTP != nil {
		client = *c.HTTP
	}
	client.Jar = nil
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if !api && req.URL.Host == "edge.forgecdn.net" && len(via) == 1 && permitted(next.URL.String(), "mediafilez.forgecdn.net", "media.forgecdn.net") {
			return nil
		}
		return http.ErrUseLastResponse
	}
	if !api {
		client.Timeout = 15 * time.Minute
	} else if client.Timeout == 0 {
		client.Timeout = 2 * time.Minute
	}
	resp, err := client.Do(req)
	if !api && ctx.Err() == nil && (err != nil || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504) {
		if err == nil {
			resp.Body.Close()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
		resp, err = client.Do(req.Clone(ctx))
	}
	if err != nil {
		return nil, fmt.Errorf("Could not reach %s. Check your connection and retry.", req.URL.Host)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == 429 {
			return nil, errors.New("Provider request limit reached. Wait a minute before retrying.")
		}
		return nil, fmt.Errorf("%s declined the request (HTTP %d).", req.URL.Host, resp.StatusCode)
	}
	return resp.Body, nil
}

func (c Client) bytes(ctx context.Context, link string, limit int64, hosts ...string) ([]byte, error) {
	body, err := c.stream(ctx, link, false, hosts...)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return readBounded(body, limit)
}
func readBounded(r io.Reader, n int64) ([]byte, error) {
	if n <= 0 || n > 512<<20 {
		return nil, errors.New("Unsupported pack size.")
	}
	data, err := io.ReadAll(io.LimitReader(r, n+1))
	if err != nil || int64(len(data)) > n {
		return nil, errors.New("Provider response was incomplete or exceeded the size limit.")
	}
	return data, nil
}
func (c Client) json(ctx context.Context, link string, dst any, hosts ...string) error {
	body, err := c.stream(ctx, link, true, hosts...)
	if err != nil {
		return err
	}
	defer body.Close()
	data, err := readBounded(body, 24<<20)
	if err != nil {
		return err
	}
	if c.Key != "" && strings.HasPrefix(link, "https://api.curseforge.com/") && bytes.Contains(data, []byte(c.Key)) {
		return errors.New("Invalid CurseForge response.")
	}
	if json.Unmarshal(data, dst) != nil {
		return errors.New("Invalid provider response. Try a different release.")
	}
	return nil
}
