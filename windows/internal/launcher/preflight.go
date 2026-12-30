package launcher

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

// Preflight describes dependencies, not a launch authorization. No client
// executable or credentials are exposed to callers of this operation.
type Preflight struct {
	AssetsVerified   bool      `json:"assetsVerified"`
	JavaVerified     bool      `json:"javaVerified"`
	ClasspathEntries int       `json:"classpathEntries,omitempty"`
	Version          string    `json:"version"`
	JavaMajor        int       `json:"javaMajor"`
	Platform         string    `json:"platform"`
	Assets           AssetPlan `json:"assets"`
	Libraries        int       `json:"libraries"`
	LibraryBytes     int64     `json:"libraryBytes"`
}

// PrepareRelease verifies the vanilla client, libraries and indexes, without running code.
func PrepareRelease(ctx context.Context, cache, version, platform, arch string) (Preflight, error) {
	return prepare(ctx, cache, version, platform, arch, false, false)
}

// CheckEnvironment also downloads a verified Java runtime and verifies the
// classpath and extracted native libraries. No binaries are executed.
func CheckEnvironment(ctx context.Context, cache, version, platform, arch string) (Preflight, error) {
	return prepare(ctx, cache, version, platform, arch, true, false)
}

// PrepareFiles also downloads the complete asset set without running the game.
func PrepareFiles(ctx context.Context, cache, version, platform, arch string) (Preflight, error) {
	return prepare(ctx, cache, version, platform, arch, true, true)
}

func prepare(ctx context.Context, cache, version, platform, arch string, environment, full bool) (Preflight, error) {
	if cache == "" {
		return Preflight{}, fmt.Errorf("choose a launcher cache")
	}
	var err error
	cache, err = filepath.Abs(cache)
	if err != nil {
		return Preflight{}, err
	}
	if (platform != "linux" && platform != "windows") || arch != "amd64" {
		return Preflight{}, fmt.Errorf("unsupported launcher platform %q", platform+"/"+arch)
	}
	c, err := PrepareClient(ctx, cache, version)
	if err != nil {
		return Preflight{}, err
	}
	assets, err := planAssets(ctx, cache, c.metadata)
	if err != nil {
		return Preflight{}, err
	}
	report := Preflight{Version: c.VersionID, JavaMajor: c.JavaMajor, Platform: platform + "/" + arch, Assets: assets}
	files, err := PlanLibraries(c.metadata, platform, arch)
	if err != nil {
		return Preflight{}, err
	}
	if len(files) == 0 || len(files) > 512 {
		return Preflight{}, fmt.Errorf("unexpected Minecraft library count %d", len(files))
	}
	report.Libraries = len(files)
	for _, file := range files {
		report.LibraryBytes += file.Size
	}
	if report.LibraryBytes > 2<<30 {
		return Preflight{}, fmt.Errorf("libraries exceed launcher size limit")
	}
	if err := provisionLibraries(ctx, cache, files, http.DefaultTransport); err != nil {
		return Preflight{}, err
	}
	if environment {
		if err := provisionLogging(ctx, cache, c, files, http.DefaultTransport); err != nil {
			return Preflight{}, err
		}
		cp, err := PrepareClasspath(ctx, cache, c, platform, arch)
		if err != nil {
			return Preflight{}, fmt.Errorf("prepare classpath: %w", err)
		}
		report.ClasspathEntries = len(cp.Entries)
		if cp.NativesDir != "" {
			// This check does not launch a client. Release only the fresh extraction.
			if err := os.RemoveAll(cp.NativesDir); err != nil {
				return Preflight{}, err
			}
		}
		_, err = provisionRuntime(ctx, cache, c.metadata, platform, arch, http.DefaultTransport)
		if err != nil {
			return Preflight{}, fmt.Errorf("prepare Java: %w", err)
		}
		report.JavaVerified = true
	}
	if full {
		_, err := provisionAssets(ctx, cache, c)
		if err != nil {
			return Preflight{}, err
		}
		report.AssetsVerified = true
	}
	return report, nil
}

// Only use entries selected by PlanLibraries from verified release metadata.
// The hash, never a publisher path, selects the file in the private cache.
func provisionLibraries(ctx context.Context, cache string, files []LibraryFile, transport http.RoundTripper) error {
	root, err := openCache(cache)
	if err != nil {
		return err
	}
	defer root.Close()
	client := downloadClient(transport)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !objectID.MatchString(file.SHA1) || file.Size <= 0 || file.Size > 512<<20 || file.URL != "https://libraries.minecraft.net/"+file.Path {
			return fmt.Errorf("invalid library reference")
		}
		d := download{Size: file.Size, URL: file.URL, SHA1: file.SHA1}
		if err := cacheDownload(ctx, client, root, file.SHA1+".jar", d, nil); err != nil {
			return fmt.Errorf("verify %s: %w", file.Name, err)
		}
	}
	return nil
}
