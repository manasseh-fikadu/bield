#!/usr/bin/env bash
# Use the same package names and checksums for CI and tagged releases.
set -euo pipefail

go run ./agent/openwrt "${1:?expected a version without the v prefix}"
cd agent/openwrt

# Use Alpine's apk-tools v3 without installing it on the runner. Only the
# package directory is visible to the container, and it is read-only.
image=alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
for package in bield-agent luci-app-bield; do
  docker run --rm --network none -v "$PWD:/src:ro" -w /tmp "$image" \
    sh /src/apk.sh "$package" "$1" > "$package.apk"
done
sha256sum {bield-agent,luci-app-bield}.{ipk,apk} > openwrt-checksums.txt
