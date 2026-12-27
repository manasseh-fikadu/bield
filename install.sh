#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Installs Bield on a Linux server that runs systemd, or upgrades it. It sets up
# the bield binary in /usr/local/bin, a bield user, the data directory
# /var/lib/bield and a systemd service. Run it as root:
#
#   curl -fsSL https://raw.githubusercontent.com/manasseh-fikadu/bield/main/install.sh | sudo bash
#
# Run it again to upgrade: it saves a backup first, and the migrations in the
# new version take care of the database. If the new version doesn't start, the
# one before comes back. It also sets up bield-upgrade and bield-rollback,
# services that run the copy of this script from the release when an admin asks
# Bield to install a newer one, or to go back to the one before. To go back by
# hand:
#
#   sudo bash /usr/local/lib/bield/install.sh --rollback
#
# Settings go in the environment of the command, and are kept in
# /etc/bield/bield.env the first time:
#
#   BIELD_VERSION     the release to install, such as v0.1.0 (default: the latest)
#   BIELD_TAILSCALE   "embedded" (default) or "host"
#   BIELD_HOSTNAME    the name of Bield's node on the tailnet in embedded mode
#   BIELD_CONTROL_URL the address of a Headscale server to log in to, in embedded mode
#   BIELD_NETWORK     "tailscale" (default, for Headscale too) or "netbird", for the NetBird
#                     that already runs on this machine
#   BIELD_NETBIRD_URL the address of your own NetBird server (default: NetBird Cloud's)
#   BIELD_NETBIRD_TOKEN
#                     an access token of a NetBird service user with the auditor role
#   BIELD_NETBIRD_SOCKET
#                     the socket of the NetBird daemon (default: /var/run/netbird.sock)
#   BIELD_ADMINS      logins to make admins, separated by commas
#   TS_AUTHKEY        a Tailscale or Headscale auth key, to skip logging Bield in by hand
#
# BIELD_NVIDIA=true lets the service use Nvidia's driver, to read this machine's
# Nvidia GPUs. It's off by default, since someone who takes over Bield could then
# use the driver too. It works on an installed Bield as well, stays on through
# upgrades, and BIELD_NVIDIA=false turns it off again.
#
# BIELD_RELEASES_URL replaces where releases are downloaded from, for a mirror.
set -euo pipefail

