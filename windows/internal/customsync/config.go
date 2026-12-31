package customsync

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Version c1 assigns a permanent position to each switch. A missing key stays
// absent so that the receiving mod can supply its own default. No file names,
// JSON, strings, numbers or arbitrary keys ever cross the community boundary.
const configPrefix = ".c1."
const configBits = 12

var configSchemas = []struct {
	file, project string
	fields        []string
}{
	{"modmenu.json", "mOgUt4GM", []string{
		"compact_list", "show_libraries", "count_libraries", "count_children", "translate_names", "translate_descriptions",
	}},
	{"sodium-options.json", "AANobbMI", []string{
		"quality.enable_vignette", "performance.animate_only_visible_textures", "performance.use_entity_culling",
		"performance.use_fog_occlusion", "performance.use_block_face_culling", "performance.always_defer_chunk_updates",
	}},
}

// ClientConfig is the exact projection shown at both ends of the invitation.
// Neither path nor contents can be supplied by the page.
type ClientConfig struct {
	File, JSON string
	bits       string
}

func configFromBits(index int, bits string) ClientConfig {
	schema := configSchemas[index]
	out := map[string]any{}
	for i, key := range schema.fields {
		if bits[i] == '0' {
			continue
		}
		target := out
		if section, sub, ok := strings.Cut(key, "."); ok {
			if out[section] == nil {
				out[section] = map[string]any{}
			}
			target = out[section].(map[string]any)
			key = sub
		}
		target[key] = bits[i] == '2'
	}
	if len(out) == 0 {
		return ClientConfig{}
	}
	raw, _ := json.Marshal(out)
	return ClientConfig{File: schema.file, JSON: string(raw), bits: bits}
}

// readClientConfig opens only the known file in the working Prism profile.
// An unavailable, linked, large or malformed file is never offered.
func readClientConfig(mods string, index int) ClientConfig {
	dir := filepath.Join(filepath.Dir(mods), "config")
	info := scanDirectory(dir)
	if info == nil {
		return ClientConfig{}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ClientConfig{}
	}
	defer root.Close()
	if got, e := root.Stat("."); e != nil || !scanSame(info, got) {
		return ClientConfig{}
	}
	schema := configSchemas[index]
	f, size, err := OpenLocalFile(root, schema.file, 64<<10)
	if err != nil {
		return ClientConfig{}
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, size+1))
	var src map[string]any
	if err != nil || int64(len(raw)) != size || json.Unmarshal(raw, &src) != nil {
		return ClientConfig{}
	}
	bits := bytes.Repeat([]byte{'0'}, len(schema.fields))
	for i, key := range schema.fields {
		fields := src
		if section, sub, ok := strings.Cut(key, "."); ok {
			fields, _ = src[section].(map[string]any)
			key = sub
		}
		if v, ok := fields[key].(bool); ok {
			bits[i] = '1'
			if v {
				bits[i] = '2'
			}
		}
	}
	return configFromBits(index, string(bits))
}

func configMod(matches []Match, index int) bool {
	return slices.ContainsFunc(matches, func(m Match) bool {
		return m.ProjectID == configSchemas[index].project && m.Side != "unsupported"
	})
}

func (r *ProfileReview) loadConfigs() {
	for i, schema := range configSchemas {
		if !configMod(r.matches, i) && !slices.ContainsFunc(r.extras, func(e profileExtra) bool { return e.ID != "" && e.match.ProjectID == schema.project }) {
			continue
		}
		if c := readClientConfig(r.profile.dir, i); c.File != "" {
			r.configs = append(r.configs, c)
		}
	}
}

func (r *ProfileReview) Configs() []ClientConfig { return slices.Clone(r.configs) }

func (r *ProfileReview) selectConfigs(names []string, matches []Match) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	left := len(names)
	var bits string
	for i, schema := range configSchemas {
		if !slices.Contains(names, schema.file) {
			bits += strings.Repeat("0", len(schema.fields))
			continue
		}
		if !configMod(matches, i) {
			return "", errors.New("Include the matching client mod or uncheck its settings.")
		}
		c := readClientConfig(r.profile.dir, i)
		if c.File == "" || !slices.Contains(r.configs, c) {
			return "", configChanged
		}
		bits += c.bits
		left--
	}
	if left != 0 || len(bits) != configBits {
		return "", invalidManifest
	}
	return configPrefix + bits, nil
}

var configChanged = errors.New("The selected client settings changed. Start the mod check over and review them again.")

func splitConfigs(manifest string) (string, []ClientConfig, error) {
	mods, bits, ok := strings.Cut(manifest, configPrefix)
	if !ok {
		return mods, nil, nil
	}
	if len(bits) != configBits || strings.Trim(bits, "012") != "" || strings.Trim(bits, "0") == "" {
		return "", nil, invalidManifest
	}
	var configs []ClientConfig
	for i, schema := range configSchemas {
		n := len(schema.fields)
		if c := configFromBits(i, bits[:n]); c.File != "" {
			configs = append(configs, c)
		}
		bits = bits[n:]
	}
	return mods, configs, nil
}

// ManifestConfigs is for the local summary after digest verification.
func ManifestConfigs(manifest string) []ClientConfig {
	_, configs, _ := splitConfigs(manifest)
	return configs
}

func configIndex(file string) int {
	for i, schema := range configSchemas {
		if schema.file == file {
			return i
		}
	}
	return -1
}

// Build client overrides only from the independently resolved projects and
// local schema. The underlying GH2 archive and its manual-import policy stay
// untouched. The result is used only inside the invitation installer.
func withClientConfigs(archive []byte, configs []ClientConfig, matches []Match) ([]byte, error) {
	if len(configs) == 0 {
		return archive, nil
	}
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, invalidManifest
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, f := range z.File {
		if w.Copy(f) != nil {
			return nil, invalidManifest
		}
	}
	for _, c := range configs {
		i := configIndex(c.File)
		if i < 0 || !configMod(matches, i) {
			return nil, invalidManifest
		}
		f, err := w.Create("client-overrides/config/" + c.File)
		if err != nil {
			return nil, err
		}
		if _, err = io.WriteString(f, c.JSON); err != nil {
			return nil, err
		}
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
