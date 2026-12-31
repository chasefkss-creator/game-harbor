package minecraft

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// https://meta.quiltmc.org/v3/versions/loader/1.21.1/0.27.1/server/json
// Pin the ordered class path and each published Maven .jar.sha256.
// Run the profile's own mainClass directly, without an installer or scripts.
const quiltMain = "org.quiltmc.loader.impl.launch.knot.KnotServer"

var quiltLibraries = []artifact{
	{"https://maven.fabricmc.net/net/fabricmc/sponge-mixin/0.15.4+mixin.0.8.7/sponge-mixin-0.15.4+mixin.0.8.7.jar", "4631f67da980ae2ac9e6e285a7df4680645e2f37a6a14acc775f97982162c2a2", 1494834},
	{"https://maven.quiltmc.org/repository/release/org/quiltmc/quilt-json5/1.0.4+final/quilt-json5-1.0.4+final.jar", "c07d781820af7dc304de7c7fda9c4dd9c479851d451b1cb473851d6af226ac37", 25897},
	{"https://maven.fabricmc.net/org/ow2/asm/asm/9.7.1/asm-9.7.1.jar", "8cadd43ac5eb6d09de05faecca38b917a040bb9139c7edeb4cc81c740b713281", 126093},
	{"https://maven.fabricmc.net/org/ow2/asm/asm-analysis/9.7.1/asm-analysis-9.7.1.jar", "85b29371884ba31bb76edf22323c2c24e172c3267a67152eba3d1ccc2e041ef2", 35126},
	{"https://maven.fabricmc.net/org/ow2/asm/asm-commons/9.7.1/asm-commons-9.7.1.jar", "9a579b54d292ad9be171d4313fd4739c635592c2b5ac3a459bbd1049cddec6a0", 73459},
	{"https://maven.fabricmc.net/org/ow2/asm/asm-tree/9.7.1/asm-tree-9.7.1.jar", "9929881f59eb6b840e86d54570c77b59ce721d104e6dfd7a40978991c2d3b41f", 51939},
	{"https://maven.fabricmc.net/org/ow2/asm/asm-util/9.7.1/asm-util-9.7.1.jar", "f885be71b5c90556f5f1ad1c4f9276b29b96057c497d46666fe4ddbec3cb43c6", 94519},
	{"https://maven.quiltmc.org/repository/release/org/quiltmc/quilt-config/1.3.1/quilt-config-1.3.1.jar", "f91ed67bfff06aba7820b758304edaeb613f2939df3045a60252ce6085dd4617", 155315},
	{"https://maven.quiltmc.org/repository/release/org/quiltmc/quilt-loader/0.27.1/quilt-loader-0.27.1.jar", "bdb27521ee0522c050dc189b9e27e537b59088165ee340c85d2c745b918ca03b", 2489817},
	{"https://maven.quiltmc.org/repository/release/org/quiltmc/hashed/1.21.1/hashed-1.21.1.jar", "efb6f3a6b82d9a8d30ca5d4fce2a699347bd8fb0fe21d0734107d159ed9324cb", 913310},
	{"https://maven.fabricmc.net/net/fabricmc/intermediary/1.21.1/intermediary-1.21.1.jar", "6059157dfb4a536ec151697004f74f6004b7d346b289c2f89849e0e585aa36fa", 657725},
}

func (p Pack) quilt() bool {
	return p.LoaderFamily == "quilt" && p.Game == "1.21.1" && p.Loader == "0.27.1"
}

func prepareQuilt(ctx context.Context, dir string) error {
	for _, lib := range quiltLibraries {
		if err := prepareArtifactFile(ctx, dir, path.Base(lib.url), "Quilt", lib, downloader); err != nil {
			return err
		}
	}
	return nil
}

func quiltArgs() []string {
	var jars []string
	for _, lib := range quiltLibraries {
		jars = append(jars, path.Base(lib.url))
	}
	return []string{"-cp", strings.Join(append(jars, "server.jar"), string(os.PathListSeparator)), quiltMain, "nogui"}
}

var quiltModID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")

// Require the exact metadata keys. A duplicate must not change which side
// gets the mod depending on the JSON reader used by the loader.
func quiltObject(raw []byte) map[string]json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		var value json.RawMessage
		if err != nil || !ok || fields[name] != nil || d.Decode(&value) != nil {
			return nil
		}
		fields[name] = value
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	return fields
}

func quiltSide(raw []byte) (bool, error) {
	bad := errors.New("Invalid Quilt mod metadata.")
	fields := quiltObject(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	loader := quiltObject(fields["quilt_loader"])
	var id string
	var schema int
	if !utf8.Valid(raw) || json.Unmarshal(fields["schema_version"], &schema) != nil || schema != 1 ||
		json.Unmarshal(loader["id"], &id) != nil || !quiltModID.MatchString(id) {
		return false, bad
	}
	if fields["minecraft"] == nil {
		return false, nil
	}
	game := quiltObject(fields["minecraft"])
	if game == nil {
		return false, bad
	}
	if game["environment"] == nil {
		return false, nil
	}
	var side string
	if json.Unmarshal(game["environment"], &side) != nil {
		return false, bad
	}
	switch side {
	case "client":
		return true, nil
	case "*", "server", "dedicated_server":
		return false, nil
	}
	return false, bad
}