RELEASES_URL=${BIELD_RELEASES_URL:-https://github.com/manasseh-fikadu/bield/releases}
BIN=/usr/local/bin/bield
DATA_DIR=/var/lib/bield
ENV_DIR=/etc/bield
ENV_FILE=$ENV_DIR/bield.env
UNIT=/etc/systemd/system/bield.service
NVIDIA_CONF=$UNIT.d/nvidia.conf
LIB_DIR=/usr/local/lib/bield
UPGRADE_UNIT=/etc/systemd/system/bield-upgrade
# Bield makes this file to ask for the latest release, and bield-upgrade.path
# starts bield-upgrade.service when it appears.
UPGRADE_REQUEST=$DATA_DIR/upgrade-requested
# The same for going back, with bield-rollback.path and .service.
ROLLBACK_UNIT=/etc/systemd/system/bield-rollback
ROLLBACK_REQUEST=$DATA_DIR/rollback-requested
# Only root writes here: how an upgrade is going, for Bield to show, and what
# it replaced, to go back to.
STATE_DIR=/var/lib/bield-upgrade
PREVIOUS=$STATE_DIR/previous
# How many backups from earlier upgrades to keep.
KEEP_BACKUPS=5

# How many seconds a new version gets to update the database and start.
START_TIMEOUT=3600
# How many of them it gets to answer, once the database is ready.
READY_TIMEOUT=300

work=
failed=
# Set once this run changes Bield's version, with where it comes from and goes.
tracking=
# Whether Bield answered before this run stopped it: yes, no, or nothing if
# it's too old to say.
answered=
action=upgrade
from=
to=
started=$(date +%s)

say() { printf '%s\n' "$*"; }
die() {
  failed=$*
  printf 'install.sh: %s\n' "$*" >&2
  exit 1
}

# Says what this run does now, or how it ended and why. If it can't, such as on
# a full disk, that's no reason to stop.
step() {
  [ -n "$tracking" ] || return 0
  {
    printf 'action=%s\nfrom=%s\nto=%s\nstep=%s\nstarted=%s\nupdated=%s\nerror=%s\n' \
      "$action" "$from" "$to" "$1" "$started" "$(date +%s)" \
      "$(printf '%s' "${2-}" | tr '\n' ' ' | cut -c 1-500)" >"$STATE_DIR/status.new" &&
      chmod 0644 "$STATE_DIR/status.new" &&
      mv -f "$STATE_DIR/status.new" "$STATE_DIR/status"
  } 2>/dev/null || true
}

finish() {
  local code=$?
  [ -z "$work" ] || rm -rf "$work"
  [ "$code" -eq 0 ] || step failed "${failed:-install.sh stopped with status $code}"
}
trap finish EXIT

# Makes STATE_DIR, and keeps a second run from changing things under this one.
lock() {
  install -d -m 0755 "$STATE_DIR"
  exec 9>"$STATE_DIR/lock"
  ! command -v flock >/dev/null || flock -n 9 ||
    die "another install, upgrade or rollback of Bield is running"
}

# Prints the version of the database and the one that the bield at $1 uses, or
# nothing if that bield is too old to say.
schemas() {
  local out
  out=$(runuser -u bield -- env BIELD_DATA_DIR="$DATA_DIR" "$1" schema 2>/dev/null) || return 0
  [[ $out =~ ^[0-9]+\ [0-9]+$ ]] || return 0
  say "$out"
}

# Prints what Bield tells systemd it's doing: "Running at <url>" once it answers.
bield_status() { systemctl show -p StatusText --value bield 2>/dev/null; }

# Sets $answered.
note_status() {
  case $(bield_status) in
    Running*) answered=yes ;;
    ?*) answered=no ;;
  esac
}

# The units this script makes, but for nvidia.conf, which is a setting.
units() {
  printf '%s\n' "$UNIT" "$UPGRADE_UNIT".{path,service} "$ROLLBACK_UNIT".{path,service}
}

# Keeps the installed version, to go back to, now that $backup has its data.
keep_previous() {
  local unit
  rm -rf "$PREVIOUS.new"
  install -d -m 0755 "$PREVIOUS.new" "$PREVIOUS.new/units"
  install -m 0755 "$BIN" "$PREVIOUS.new/bield"
  [ ! -e "$LIB_DIR/install.sh" ] || install -m 0755 "$LIB_DIR/install.sh" "$PREVIOUS.new/install.sh"
  for unit in $(units); do
    [ ! -e "$unit" ] || install -m 0644 "$unit" "$PREVIOUS.new/units/${unit##*/}"
  done
  printf 'version=%s\nreplaced_by=%s\nschema=%s\nbackup=%s\nat=%s\n' \
    "$installed" "$version" "$db_schema" "$backup" "$(date +%s)" >"$PREVIOUS.new/info"
  chmod 0644 "$PREVIOUS.new/info"
  forget_previous
  mv "$PREVIOUS.new" "$PREVIOUS"
}

# In one move, so a run cut short never leaves half of a version to go back to.
forget_previous() {
  [ -e "$PREVIOUS" ] || return 0
  rm -rf "$PREVIOUS.old"
  mv "$PREVIOUS" "$PREVIOUS.old"
  rm -rf "$PREVIOUS.old"
}

# Prints a line of what keep_previous wrote.
previous() { sed -n "s/^$1=//p" "$PREVIOUS/info" 2>/dev/null | head -n 1; }

