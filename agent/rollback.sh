#!/bin/bash
# SPDX-License-Identifier: MIT
# Puts back the version of the Bield agent from before its last update, for the
# current user. The agent keeps its secret. The hub serves this script to anyone.
set -euo pipefail

__LAYOUT__

if [ ! -f "$PREVIOUS" ]; then
  echo "There's no earlier version of $(id -un)'s agent on this machine to go back to." >&2
  exit 1
fi
NEW=$(version_of "$AGENT")
OLD=$(version_of "$PREVIOUS")

# The earlier version stays until the end, so this can run again if it's cut short.
cp -p "$AGENT" "$AGENT.new"
cp -p "$PREVIOUS" "$AGENT.old"
mv -f "$AGENT.old" "$AGENT"
echo "Sending a heartbeat with version $OLD ..."
if ! /bin/bash "$AGENT" --once; then
  mv -f "$AGENT.new" "$AGENT"
  echo "Version $OLD's heartbeat failed, so version $NEW stays. Fix what it says above, and go back again." >&2
  exit 1
fi
restart_agent
rm -f "$PREVIOUS" "$AGENT.new"
echo "Done. The agent is back on version $OLD."
