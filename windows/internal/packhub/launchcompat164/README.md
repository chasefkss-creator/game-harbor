# LaunchCompat164

Vanilla Overhaul 1.1.5b uses Forge 9.11.1.965 and LaunchWrapper 1.8. Forge
sorts the list of tweaks while LaunchWrapper is iterating over it. Java 8's
`ArrayList.sort` invalidates the iterator and startup fails at `Launch.java:114`.

This core plugin gives Forge an `AbstractList` view of the original list.
The default list sort writes the sorted elements back using `set`, preserving
LaunchWrapper's iterator. The plugin runs only inside the instance. It has
no network or filesystem access in its code. Packhub separately turns off
two version checks that try to parse a parked domain's HTML as an integer.

## Rebuild

Run these Bash commands here with Prism's Microsoft OpenJDK 25.0.5.1+2
on PATH. Set `libs` to the Prism libraries directory if needed. The two
dependencies are compile-time inputs from the original Prism profile.
Only the plugin class and manifest go into the JAR.

```bash
set -eu
libs="${libs:-$HOME/.local/share/PrismLauncher/libraries}"
forge="$libs/net/minecraftforge/forge/1.6.4-9.11.1.965/forge-1.6.4-9.11.1.965-universal.jar"
launch="$libs/net/minecraft/launchwrapper/1.8/launchwrapper-1.8.jar"
printf '%s  %s\n' \
  72a0eb2d239a878ba0ef5c0d2a8e78ef162580e3ab285eb79fb995981d1c06c8 "$forge" \
  f4b9f75b1d7db46da3e6ab773e11fcab723a5998680c685aea04e3efde39f8c4 "$launch" | sha256sum -c -
out=$(mktemp -d -p "$HOME/.cache/ai-build-tmp")
trap 'rm -rf "$out"' EXIT
javac --release 8 -proc:none -classpath "$forge:$launch" -d "$out" TweakList.java
mkdir -p "$out/META-INF"
printf 'Manifest-Version: 1.0\r\nFMLCorePlugin: harbor.compat.TweakList\r\n\r\n' > "$out/META-INF/MANIFEST.MF"
jar --create --file "$out/LaunchCompat164.jar" --date=2026-01-01T00:00:00Z \
  --no-compress --no-manifest -C "$out" META-INF/MANIFEST.MF -C "$out" harbor/compat/TweakList.class
cmp LaunchCompat164.jar "$out/LaunchCompat164.jar"
```