# Puts the version in PREVIOUS back, with the database from its backup if it
# can't read the one there is now. That one is set aside, not deleted. If it
# can't, $failed says why. Running it again after it was cut short works, and
# since it's called in a condition, bash doesn't stop it at an error by itself.
put_back() {
  local db schema backup unit name
  failed="couldn't stop Bield"
  systemctl stop bield || return 1
  schema=$(previous schema)
  backup=$(previous backup)
  read -r db _ <<<"$(schemas "$BIN")"
  if [ -z "$schema" ] || [ "$db" != "$schema" ]; then
    failed="the backup from before the upgrade is gone"
    [ -n "$backup" ] && [ -f "$backup" ] || return 1
    say "Putting the database from before the upgrade back ..."
    failed="couldn't put back the database from $backup"
    # As the bield user, who can write to everything here. There's a database at
    # every moment, and the ones set aside since the upgrade all stay, in case
    # this is cut short and runs again.
    # shellcheck disable=SC2016 # The inner bash expands these.
    runuser -u bield -- bash -c '
      set -eu
      cd "$1"
      rm -rf backups/.restoring
      mkdir -m 0700 backups/.restoring
      tar -xzf "$2" -C backups/.restoring bield.db
      mkdir -m 0700 -p "backups/$3"
      [ ! -e bield.db ] || ln -f bield.db "backups/$3/bield.db"
      for f in bield.db-wal bield.db-shm; do
        [ ! -e "$f" ] || mv -f "$f" "backups/$3/"
      done
      mv -f backups/.restoring/bield.db bield.db
      rmdir backups/.restoring
      find backups -maxdepth 1 -name "undone-*" ! -newer "$4" -exec rm -rf {} +
    ' bash "$DATA_DIR" "$backup" "undone-$(date +%Y%m%d-%H%M%S)" "$PREVIOUS/info" || return 1
  fi

  failed="couldn't put $(previous version) back"
  install -m 0755 "$PREVIOUS/bield" "$BIN.new" || return 1
  mv -f "$BIN.new" "$BIN" || return 1
  if [ -e "$PREVIOUS/install.sh" ]; then
    install -d -m 0755 "$LIB_DIR" || return 1
    install -m 0755 "$PREVIOUS/install.sh" "$LIB_DIR/install.sh.new" || return 1
    mv -f "$LIB_DIR/install.sh.new" "$LIB_DIR/install.sh" || return 1
  else
    rm -rf "$LIB_DIR"
  fi
  for unit in $(units); do
    name=${unit##*/}
    if [ -e "$PREVIOUS/units/$name" ]; then
      install -m 0644 "$PREVIOUS/units/$name" "$unit" || return 1
    elif [ -e "$unit" ]; then
      case $name in *.path) systemctl disable --now "$name" 2>/dev/null ;; esac
      rm -f "$unit"
    fi
  done
  failed="couldn't start $(previous version)"
  systemctl daemon-reload || return 1
  step start
  systemctl enable --quiet bield || return 1
  systemctl restart bield || return 1
  for unit in "$UPGRADE_UNIT.path" "$ROLLBACK_UNIT.path"; do
    [ ! -e "$unit" ] || systemctl enable --quiet --now "${unit##*/}" || return 1
  done
  wait_for_bield || return 1
  failed=
  forget_previous
}

# Waits until Bield has updated its database, answers, and has kept running for
# a few seconds. It fails if Bield doesn't start, once systemd has tried it a
# few times. One that runs and doesn't answer may be waiting for someone to log
# it in, or for the network, so that's only a failure with --answer.
wait_for_bield() {
  local db latest pid last='' stable=0 down=0 told='' restarts patience=$READY_TIMEOUT deadline=$((SECONDS + START_TIMEOUT))
  read -r db latest <<<"$(schemas "$BIN")"
  if [ -z "$latest" ]; then
    sleep 3
    read -r db latest <<<"$(schemas "$BIN")"
  fi
  if [ -z "$latest" ]; then
    systemctl is-active --quiet bield
    return
  fi
  [ "$answered" != no ] || patience=5
  while [ "$SECONDS" -lt "$deadline" ]; do
    sleep 1
    restarts=$(systemctl show -p NRestarts --value bield 2>/dev/null)
    if [ "${restarts:-0}" -ge 2 ] || [ "$down" -ge 15 ] || systemctl is-failed --quiet bield; then
      return 1
    fi
    if ! systemctl is-active --quiet bield; then
      down=$((down + 1)) stable=0
      continue
    fi
    if [ "$db" != "$latest" ]; then
      [ -n "$told" ] || say "Bield is updating its database. That can take a few minutes with a lot of history."
      told=1
      read -r db latest <<<"$(schemas "$BIN")"
      continue
    fi
    pid=$(systemctl show -p MainPID --value bield)
    if [ "$pid" = "$last" ]; then stable=$((stable + 1)); else stable=0; fi
    last=$pid
    [ "$stable" -ge 5 ] || continue
    case $(bield_status) in Running*) return 0 ;; esac
    if [ "$stable" -ge "$patience" ]; then
      [ "${1-}" != --answer ]
      return
    fi
  done
  return 1
}

