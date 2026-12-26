#!/bin/bash
# SPDX-License-Identifier: MIT
# Has root read the S.M.A.R.T. health of this Linux machine's drives once an hour, so that the
# Bield agent can report it without root. Run it with --remove to undo that. The hub serves this
# script to anyone.
set -euo pipefail

NAME=bield-smart
BIN=/usr/local/lib/$NAME/smart.sh
STATE=/var/lib/$NAME
UNIT=/etc/systemd/system/$NAME

[ "$(uname -s)" = Linux ] || { echo "This is for Linux. On other systems there's nothing to set up." >&2; exit 1; }
[ "$(id -u)" = 0 ] || { echo "Run this as root, with 'sudo bash' in place of 'bash'." >&2; exit 1; }
systemctl show-environment >/dev/null 2>&1 || { echo "Couldn't reach systemd, which runs this once an hour." >&2; exit 1; }

if [ "${1:-}" = --remove ]; then
  systemctl disable --now "$NAME.timer" 2>/dev/null || true
  # It may be reading the drives now, and would write its report after this.
  systemctl stop "$NAME.service" 2>/dev/null || true
  rm -f "$UNIT.timer" "$UNIT.service" "$BIN" "$STATE/report.json" "$STATE/report.json.new"
  rmdir "${BIN%/*}" "$STATE" 2>/dev/null || true
  systemctl daemon-reload
  echo "Removed $NAME. Bield stops showing the health of this machine's drives."
  exit 0
fi

if ! command -v smartctl >/dev/null; then
  echo "This needs smartctl. Install the package smartmontools, such as with 'apt install smartmontools', and run this again." >&2
  exit 1
fi
# Version 7.0 was the first to print JSON.
if ! smartctl --json=g --version >/dev/null 2>&1; then
  echo "This needs smartctl 7.0 or newer, and this machine has $(smartctl --version | sed -n '1s/^smartctl \([0-9.]*\).*/\1/p')." >&2
  exit 1
fi

mkdir -p "${BIN%/*}"
cat > "$BIN.new" <<'BIELD_SMART_EOF'
__SMART_SCRIPT__
BIELD_SMART_EOF
chmod 755 "$BIN.new"
mv -f "$BIN.new" "$BIN"

# It can read and ask the drives, and write its report. It has no network, and sees no one's files.
cat > "$UNIT.service" <<EOF
[Unit]
Description=Read the health of the drives for the Bield agent

[Service]
Type=oneshot
ExecStart=/bin/bash $BIN
StateDirectory=$NAME
StateDirectoryMode=0755
Nice=10
CapabilityBoundingSet=CAP_SYS_RAWIO CAP_SYS_ADMIN
NoNewPrivileges=yes
PrivateNetwork=yes
PrivateTmp=yes
ProtectHome=yes
ProtectSystem=strict
ProtectControlGroups=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
RestrictAddressFamilies=AF_UNIX
RestrictSUIDSGID=yes
EOF
cat > "$UNIT.timer" <<EOF
[Unit]
Description=Read the health of the drives once an hour

[Timer]
OnBootSec=2min
OnUnitActiveSec=1h
RandomizedDelaySec=1min

[Install]
WantedBy=timers.target
EOF
systemctl daemon-reload
systemctl enable "$NAME.timer"
# restart, not start, so that running this again uses the new timer.
systemctl restart "$NAME.timer"
if ! systemctl start "$NAME.service"; then
  echo "The first read failed. 'journalctl -u $NAME' says why. It tries again every hour." >&2
  exit 1
fi

found=$(grep -o '"name":"[^"]*"' "$STATE/report.json" | cut -d '"' -f 4 | tr '\n' ' ' || true)
if [ -n "$found" ]; then
  echo "Done. This machine reports the health of: ${found% }."
else
  echo "Done, but no drive here says how healthy it is. Virtual drives never do, and neither do many USB adapters."
fi
