#!/usr/bin/env bash
# Use the same package names and checksums for CI and tagged releases.
set -euo pipefail

go run ./agent/openwrt "${1:?expected a version without the v prefix}"
cd agent/openwrt
sha256sum bield-agent.ipk luci-app-bield.ipk > openwrt-checksums.txt