[ "$(uname -s)" = Linux ] || die "this installs Bield as a systemd service, so it only runs on Linux. On other systems, download the archive from $RELEASES_URL and run ./bield serve."
[ "$(id -u)" -eq 0 ] || die "run this as root, such as: curl -fsSL <url> | sudo bash"
for tool in curl tar useradd systemctl runuser install; do
  command -v "$tool" >/dev/null || die "$tool is required"
done
[ -d /run/systemd/system ] || die "systemd isn't running on this machine, so there's no service to set up"

if [ "${1-}" = --rollback ]; then
  lock
  [ -f "$PREVIOUS/info" ] || die "there's no earlier version to go back to. docs/upgrading.md#rolling-back says how to do it by hand."
  action=rollback
  to=$(previous version)
  from=$("$BIN" version 2>/dev/null || previous replaced_by)
  # A run that was cut short may have put the binary back already.
  [ "$from" != "$to" ] || from=$(previous replaced_by)
  [ "$from" = "$(previous replaced_by)" ] ||
    die "Bield $from isn't the version that replaced $to, so this can't undo it. docs/upgrading.md#rolling-back says how to do it by hand."
  tracking=1
  note_status
  say "Going back from Bield $from to $to ..."
  step install
  if ! put_back; then
    why=$failed
    systemctl start bield || true
    die "$why. Bield is on $("$BIN" version) now, and its log is in: journalctl -u bield"
  fi
  step 'done'
  say "Bield $to is back."
  exit 0
elif [ $# -gt 0 ]; then
  die "\"$1\" isn't an option: there's only --rollback, and settings go in the environment"
fi

case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "no Bield release for $(uname -m); there are amd64 and arm64 ones" ;;
esac

# The values go into a systemd environment file, so keep them to one plain word.
for var in BIELD_NETWORK BIELD_NETBIRD_URL BIELD_NETBIRD_TOKEN BIELD_NETBIRD_SOCKET BIELD_TAILSCALE BIELD_HOSTNAME BIELD_CONTROL_URL BIELD_ADMINS TS_AUTHKEY; do
  value=${!var-}
  case $value in
    *[[:space:]\"\'\\\$]*) die "$var can't have spaces, quotes, backslashes or \$ in it" ;;
  esac
done
case ${BIELD_NETWORK:-tailscale} in
  tailscale) ;;
  netbird) [ -n "${BIELD_NETBIRD_TOKEN-}" ] || [ -e "$ENV_FILE" ] || die "BIELD_NETWORK=netbird needs BIELD_NETBIRD_TOKEN too: see docs/netbird.md" ;;
  *) die "BIELD_NETWORK is \"$BIELD_NETWORK\", but it has to be tailscale or netbird" ;;
esac
case ${BIELD_TAILSCALE:-embedded} in
  embedded | host) ;;
  *) die "BIELD_TAILSCALE is \"$BIELD_TAILSCALE\", but it has to be embedded or host" ;;
esac

nvidia=
[ ! -e "$NVIDIA_CONF" ] || nvidia=true
had_nvidia=$nvidia
case ${BIELD_NVIDIA-} in
  "") ;;
  true) nvidia=true ;;
  false) nvidia= ;;
  *) die "BIELD_NVIDIA is \"$BIELD_NVIDIA\", but it has to be true or false" ;;
esac

