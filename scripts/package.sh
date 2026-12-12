#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
project=$(pwd)
python=${PYTHON:-python3}
cache=${GIZLET_BUILD_CACHE:-${TMPDIR:-/tmp}/gizlet-ha-mqtt-build}
mkdir -p "$cache"
stage=$(mktemp -d "$cache/stage.XXXXXX")
trap 'rm -rf "$stage"' EXIT HUP INT TERM
mkdir -p "$stage/bin"
version=$("$python" -c 'import tomllib; print(tomllib.load(open("gizlet.toml","rb"))["version"])')
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.version=$version" -o "$stage/bin/ha-mqtt" ./cmd/ha-mqtt

# Link to a verified Gizlet Runtime 1 library. The package does not ship raylib.
runtime_url=https://gizlet.io/assets/releases/v0.4.45/runtime/gizlet-runtime-1.sqfs
runtime_sha=d1d2471de8a01338f796bed4a9b0ab8a74a40aa3336de06563c8fff34e1637ef
raylib_sha=7a135ffc99a23702bb611976cdfb67901c6118331e66d1950db3f2e8921d1dc7
hash() { "$python" -c 'import hashlib,sys; print(hashlib.file_digest(open(sys.argv[1],"rb"),"sha256").hexdigest())' "$1"; }
library=${GIZLET_RAYLIB_LIB:-$cache/raylib}
mkdir -p "$library"
if [ ! -f "$library/libraylib.so" ]; then
  image=${GIZLET_RUNTIME_IMAGE:-$cache/runtime.sqfs}
  if [ ! -f "$image" ]; then
    curl -fL --retry 3 "$runtime_url" -o "$image.part"
    [ "$(hash "$image.part")" = "$runtime_sha" ] || { echo "Runtime checksum mismatch" >&2; exit 1; }
    mv "$image.part" "$image"
  fi
  [ "$(hash "$image")" = "$runtime_sha" ] || { echo "Runtime checksum mismatch" >&2; exit 1; }
  unsquashfs -cat "$image" lib/libraylib.so.600 > "$library/libraylib.so"
fi
[ "$(hash "$library/libraylib.so")" = "$raylib_sha" ] || { echo "raylib checksum mismatch" >&2; exit 1; }
export GIZLET_RAYLIB_LIB="$library"
zig=${ZIG:-zig}
ziglib=$("$zig" env | "$python" -c 'import json,sys; print(json.load(sys.stdin)["lib_dir"])')
export CC_aarch64_unknown_linux_gnu="$project/scripts/zig-cc"
export CARGO_TARGET_AARCH64_UNKNOWN_LINUX_GNU_LINKER="$project/scripts/zig-cc"
export BINDGEN_EXTRA_CLANG_ARGS_aarch64_unknown_linux_gnu="-isystem \"$ziglib/libc/include/aarch64-linux-gnu\" -isystem \"$ziglib/libc/include/generic-glibc\" -isystem \"$ziglib/libc/include/any-linux-any\""
export CARGO_TARGET_DIR=${CARGO_TARGET_DIR:-$cache/cargo}
cargo_home=${CARGO_HOME:-$HOME/.cargo}
rust_sysroot=$(rustc --print sysroot)
CARGO_ENCODED_RUSTFLAGS=$(printf '%s\037%s\037%s\037%s' \
  "--remap-path-prefix=$project=/src" "--remap-path-prefix=$cargo_home=/cargo" \
  "--remap-path-prefix=$rust_sysroot=/rust" "--remap-path-prefix=$CARGO_TARGET_DIR=/build") \
  cargo build --manifest-path settings/Cargo.toml --release --locked --features gizlet-os --target aarch64-unknown-linux-gnu
cp "$CARGO_TARGET_DIR/aarch64-unknown-linux-gnu/release/ha-mqtt-settings" "$stage/bin/ha-mqtt-settings"
chmod 0755 "$stage/bin/ha-mqtt" "$stage/bin/ha-mqtt-settings"
cargo metadata --manifest-path settings/Cargo.toml --locked --features gizlet-os --filter-platform aarch64-unknown-linux-gnu --format-version 1 > "$cache/cargo-metadata.json"
go list -m -json all > "$cache/go-metadata.json"
"$python" scripts/pack.py pack "$stage" "$cache/go-metadata.json" "$cache/cargo-metadata.json"
