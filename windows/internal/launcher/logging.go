package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
)

var loggingFileID = regexp.MustCompile(`^client-[0-9]+(?:\.[0-9]+)*\.xml$`)

// Old vanilla releases require Mojang's updated logging settings.
func provisionLogging(ctx context.Context, cache string, c PreparedClient, files []LibraryFile, transport http.RoundTripper) error {
	var m struct {
		Logging struct {
			Client struct {
				Argument, Type string
				File           struct {
					ID string
					download
				}
			}
		}
	}
	if json.Unmarshal(c.metadata, &m) != nil {
		return errors.New("invalid Minecraft logging metadata")
	}
	var presence map[string]json.RawMessage
	if json.Unmarshal(c.metadata, &presence) != nil {
		return errors.New("invalid Minecraft logging metadata")
	}
	if _, exists := presence["logging"]; !exists {
		_, err := launchLogging(nil, files, cache)
		return err
	}
	config := m.Logging.Client
	d := config.File.download
	id := config.File.ID
	object := "/v1/objects/" + d.SHA1 + "/" + id
	if config.Argument != "-Dlog4j.configurationFile=${path}" || config.Type != "log4j2-xml" || !loggingFileID.MatchString(id) || !objectID.MatchString(d.SHA1) || d.Size <= 0 || d.Size > 64<<10 || (d.URL != "https://piston-data.mojang.com"+object && d.URL != "https://launcher.mojang.com"+object) {
		return errors.New("unsupported Minecraft logging configuration")
	}
	root, err := openCache(cache)
	if err != nil {
		return err
	}
	defer root.Close()
	return cacheDownload(ctx, downloadClient(transport), root, d.SHA1+".xml", d, nil)
}