version=${BIELD_VERSION:-}
if [ -z "$version" ]; then
  # The latest release redirects to its own page, which names the tag.
  latest=$(curl -fsSL --connect-timeout 15 -o /dev/null -w '%{url_effective}' "$RELEASES_URL/latest") ||
    die "couldn't look up the latest release at $RELEASES_URL/latest"
  version=${latest##*/}
fi
case $version in
  [0-9]*) version=v$version ;;
esac
case $version in
  v[0-9]*) ;;
  *) die "\"$version\" isn't a release like v0.1.0 (see $RELEASES_URL)" ;;
esac

installed=
if [ -x "$BIN" ]; then
  installed=$("$BIN" version 2>/dev/null || true)
  # A service that isn't running gets the full install again, to start it, and
  # so does one whose access to Nvidia's driver changes.
  if [ "$installed" = "$version" ] && [ "$nvidia" = "$had_nvidia" ] &&
    systemctl is-enabled --quiet bield 2>/dev/null &&
    systemctl is-active --quiet bield; then
    say "Bield $version is already installed."
    exit 0
  fi
fi

lock
was_active=
if [ -n "$installed" ] && [ "$installed" != "$version" ]; then
  tracking=1 from=$installed to=$version
  ! systemctl is-active --quiet bield || was_active=1
  note_status
fi
step download

