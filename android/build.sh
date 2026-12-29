#!/usr/bin/env bash
# Run from any working directory. Keep the signing directory for future updates.
set -euo pipefail
umask 077
export LC_ALL=C.UTF-8 TZ=UTC
cd -- "$(dirname -- "$0")"
app=$PWD
sdk=${ANDROID_SDK_ROOT:-$HOME/.cache/mntv-sdk}
tools="$sdk/build-tools/35.0.0"
jar="$sdk/platforms/android-36/android.jar"
llvm="${ANDROID_NDK_HOME:-$sdk/ndk/29.0.14206865}/toolchains/llvm/prebuilt/linux-x86_64/bin"
export JAVA_HOME="${JAVA_HOME:-/usr/lib/jvm/java-21-openjdk}"
export PATH="$JAVA_HOME/bin:$PATH"
# CachyOS has a system JRE and a Java 21 compiler bundled with Prism.
if ! command -v javac >/dev/null; then
    export PATH="$PATH:$HOME/.local/share/PrismLauncher/java/java-runtime-delta/bin"
fi
go="${GO_BIN:-$HOME/.local/go1.27.5/bin/go}"
keys="${HARBOR_ANDROID_SIGNING_DIR:-$HOME/.local/share/game-harbor-android-signing}"
[[ "$keys" = /* && ! -L "$keys" ]] || { echo 'Use an absolute private signing directory.' >&2; exit 1; }
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work"/{assets,gen,classes,dex}
cp -R assets/. "$work/assets/"
cp ../windows/internal/social/{panel.html,community.js} ../windows/cmd/harbor/art.js "$work/assets/"

"$tools/aapt2" compile --dir res -o "$work/resources.zip"
"$tools/aapt2" link -I "$jar" --manifest AndroidManifest.xml \
    -A "$work/assets" --java "$work/gen" -o "$work/app.apk" "$work/resources.zip"
find src "$work/gen" -name '*.java' -print0 | sort -z | xargs -0 javac \
    -encoding UTF-8 -source 8 -target 8 -bootclasspath "$jar:$tools/core-lambda-stubs.jar" -g:none -d "$work/classes"
find "$work/classes" -name '*.class' -print0 | sort -z | xargs -0 "$tools/d8" \
    --lib "$jar" --release --min-api 26 --output "$work/dex"

build_native() (
    cd "$app/../windows"
    mkdir -p "$work/lib/$1"
    GOOS=android CGO_ENABLED=1 GOARCH="$2" CC="$llvm/$3-linux-android26-clang" \
        "$go" build -mod=readonly -buildvcs=false -trimpath -buildmode=c-shared \
        -ldflags='-s -w -extldflags=-Wl,-z,max-page-size=16384' \
        -o "$work/lib/$1/libharbor.so" ./cmd/androidcommunity
)
build_native arm64-v8a arm64 aarch64
build_native x86_64 amd64 x86_64

# Normalize ZIP metadata and include only the runtime artifacts, never the Go headers.
python3 - "$work" <<'PY'
import pathlib, sys, zipfile
root = pathlib.Path(sys.argv[1])
with zipfile.ZipFile(root/'app.apk','a') as apk:
    for f in sorted((root/'dex').glob('classes*.dex')):
        apk.writestr(zipfile.ZipInfo(f.name), f.read_bytes())
    for abi in ('arm64-v8a','x86_64'):
        name = 'lib/' + abi + '/libharbor.so'
        apk.writestr(zipfile.ZipInfo(name), (root/name).read_bytes(), zipfile.ZIP_DEFLATED)
PY
"$tools/zipalign" -f -P 16 4 "$work/app.apk" "$work/aligned.apk"

# Create a unique preview identity once. Never replace an incomplete key pair.
mkdir -p "$keys"
[[ -O "$keys" && $(stat -c %a "$keys") == 700 ]] || { echo 'Signing directory must be owner-only (0700).' >&2; exit 1; }
exec 9>"$keys/build.lock"
flock 9
store="$keys/harbor-preview.p12"
pass="$keys/harbor-preview.pass"
if [[ ! -e "$store" && ! -e "$pass" ]]; then
    openssl rand -hex 32 >"$pass"
    keytool -genkeypair -keystore "$store" -storetype PKCS12 -storepass:file "$pass" \
        -alias harbor-preview -keyalg RSA -keysize 3072 -validity 10000 -dname 'CN=Game Harbor Android Preview'
fi
for f in "$store" "$pass"; do
    [[ -f "$f" && -O "$f" && ! -L "$f" && $(stat -c %a "$f") == 600 ]] || {
        echo 'Missing or insecure preview signing files. Restore from private backup.' >&2; exit 1; }
done
"$tools/apksigner" sign --ks "$store" --ks-key-alias harbor-preview --ks-pass "file:$pass" \
    --v4-signing-enabled false --out "$work/signed.apk" "$work/aligned.apk"
"$tools/apksigner" verify --verbose "$work/signed.apk"
"$tools/zipalign" -c -P 16 4 "$work/signed.apk"
mkdir -p out
apk=out/Game-Harbor-Android-Preview-3.apk
install -m 644 "$work/signed.apk" "$apk.tmp"
mv -f "$apk.tmp" "$apk"
sha256sum "$apk"
