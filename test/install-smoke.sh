#!/bin/sh
set -eu

asset=$1
case "${asset##*/}" in
    termihomo-android-*) member=termihomo-android-arm64; export TERMUX_VERSION=smoke ;;
    *) member=termihomo ;;
esac
fixture=$(mktemp -d)
trap 'find "$fixture" -depth -delete' EXIT
export TERMIHOMO_TEST_FIXTURE="$fixture"
export TERMIHOMO_INSTALL_DIR="$fixture/install"
cp "$asset" "$fixture/"
mkdir "$fixture/bin"
cat > "$fixture/bin/curl" <<'MOCK'
#!/bin/sh
set -eu
mode=$1
shift
while [ "$#" -gt 0 ]; do
    case "$1" in
        --connect-timeout|--max-time|--retry|-o|-w) shift 2 ;;
        *) break ;;
    esac
done
case "$mode" in
    -fsSL)
        case "$1" in */releases/download/v1.2.3/*) ;; *) exit 1 ;; esac
        test "$2" = -o
        cp "$TERMIHOMO_TEST_FIXTURE/${1##*/}" "$3" ;;
    *)
        test "$1" = 'https://github.com/Nyakooo/termihomo/releases/latest'
        printf '%s' "https://github.com/Nyakooo/termihomo/releases/tag/${TEST_TAG:-v1.2.3}"
        ;;
esac
MOCK
chmod +x "$fixture/bin/curl"
export PATH="$fixture/bin:$PATH"
if [ "$member" = termihomo-android-arm64 ]; then
    # The release runner stages the Android artifact without executing it.
    cat > "$fixture/bin/uname" <<'MOCK'
#!/bin/sh
case "$1" in
    -s) printf 'Linux\n' ;;
    -m) printf 'aarch64\n' ;;
    *) exit 1 ;;
esac
MOCK
    chmod +x "$fixture/bin/uname"
fi
write_sums() (
    cd "$fixture"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "${asset##*/}" > SHA256SUMS
    else
        shasum -a 256 "${asset##*/}" > SHA256SUMS
    fi
)
write_sums
sh ./install.sh
tar -xOzf "$asset" "$member" > "$fixture/expected"
cmp "$fixture/expected" "$TERMIHOMO_INSTALL_DIR/termihomo"
installer=$PWD/install.sh
(
    cd "$fixture"
    mkdir -p other/relative
    export CDPATH="$fixture/other" TERMIHOMO_INSTALL_DIR=relative
    sh "$installer"
    cmp expected relative/termihomo
    test ! -e other/relative/termihomo
)
expect_failure() {
    if sh ./install.sh; then
        printf 'Installer accepted %s\n' "$1" >&2
        exit 1
    fi
    cmp "$fixture/expected" "$TERMIHOMO_INSTALL_DIR/termihomo"
}

for tag in v01.2.3 v1.02.3 v1.2.03 v18446744073709551616.0.0 V1.2.3; do
    TEST_TAG="$tag" expect_failure "$tag" 2>"$fixture/error"
    grep -q 'did not return a stable' "$fixture/error"
done
mv "$fixture/SHA256SUMS" "$fixture/original"
expect_failure 'a missing checksum file'
cat "$fixture/original" "$fixture/original" > "$fixture/SHA256SUMS"
expect_failure 'duplicate checksums'
mv "$fixture/original" "$fixture/SHA256SUMS"
printf 'invalid binary' > "$fixture/${asset##*/}"
expect_failure 'a checksum mismatch'
write_sums
expect_failure 'a corrupt archive'
