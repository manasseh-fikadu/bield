#!/bin/sh
# Builds IronRDP's WebAssembly client (crates/ironrdp-web) at IRONRDP_COMMIT,
# in Docker with the Rust toolchain IronRDP pins, into
# web/src/lib/desktop/ironrdp. IronRDP publishes no npm package of it, so the
# build is committed. The first build takes about five minutes.
set -eu

IRONRDP_COMMIT=84fcb0008ca559825201fb22c122c293a00192d5
WASM_PACK_VERSION=0.15.1

DOCKER=${DOCKER:-docker}
out=$(cd "$(dirname "$0")/.." && pwd)/src/lib/desktop/ironrdp
work=${IRONRDP_WORK:-${XDG_CACHE_HOME:-$HOME/.cache}/bield-ironrdp}
src=$work/IronRDP

mkdir -p "$work/cargo"
if [ ! -d "$src/.git" ]; then
	git clone --quiet https://github.com/Devolutions/IronRDP.git "$src"
fi
if ! git -C "$src" cat-file -e "$IRONRDP_COMMIT^{commit}" 2>/dev/null; then
	git -C "$src" fetch --quiet origin
fi
git -C "$src" checkout --quiet --detach "$IRONRDP_COMMIT"
toolchain=$(sed -n 's/^channel = "\(.*\)"/\1/p' "$src/rust-toolchain.toml")

# shellcheck disable=SC2016 # The script runs in the container, with its variables.
$DOCKER run --rm \
	-v "$src:/src" -v "$work/cargo:/usr/local/cargo/registry" \
	-e WASM_PACK_VERSION="$WASM_PACK_VERSION" -e OWNER="$(id -u):$(id -g)" \
	-w /src/crates/ironrdp-web "rust:$toolchain-bookworm" sh -eu -c '
		curl -fsSL --max-time 120 "https://github.com/wasm-bindgen/wasm-pack/releases/download/v$WASM_PACK_VERSION/wasm-pack-v$WASM_PACK_VERSION-x86_64-unknown-linux-musl.tar.gz" |
			tar xz -C /tmp
		rustup target add wasm32-unknown-unknown
		/tmp/wasm-pack-*/wasm-pack build --release --target web
		chown -R "$OWNER" /src/target pkg /usr/local/cargo/registry
	'

pkg=$src/crates/ironrdp-web/pkg
# svelte-check would check the generated JavaScript; its .d.ts has the types.
{
	echo '// @ts-nocheck'
	cat "$pkg/ironrdp_web.js"
} >"$out/ironrdp_web.js"
cp "$pkg/ironrdp_web.d.ts" "$pkg/ironrdp_web_bg.wasm" "$src/LICENSE-MIT" "$src/LICENSE-APACHE" "$out/"
echo "$IRONRDP_COMMIT" >"$out/COMMIT"
ls -l "$out"
