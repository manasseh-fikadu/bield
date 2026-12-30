#!/usr/bin/env bash
# Builds bield-desktop in Docker for this machine's processor, and packs it in
# dist-desktop as Bield installs it: desktop-archive.sh VERSION, such as 1.0.0.
# x264's source goes next to it, which its licence asks for.
set -euo pipefail
cd "$(dirname "$0")/../.."

version=${1:?the version, such as 1.0.0}
read -r -a docker <<<"${DOCKER:-docker}"
case $(uname -m) in
x86_64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*)
  echo "bield-desktop isn't built for $(uname -m)" >&2
  exit 1
  ;;
esac

out=dist-desktop
rm -rf "$out/build"
mkdir -p "$out/build"
"${docker[@]}" build -f cmd/bield-desktop/Dockerfile --build-arg "VERSION=$version" --output "$out/build" .
said=$("$out/build/bield-desktop" -version)
if [ "$said" != "$version" ]; then
  echo "bield-desktop says it's $said, not $version" >&2
  exit 1
fi
mv "$out/build/x264-source.tar.gz" "$out/x264-source.tar.gz"
tar -C "$out/build" --owner=0 --group=0 --numeric-owner -czf "$out/bield-desktop-$version-linux-$arch.tar.gz" \
  bield-desktop LICENSE LICENSE-x264
rm -rf "$out/build"
ls -l "$out"