work=$(mktemp -d)
# The bield user runs the backup from here.
chmod 755 "$work"
archive=bield_${version#v}_linux_${arch}.tar.gz
say "Downloading Bield $version for linux/$arch ..."
curl -fsSL --connect-timeout 15 --retry 3 -o "$work/$archive" "$RELEASES_URL/download/$version/$archive" ||
  die "couldn't download $RELEASES_URL/download/$version/$archive"
curl -fsSL --connect-timeout 15 --retry 3 -o "$work/checksums.txt" "$RELEASES_URL/download/$version/checksums.txt" ||
  die "couldn't download the checksums for $version"
(cd "$work" && grep -F " $archive" checksums.txt | sha256sum --check --status -) ||
  die "$archive doesn't match its checksum, so it isn't installed"
tar -xzf "$work/$archive" -C "$work" bield || die "$archive has no bield in it"
# Releases before v0.9.1 have no install.sh, nor a Bield that can ask for one.
upgrader=
if tar -xzf "$work/$archive" -C "$work" install.sh 2>/dev/null; then
  upgrader=1
fi
# Older releases have an install.sh that would take --rollback for an upgrade.
rollbacker=
if [ -n "$upgrader" ] && grep -q -e '--rollback' "$work/install.sh"; then
  rollbacker=1
fi
chmod 755 "$work/bield"
"$work/bield" version >/dev/null || die "the downloaded bield doesn't run on this machine"

id bield >/dev/null 2>&1 ||
  useradd --system --user-group --home-dir "$DATA_DIR" --no-create-home --shell /usr/sbin/nologin bield
install -d -o bield -g bield -m 0700 "$DATA_DIR"

# Save the data before anything changes. This bield makes the backup, since it
# can't migrate the database, and an older one might not have the command.
step backup
backup=
db_schema=
if [ -f "$DATA_DIR/bield.db" ]; then
  read -r db_schema new_schema <<<"$(schemas "$work/bield")"
  # Updating the database writes a copy of it and then the new tables, and
  # going back needs room for the old one, so make sure before anything changes.
  need=$(stat -c %s "$DATA_DIR/bield.db")
  if [ -n "$db_schema" ] && [ "$db_schema" -lt "$new_schema" ]; then need=$((need * 3)); fi
  free=$(df -PB1 "$DATA_DIR" 2>/dev/null | awk 'NR == 2 { print $4 }') || free=
  if [ -n "$free" ] && [ "$free" -lt "$need" ]; then
    die "$DATA_DIR has $((free / 1000000)) MB free, and this upgrade needs $((need / 1000000)) MB while it runs, so nothing is changed"
  fi
  stamp=$(date +%Y%m%d-%H%M%S)
  backup=$DATA_DIR/backups/bield-before-${version}-$stamp.tar.gz
  say "Saving a backup to $backup ..."
  out=$(runuser -u bield -- env BIELD_DATA_DIR="$DATA_DIR" "$work/bield" backup "$backup" 2>&1) ||
    die "couldn't save a backup, so nothing is changed: $out"
  # Keep the newest few, and the one that going back needs.
  kept=$(previous backup) || kept=
  find "$DATA_DIR/backups" -maxdepth 1 -name 'bield-before-*.tar.gz' ! -path "${kept:-none}" -printf '%T@ %p\n' |
    sort -rn | tail -n "+$((KEEP_BACKUPS + 1))" | cut -d' ' -f2- | xargs -r rm -f --
fi

step install
[ -z "$tracking" ] || keep_previous

# Replace the binary in one step, so a crash never leaves half a file.
install -m 0755 "$work/bield" "$BIN.new"
mv -f "$BIN.new" "$BIN"
# The same for the script, which bash may be reading as bield-upgrade runs it.
if [ -n "$upgrader" ]; then
  install -d -m 0755 "$LIB_DIR"
  install -m 0755 "$work/install.sh" "$LIB_DIR/install.sh.new"
  mv -f "$LIB_DIR/install.sh.new" "$LIB_DIR/install.sh"
fi

fresh=
if [ ! -e "$ENV_FILE" ]; then
  fresh=1
  install -d -m 0755 "$ENV_DIR"
  (
    umask 077
    {
      say "# Bield's settings, which systemd reads when it starts the service. After a change,"
      say "# run: sudo systemctl restart bield"
      say "# The list is in docs/configuration.md, and bield serve -h."
      for var in BIELD_NETWORK BIELD_NETBIRD_URL BIELD_NETBIRD_TOKEN BIELD_NETBIRD_SOCKET BIELD_TAILSCALE BIELD_HOSTNAME BIELD_CONTROL_URL BIELD_ADMINS TS_AUTHKEY; do
        if [ -n "${!var-}" ]; then
          say "$var=${!var}"
        fi
      done
      if [ "${BIELD_NETWORK:-tailscale}" = netbird ]; then
        [ -n "${BIELD_NETBIRD_URL-}" ] || say "#BIELD_NETBIRD_URL=https://netbird.example.com"
      else
        [ -n "${BIELD_TAILSCALE-}" ] || say "#BIELD_TAILSCALE=host"
        [ -n "${BIELD_HOSTNAME-}" ] || say "#BIELD_HOSTNAME=bield"
        [ -n "${BIELD_CONTROL_URL-}" ] || say "#BIELD_CONTROL_URL=https://headscale.example.com"
        [ -n "${TS_AUTHKEY-}" ] || say "#TS_AUTHKEY=tskey-auth-..."
      fi
      [ -n "${BIELD_ADMINS-}" ] || say "#BIELD_ADMINS=alice@example.com"
    } >"$ENV_FILE.new"
  )
  mv -f "$ENV_FILE.new" "$ENV_FILE"
fi

cat >"$UNIT.new" <<EOF
[Unit]
Description=Bield, a control plane for the machines on your tailnet
Documentation=https://github.com/manasseh-fikadu/bield
After=network-online.target tailscaled.service netbird.service
Wants=network-online.target

[Service]
User=bield
Group=bield
Environment=BIELD_DATA_DIR=$DATA_DIR
${upgrader:+Environment=BIELD_INSTALLED=script
Environment=BIELD_RELEASES_URL=$RELEASES_URL
}EnvironmentFile=-$ENV_FILE
ExecStart=$BIN serve
Restart=on-failure
RestartSec=5
# Lets Bield say what it's doing, for systemctl status and this script.
NotifyAccess=main
# Makes $DATA_DIR if it's gone.
StateDirectory=bield
StateDirectoryMode=0700

# Bield needs no privileges, so it gets none, and only its data can be written.
NoNewPrivileges=true
CapabilityBoundingSet=
PrivateTmp=true
PrivateDevices=true
ProtectSystem=strict
ProtectHome=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
RestrictRealtime=true
LockPersonality=true

[Install]
WantedBy=multi-user.target
EOF
mv -f "$UNIT.new" "$UNIT"

if [ -n "$nvidia" ]; then
  install -d -m 0755 "$UNIT.d"
  # DevicePolicy=closed still keeps Bield from every device but Nvidia's and
  # the likes of /dev/null. /dev/dxg is the GPU in WSL.
  cat >"$NVIDIA_CONF.new" <<EOF
# Lets Bield use Nvidia's driver, to read this machine's GPUs. install.sh made
# this file, and removes it when it runs with BIELD_NVIDIA=false.
[Unit]
After=nvidia-persistenced.service

[Service]
PrivateDevices=false
DevicePolicy=closed
DeviceAllow=char-nvidia* rw
DeviceAllow=/dev/dxg rw
EOF
  mv -f "$NVIDIA_CONF.new" "$NVIDIA_CONF"
elif [ -n "$had_nvidia" ]; then
  rm -f "$NVIDIA_CONF"
  rmdir "$UNIT.d" 2>/dev/null || true
fi

if [ -n "$upgrader" ]; then
  cat >"$UPGRADE_UNIT.path.new" <<EOF
[Unit]
Description=Upgrade Bield when it asks
Documentation=https://github.com/manasseh-fikadu/bield/blob/main/docs/upgrading.md

[Path]
PathExists=$UPGRADE_REQUEST

[Install]
WantedBy=multi-user.target
EOF
  # The request is an empty file, and nothing in this service's environment
  # comes from Bield, so all Bield can ask for is the latest release, checked
  # against its checksum like any other install.
  cat >"$UPGRADE_UNIT.service.new" <<EOF
[Unit]
Description=Upgrade Bield to its latest release
Documentation=https://github.com/manasseh-fikadu/bield/blob/main/docs/upgrading.md

[Service]
Type=oneshot
Environment=BIELD_RELEASES_URL=$RELEASES_URL
ExecStartPre=/bin/rm -f $UPGRADE_REQUEST
ExecStart=/bin/bash $LIB_DIR/install.sh
# It waits for Bield to update its database.
TimeoutStartSec=90min
EOF
  mv -f "$UPGRADE_UNIT.path.new" "$UPGRADE_UNIT.path"
  mv -f "$UPGRADE_UNIT.service.new" "$UPGRADE_UNIT.service"
elif [ -e "$UPGRADE_UNIT.path" ]; then
  systemctl disable --now bield-upgrade.path 2>/dev/null || true
  rm -f "$UPGRADE_UNIT.path" "$UPGRADE_UNIT.service"
  rm -rf "$LIB_DIR"
fi

if [ -n "$rollbacker" ]; then
  cat >"$ROLLBACK_UNIT.path.new" <<EOF
[Unit]
Description=Go back to the Bield from before the last upgrade when it asks
Documentation=https://github.com/manasseh-fikadu/bield/blob/main/docs/upgrading.md

[Path]
PathExists=$ROLLBACK_REQUEST

[Install]
WantedBy=multi-user.target
EOF
  # It goes back to what this script kept, where only root can write.
  cat >"$ROLLBACK_UNIT.service.new" <<EOF
[Unit]
Description=Go back to the Bield from before the last upgrade
Documentation=https://github.com/manasseh-fikadu/bield/blob/main/docs/upgrading.md

[Service]
Type=oneshot
ExecStartPre=/bin/rm -f $ROLLBACK_REQUEST
ExecStart=/bin/bash $LIB_DIR/install.sh --rollback
TimeoutStartSec=90min
EOF
  mv -f "$ROLLBACK_UNIT.path.new" "$ROLLBACK_UNIT.path"
  mv -f "$ROLLBACK_UNIT.service.new" "$ROLLBACK_UNIT.service"
elif [ -e "$ROLLBACK_UNIT.path" ]; then
  systemctl disable --now bield-rollback.path 2>/dev/null || true
  rm -f "$ROLLBACK_UNIT.path" "$ROLLBACK_UNIT.service"
fi

systemctl daemon-reload
step start
systemctl enable bield
systemctl restart bield
[ -z "$upgrader" ] || systemctl enable --now bield-upgrade.path
[ -z "$rollbacker" ] || systemctl enable --now bield-rollback.path

if [ -n "$was_active" ]; then
  say "Waiting for Bield $version to start ..."
  must=
  [ "$answered" != yes ] || must=--answer
  if ! wait_for_bield $must; then
    why=$(journalctl -u bield -n 50 -o cat --no-pager 2>/dev/null | sed -n 's/^bield: //p' | tail -n 1) || why=
    if systemctl is-active --quiet bield && [ "$(systemctl show -p NRestarts --value bield)" = 0 ]; then
      why="it didn't answer within $((READY_TIMEOUT / 60)) minutes"
    fi
    journalctl -u bield -n 15 --no-pager >&2 || true
    say "Bield $version didn't start, so $installed comes back ..."
    if put_back; then
      step reverted "$why"
      tracking=
      die "Bield $version didn't start, so $installed runs again. The log above says why."
    fi
    die "Bield $version didn't start${why:+ ($why)}, and going back didn't work either: $failed. Backups are in $DATA_DIR/backups, and docs/upgrading.md#rolling-back says how to use them."
  fi
else
  sleep 3
  if ! systemctl is-active --quiet bield; then
    journalctl -u bield -n 15 --no-pager >&2 || true
    die "Bield didn't start; the log above says why. If it says the database was written by a newer version, the release you installed is older than the data: see docs/upgrading.md#rolling-back. Backups are in $DATA_DIR/backups."
  fi
fi
step 'done'

if [ "$installed" = "$version" ]; then
  say "Reinstalled Bield $version and started it."
elif [ -n "$installed" ]; then
  say "Upgraded Bield from $installed to $version."
  [ -z "$backup" ] || say "The backup from before is $backup."
  [ -z "$rollbacker" ] || say "To go back to $installed: sudo bash $LIB_DIR/install.sh --rollback"
else
  say "Installed Bield $version."
fi
if [ -n "$nvidia" ] && [ -z "$had_nvidia" ]; then
  say
  say "Bield can use Nvidia's driver now, to read this machine's GPUs. That makes the service"
  say "less locked down: someone who takes over Bield could use the GPUs too, or a hole in the"
  say "driver. To turn it off, run this script again with BIELD_NVIDIA=false."
  command -v nvidia-smi >/dev/null || [ -x /usr/lib/wsl/lib/nvidia-smi ] ||
    say "There's no nvidia-smi on this machine yet. It comes with Nvidia's driver, and Bield needs it."
elif [ -z "$nvidia" ] && [ -n "$had_nvidia" ]; then
  say "Bield can't use Nvidia's driver any more."
fi
if [ -n "$fresh" ]; then
  say
  if [ "${BIELD_NETWORK:-tailscale}" = netbird ]; then
    say "Bield uses this machine's NetBird. Its address is in the log:"
    say "  journalctl -u bield -n 20"
    if [[ $(netbird profile --help 2>/dev/null) == *" claim "* ]]; then
      say "NetBird 0.83 and newer only shows its peers to the owner of its profile, so let Bield be that:"
      say "  sudo netbird profile claim default --owner bield"
    fi
    [ -n "${BIELD_ADMINS-}" ] ||
      say "It has no admins if a setup key added this machine. To add one: sudo -u bield BIELD_DATA_DIR=$DATA_DIR $BIN admin add <email>"
  elif [ -n "${TS_AUTHKEY-}" ]; then
    say "Bield is logging in to Tailscale with the auth key. Its address is in the log:"
    say "  journalctl -u bield -n 20"
  elif [ "${BIELD_TAILSCALE:-embedded}" = host ]; then
    say "Bield uses this machine's Tailscale. Its address is in the log:"
    say "  journalctl -u bield -n 20"
  else
    say "Log Bield in to your tailnet. Open http://127.0.0.1:4700 on this machine, or use the"
    say "link in the log:"
    say "  journalctl -u bield -n 20"
  fi
fi
