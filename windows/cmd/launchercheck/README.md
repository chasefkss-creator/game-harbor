# Independent launcher preparation check

This development command downloads official vanilla Minecraft Java Edition client and library files to a dedicated Game Harbor cache. It verifies Mojang’s published checksums and counts distinct assets in the verified index. No game or library code runs. No sign-in, Prism files or account tokens are used.

From the `windows` Go module on an x64 Windows or Linux machine, run

```sh
go run ./cmd/launchercheck -version 1.12.2 -environment
go run ./cmd/launchercheck -version latest-release -platform windows
go run ./cmd/launchercheck -version 1.12.2 -files
go test ./internal/launcher
```

The target defaults to the local OS. The command prints JSON after verification. The reported sizes are totals for the selected version, including files already cached. Asset bytes describe the remaining asset set. By default the command fetches the asset index only. With `-files`, it downloads and verifies all required asset objects into the standard assets layout. It reuses objects shared across versions and retries only files that are missing or corrupt. A second run rechecks the release list and cached files, reusing good files and replacing corrupt entries. Each file is published only after verification.

The cache is under the user cache directory in `GameHarbor/launcher`. Keep it outside the app distribution. With `-environment`, Harbor installs and rechecks the matching official Java runtime in this cache, assembles the classpath and checks legacy native libraries in a temporary directory. The check removes the temporary directory on success. No Java process starts. The `-files` option includes game asset downloads. The CLI never starts Minecraft. Normal desktop builds retain Prism. See the [Mojang access notes](../../../docs/mojang-access.md) for the gated desktop trial and its remaining live tests.
