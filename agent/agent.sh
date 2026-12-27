#!/bin/bash
# SPDX-License-Identifier: MIT
# Bield agent: sends a metrics heartbeat to the hub every INTERVAL seconds.
# Works on macOS (bash 3.2) and Linux. Needs only curl and standard system tools. Reading
# OpenCode sessions also takes sqlite3 or python3, and is skipped without either.
# Parts of how it reads GPUs come from Beszel (https://github.com/henrygd/beszel), Copyright (c) 2024
# henrygd, under the MIT license too: see LICENSE-Beszel next to this file in Bield's repository.
set -u

AGENT_VERSION="1.9.1"
CONF="${BIELD_AGENT_CONF:-$HOME/.config/bield-agent/env}"
# shellcheck disable=SC1090
[ -f "$CONF" ] && . "$CONF"
: "${SERVER_URL:?SERVER_URL is not set (expected in $CONF)}"
: "${SECRET:?SECRET is not set (expected in $CONF); enroll this machine again from the Agents page in Bield}"
INTERVAL="${INTERVAL:-15}"
OS="$(uname -s)"
export PATH="$PATH:/usr/local/bin:/opt/homebrew/bin:/usr/sbin:/sbin"
if [ "$OS" = Linux ]; then PAGE_SIZE=$(getconf PAGESIZE 2>/dev/null); fi
PAGE_SIZE="${PAGE_SIZE:-4096}"
# The version that install.sh kept, which rollback.sh can put back.
PREVIOUS_VERSION=$(sed -n 's/^AGENT_VERSION="\([0-9.]*\)"$/\1/p' "$(dirname "$0")/agent.previous.sh" 2>/dev/null)

json_str() {
  local s="$1"
  s=${s//\\/\\\\}
  s=${s//\"/\\\"}
  s=${s//$'\n'/ }
  s=${s//$'\r'/}
  s=${s//$'\t'/ }
  # JSON has no room for any other control character in a string, and a
  # hostname with one would make every heartbeat a 400.
  s=${s//[[:cntrl:]]/ }
  printf '"%s"' "$s"
}

# Prints the value if it is a number, otherwise JSON null.
num() {
  if [[ "${1:-}" =~ ^-?[0-9]+([.][0-9]+)?$ ]]; then printf '%s' "$1"; else printf 'null'; fi
}

# Per-process usage, shared by the macOS and Linux collectors: add() one process at a time,
# then emit() groups them, keeps the heaviest by CPU and by memory, and prints the heartbeat's
# "usage" object. Kept to POSIX awk (BWK on macOS, mawk/gawk/busybox on Linux): no gensub,
# asort, length(array), interval expressions or backslashes in gsub replacements.
USAGE_AWK='
function jstr(s,    n, a, i, o) {
  gsub(/[\001-\037\177]/, " ", s)
  n = split(s, a, "\\"); o = a[1]; for (i = 2; i <= n; i++) o = o "\\\\" a[i]; s = o
  n = split(s, a, "\""); o = a[1]; for (i = 2; i <= n; i++) o = o "\\\"" a[i]
  return "\"" o "\""
}
function add(pid, name, user, cpu, mem, group, cmd) {
  N++; PID[N] = pid; PN[N] = name; PU[N] = user; PC[N] = cpu; PM[N] = mem; PG[N] = group; PX[N] = cmd
}
# Linux only (macOS gets the user from ps); UNAME is filled from /etc/passwd there.
function userof(p,    f, line, a, u) {
  f = "/proc/" p "/status"; u = ""
  while ((getline line < f) > 0) if (line ~ /^Uid:/) { split(line, a, " "); u = a[2]; break }
  close(f)
  return (u in UNAME) ? UNAME[u] : u
}
# Marks in CHOSEN the indexes of the cnt largest non-zero val[1..n].
function pick(n, val, cnt,    k, i, best) {
  split("", USED)
  for (k = 0; k < cnt; k++) {
    best = 0
    for (i = 1; i <= n; i++) if (!(i in USED) && val[i] > 0 && (!best || val[i] > val[best])) best = i
    if (!best) break
    USED[best] = 1; CHOSEN[best] = 1
  }
}
function topnames(key,    i, k, nm, best, found, out) {
  split("", SCORE)
  for (i = 1; i <= N; i++) if (PG[i] == key) SCORE[PN[i]] += int(PC[i] * 10) * 1e13 + PM[i] + 1
  out = ""
  for (k = 0; k < 3; k++) {
    found = 0
    for (nm in SCORE) if (!found || SCORE[nm] > SCORE[best]) { best = nm; found = 1 }
    if (!found) break
    out = out (k ? "," : "") jstr(best)
    delete SCORE[best]
  }
  return out
}
function emit(    i, g, key, sep, tc, tm, u) {
  for (i = 1; i <= N; i++) {
    tc += PC[i]; tm += PM[i]; key = PG[i]
    if (!(key in GI)) { GI[key] = ++G; GK[G] = key }
    g = GI[key]; GC[g] += PC[i]; GM[g] += PM[i]; GN[g]++
  }
  split("", CHOSEN); pick(G, GC, 12); pick(G, GM, 12)
  printf "{\"groups\":["
  sep = ""
  for (g = 1; g <= G; g++) if (g in CHOSEN) {
    printf "%s[%s,%.2f,%.0f,%d,[%s]]", sep, jstr(GK[g]), GC[g], GM[g], GN[g], topnames(GK[g])
    sep = ","
  }
  split("", CHOSEN); pick(N, PC, 12); pick(N, PM, 12)
  printf "],\"procs\":["
  sep = ""
  for (i = 1; i <= N; i++) if (i in CHOSEN) {
    u = PU[i]
    if (u == "" && LINUX) u = userof(PID[i])
    printf "%s[%d,%s,%s,%.2f,%.0f,%s,%s]", sep, PID[i], jstr(PN[i]), jstr(u), PC[i], PM[i], jstr(PG[i]), jstr(substr(PX[i], 1, 160))
    sep = ","
  }
  printf "],\"total\":[%.2f,%.0f,%d]}\n", tc, tm, N
}
'

# Reads lines of how full disks are, "used total mount" with the sizes in bytes, and prints the
# heartbeat's "disks". A mount point can have spaces in it.
disks_json() {
  local used total mount out="" n=0
  while read -r used total mount; do
    [ -n "$mount" ] && [ "$n" -lt 32 ] || continue
    out="$out${out:+,}{\"mount\":$(json_str "$mount"),\"used\":$(num "$used"),\"total\":$(num "$total")}"
    n=$((n + 1))
  done
  printf '[%s]' "$out"
}

# The Mac's other disks: what's mounted in /Volumes, but not read-only disks such as disk images, or
# network shares. APFS volumes share the space of their container, so those next to the system's ($1)
# are left out, and each other container counts once. So is a Time Machine disk, which fills up by
# design. df -l doesn't ask the servers of network shares.
macos_disks() {
  { mount 2>/dev/null; echo '@tm'; tmutil destinationinfo 2>/dev/null; echo '@df'; df -klP 2>/dev/null; } |
    awk -v sys="$1" '
function container(dev) { sub(/^\/dev\//, "", dev); if (match(dev, /^disk[0-9]+/)) dev = substr(dev, 1, RLENGTH); return dev }
/^@tm$/ { at = 1; next }
/^@df$/ { at = 2; next }
!at {
  i = index($0, " on /Volumes/")
  if (!i || !match($0, / \([^(]*\)$/)) next
  m = substr($0, i + 4, RSTART - i - 4); o = ", " substr($0, RSTART + 2, RLENGTH - 3) ","
  if (o ~ /, read-only,/ || o !~ /, local,/) next
  OK[m] = 1; if (o ~ /^, apfs,/) APFS[m] = 1
  next
}
at == 1 { if (/^Mount Point/) { sub(/^[^:]*: */, ""); delete OK[$0] } next }
{
  if (!match($0, /[0-9]%  *\/Volumes\//)) next
  m = substr($0, RSTART + RLENGTH - 9)
  n = split(substr($0, 1, RSTART + 1), F, " ")
  if (!(m in OK)) next
  key = (m in APFS) ? container($1) : $1
  if (key == container(sys) || key in SEEN) next
  SEEN[key] = 1
  if (F[n - 3] > 0) printf "%.0f %.0f %s\n", (F[n - 3] - F[n - 1]) * 1024, F[n - 3] * 1024, m
}' | LC_ALL=C sort -k3 | disks_json
}

# What the Mac has read from and written to its physical drives since it booted, for the heartbeat.
# Disk images, such as those of the iOS simulators, are files on a drive that counts already.
macos_drives() {
  ioreg -c IOBlockStorageDevice -r -l -w 0 -d 3 2>/dev/null | awk '
function value(key,    i) {
  i = index($0, "\"" key "\"=")
  return i ? substr($0, i + length(key) + 3) + 0 : 0
}
function flush() {
  if (name != "" && !image && r + w > 0 && n < 32) {
    printf "%s{\"name\":\"%s\",\"read\":%.0f,\"write\":%.0f}", n ? "," : "", name, r, w
    n++
  }
  name = ""; image = 0; r = 0; w = 0
}
BEGIN { printf "[" }
/^\+-o / { flush() }
/"Physical Interconnect Location"="File"/ { image = 1 }
/"Statistics" = / { r = value("Bytes (Read)"); w = value("Bytes (Write)") }
/"BSD Name" = "disk[0-9]+"/ && name == "" { name = $0; sub(/^.*"BSD Name" = "/, "", name); sub(/".*/, "", name) }
END { flush(); printf "]" }'
}

collect_macos() {
  cpu=$(top -l 2 -n 0 -s 1 2>/dev/null | awk '/CPU usage/ { idle=$7 } END { gsub("%", "", idle); if (idle != "") printf "%.1f", 100 - idle }')
  cores=$(sysctl -n hw.ncpu 2>/dev/null)
  mem_total=$(sysctl -n hw.memsize 2>/dev/null)
  local page
  page=$(sysctl -n hw.pagesize 2>/dev/null)
  mem_used=$(vm_stat 2>/dev/null | awk -v page="${page:-4096}" -F: '
    /Pages active/ { gsub(/[^0-9]/, "", $2); a = $2 }
    /Pages wired down/ { gsub(/[^0-9]/, "", $2); w = $2 }
    /Pages occupied by compressor/ { gsub(/[^0-9]/, "", $2); c = $2 }
    END { printf "%.0f", (a + w + c) * page }')
  read -r swap_total swap_used <<EOF
$(sysctl -n vm.swapusage 2>/dev/null | awk '{ t=$3; u=$6; gsub("M", "", t); gsub("M", "", u); printf "%.0f %.0f", t * 1048576, u * 1048576 }')
EOF
  local df_line
  df_line=$(df -k /System/Volumes/Data 2>/dev/null | tail -n 1)
  [ -z "$df_line" ] && df_line=$(df -k / | tail -n 1)
  disk_total=$(echo "$df_line" | awk '{ printf "%.0f", $2 * 1024 }')
  # APFS volumes share one container, so "used" is everything that isn't free.
  disk_used=$(echo "$df_line" | awk '{ printf "%.0f", ($2 - $4) * 1024 }')
  disks=$(macos_disks "${df_line%% *}")
  drives=$(macos_drives)
  read -r load1 load5 load15 <<EOF
$(sysctl -n vm.loadavg 2>/dev/null | awk '{ print $2, $3, $4 }')
EOF
  local boot
  boot=$(sysctl -n kern.boottime 2>/dev/null | sed -E 's/^[{] sec = ([0-9]+).*/\1/')
  uptime_s=$(( $(date +%s) - ${boot:-$(date +%s)} ))
  procs=$(ps -A 2>/dev/null | wc -l | tr -d ' ')
  temp=""

  battery="null"
  local batt pct status source
  batt=$(pmset -g batt 2>/dev/null)
  if echo "$batt" | grep -q 'InternalBattery'; then
    pct=$(echo "$batt" | grep -Eo '[0-9]+%' | head -n 1 | tr -d '%')
    status=$(echo "$batt" | grep -Eo '[0-9]+%; [a-zA-Z ]+' | head -n 1 | sed -E 's/^[0-9]+%; //')
    source=$(echo "$batt" | head -n 1)
    local charging=false on_ac=false
    [ "$status" = "charging" ] && charging=true
    echo "$source" | grep -q "AC Power" && on_ac=true
    [ -n "$pct" ] && battery="{\"pct\":$pct,\"charging\":$charging,\"onAc\":$on_ac}"
  fi

  local iface
  iface=$(route -n get default 2>/dev/null | awk '/interface:/ { print $2 }')
  read -r net_rx net_tx <<EOF
$( [ -n "$iface" ] && netstat -ibn -I "$iface" 2>/dev/null | awk 'NR > 1 && $3 ~ /^<Link/ { print $7, $10; exit }')
EOF

  os_name="macOS"
  os_version="macOS $(sw_vers -productVersion 2>/dev/null)"
  model=$(sysctl -n hw.model 2>/dev/null)
  host=$(scutil --get ComputerName 2>/dev/null || hostname)
  usage=$(macos_usage)
}

# ps reports %CPU of one core (a decaying average) and RSS in KB. Apps are grouped by their
# outermost .app bundle, so Chrome's helpers count as "Google Chrome"; anything else by executable.
macos_usage() {
  LC_ALL=C ps -Ao pid=,pcpu=,rss=,user=,comm= 2>/dev/null | LC_ALL=C awk -v cores="${cores:-1}" "$USAGE_AWK"'
{
  c = $0
  sub(/^ *[0-9]+ +[0-9.]+ +[0-9]+ +[^ ]+ +/, "", c)
  base = c; sub(/.*\//, "", base)
  i = index(c, ".app/")
  if (c == "kernel_task") { kind = "kernel"; g = "Kernel" }
  else if (i) { g = substr(c, 1, i - 1); sub(/.*\//, "", g); kind = "app" }
  else { kind = "other"; g = base }
  add($1, base, $4, $2 / (cores > 0 ? cores : 1), $3 * 1024, kind ":" g, c)
}
END { emit() }'
}

cpu_sample() {
  awk '/^cpu / { idle = $5 + $6; total = 0; for (i = 2; i <= 9; i++) total += $i; print total, idle }' /proc/stat
}

# Prints the bytes of memory and swap, total and used, from the /proc in $1. Used memory is what
# isn't available, less the ZFS cache (ARC) above its minimum, c_min, which ZFS gives back when
# programs need it but the kernel doesn't count as available. In a container whose meminfo lxcfs
# makes up, the ARC is the host's and the memory the container's, so used memory is as meminfo says.
linux_memory() {
  local arc="$1/spl/kstat/zfs/arcstats"
  if [ ! -r "$arc" ] || grep -qs ' [^ ]*/proc/meminfo ' "$1/self/mounts"; then arc=/dev/null; fi
  awk '/^MemTotal:/ { t = $2 } /^MemAvailable:/ { a = $2 } /^SwapTotal:/ { st = $2 } /^SwapFree:/ { sf = $2 }
  $1 == "size" { arc = $3 } $1 == "c_min" { arcmin = $3 }
  END {
    u = (t - a) * 1024
    if (arc > arcmin) u -= arc - arcmin
    if (u < 0) u = 0
    printf "%.0f %.0f %.0f %.0f", t * 1024, u, st * 1024, (st - sf) * 1024
  }' "$1/meminfo" "$arc"
}

# What the machine has read from and written to its physical drives since it booted, for the
# heartbeat, from the /proc in $1 and the /sys in $2. Must pick them the same way the hub does
# (driveTotals in internal/hostmetrics). Partitions, and devices the kernel makes of other drives or
# of memory, have no device in /sys. diskstats counts in sectors of 512 bytes on every drive.
linux_drives() {
  local name r w n=0 out="" _
  [ -r "$1/diskstats" ] || { printf '[]'; return; }
  while read -r _ _ name _ _ r _ _ _ w _; do
    case "$name" in
      sr[0-9]* | fd[0-9]* | mmcblk*boot* | mmcblk*rpmb* | mmcblk*gp* | *[!A-Za-z0-9._/-]*) continue ;;
    esac
    [ -n "$w" ] && [ "$n" -lt 32 ] && [ $((r + w)) -gt 0 ] && [ -e "$2/block/${name//\//!}/device" ] || continue
    out="$out${out:+,}{\"name\":\"$name\",\"read\":$((r * 512)),\"write\":$((w * 512))}"
    n=$((n + 1))
  done < "$1/diskstats"
  printf '[%s]' "$out"
}

# Reads the first line of a file in /sys into REPLY, trimmed, and says whether there was anything.
# Some files are there but can't be read, such as those of a sensor that's off.
sys_line() {
  local at=$SECONDS
  REPLY=""
  if slow_file "$1"; then return 1; fi
  [ -r "$1" ] && { read -r REPLY < "$1"; } 2>/dev/null
  slow_done "$1" "$at"
  [ -n "$REPLY" ]
}

# When AMD's driver can't reach the GPU, reading a file of it keeps a CPU core busy for seconds, and
# then fails. So a file that took more than a second to fail is left alone for 30 seconds, and twice
# as long every time it happens again, up to 10 minutes, as Beszel does (see LICENSE-Beszel). The
# hub does too (device in internal/hostmetrics). The SLOW_ arrays are these files, for how long, and
# until when.
SLOW_FILE=() SLOW_WAIT=() SLOW_UNTIL=()

# Says whether to leave the file $1 alone.
slow_file() {
  local i=0
  while [ "$i" -lt "${#SLOW_FILE[@]}" ]; do
    if [ "${SLOW_FILE[$i]}" = "$1" ]; then [ "$SECONDS" -lt "${SLOW_UNTIL[$i]}" ]; return; fi
    i=$((i + 1))
  done
  return 1
}

# Notes how reading the file $1 went, which started at $2 and left REPLY empty if it failed.
slow_done() {
  local i=0 wait=0
  if [ -n "$REPLY" ] && [ "${#SLOW_FILE[@]}" -eq 0 ]; then return; fi
  while [ "$i" -lt "${#SLOW_FILE[@]}" ] && [ "${SLOW_FILE[$i]}" != "$1" ]; do i=$((i + 1)); done
  if [ -n "$REPLY" ]; then
    [ "$i" -eq "${#SLOW_FILE[@]}" ] || SLOW_WAIT[i]=0
  elif [ $((SECONDS - $2)) -ge 2 ]; then
    [ "$i" -eq "${#SLOW_FILE[@]}" ] || wait=$((SLOW_WAIT[i] * 2))
    [ "$wait" -ge 30 ] || wait=30
    [ "$wait" -le 600 ] || wait=600
    SLOW_FILE[i]=$1 SLOW_WAIT[i]=$wait SLOW_UNTIL[i]=$((SECONDS + wait))
  fi
}

# Reads the number in a sensor's input file into REPLY, unless the chip says that the sensor is
# broken or missing.
sensor() {
  if sys_line "${1%_input}_fault" && [ "$REPLY" = 1 ]; then return 1; fi
  sys_line "$1" && [[ "$REPLY" =~ ^-?[0-9]{1,9}$ ]]
}

# Reads the thousandths of a degree in a temperature sensor's input file into REPLY. A header with
# nothing on it reads 0, or a number that no part of a machine has.
sensor_temp() {
  sensor "$1" && [ "$REPLY" -ne 0 ] && [ "$REPLY" -ge -40000 ] && [ "$REPLY" -lt 125000 ]
}

# Reads the temperature sensors and fans in $1/class/hwmon into sensors and fans, for the heartbeat,
# and into cpu_temp how hot the CPU is, if a sensor says. Must read and name them the same way the
# hub does (sensors in internal/hostmetrics). FANS_TURNED is the fans that have turned since the
# agent started, one a line: a header with no fan on it reads 0, so a fan counts once it has turned,
# and then also when it stops.
FANS_TURNED=$'\n'
linux_sensors() {
  local LC_ALL=C dir driver chip first input label name rests t f n nt=0 nf=0 die="" cpu="" seen=$'\n'
  sensors="" fans=""
  for dir in "$1"/class/hwmon/hwmon*; do
    sys_line "$dir/name" || continue
    driver=$REPLY chip=$REPLY
    # Reading the sensors of a GPU that can go to sleep keeps it awake, or wakes it. linux_gpus has
    # its temperature.
    rests=""
    if gpu_about "$dir/device/uevent" && gpu_can_sleep "$dir/device"; then rests=1; fi
    case "$driver" in
      coretemp | k10temp | k8temp | zenpower | via_cputemp | cputemp | cpu_thermal) chip=CPU ;;
      nvme)
        # The device is the drive's controller, or its PCI device on kernels before 5.16.
        for f in "$dir"/device/nvme[0-9]* "$dir"/device/nvme/nvme[0-9]*; do
          if [ -e "$f" ] && [[ "${f##*/}" =~ ^nvme[0-9]+ ]]; then chip=${BASH_REMATCH[0]}; break; fi
        done ;;
      drivetemp)
        for f in "$dir"/device/block/*; do
          if [ -e "$f" ]; then chip=${f##*/}; break; fi
        done ;;
    esac
    sys_line "$dir/temp1_label"
    first=$REPLY
    for input in "$dir"/temp*_input; do
      sys_line "${input%_input}_label"
      label=$REPLY
      # The package's sensor is as hot as its hottest core.
      case "$first/$label" in "Package id"*"/Core "[0-9]*) continue ;; esac
      if [ "$label" = Composite ]; then label="" # the drive as a whole
      elif [ -z "$label" ] && [ "${input##*/}" != temp1_input ]; then label=${input##*/} label=${label%_input}; fi
      sensor_name temp "$chip${label:+ $label}"
      [ -z "$rests" ] || continue
      sensor_temp "$input" || continue
      t=$REPLY
      if [ "$chip" = CPU ]; then
        # Some of AMD's CPUs add an offset to Tctl, for the fans, and have the real temperature in
        # Tdie.
        if [ "$label" = Tdie ]; then
          if [ -z "$die" ] || [ "$t" -gt "$die" ]; then die=$t; fi
        elif [ -z "$cpu" ] || [ "$t" -gt "$cpu" ]; then cpu=$t; fi
      fi
      [ "$nt" -lt 32 ] || continue
      nt=$((nt + 1))
      sensors="$sensors${sensors:+,}{\"name\":$(json_str "$name"),\"temp\":$(milli "$t")}"
    done
    for input in "$dir"/fan*_input; do
      [ -e "$input" ] || continue
      sys_line "${input%_input}_label"
      label=$REPLY
      if [ -z "$label" ]; then label=${input##*/} label=${label%_input}; fi
      sensor_name fan "$chip $label"
      [ -z "$rests" ] || continue
      sensor "$input" || continue
      t=$REPLY
      [ "$t" -ge 0 ] || continue
      case "$FANS_TURNED" in
        *$'\n'"$name"$'\n'*) ;;
        *) [ "$t" -gt 0 ] || continue; FANS_TURNED="$FANS_TURNED$name"$'\n' ;;
      esac
      [ "$nf" -lt 16 ] || continue
      nf=$((nf + 1))
      fans="$fans${fans:+,}{\"name\":$(json_str "$name"),\"rpm\":$t}"
    done
  done
  sensors="[$sensors]" fans="[$fans]" cpu_temp=""
  if [ -n "$die$cpu" ]; then cpu_temp=$(milli "${die:-$cpu}"); fi
}

# Sets name to $2 for a sensor of kind $1, with a number if linux_sensors had that name already, such
# as for the sensors of two memory modules. It also has to count those that can't be read, or the
# others would get their names, and their history.
sensor_name() {
  local n=1
  name=$2
  while case "$seen" in *$'\n'"$1 $name"$'\n'*) true ;; *) false ;; esac; do
    n=$((n + 1)) name="$2 $n"
  done
  seen="$seen$1 $name"$'\n'
}

# Prints thousandths of a degree as degrees, to a tenth.
milli() {
  local t=${1#-} sign=""
  [ "$1" = "$t" ] || sign=-
  printf '%s%d.%d' "$sign" $((t / 1000)) $((t % 1000 / 100))
}

# Reads the uevent file of a PCI device into gpu_driver and gpu_id, and says whether it's a display
# controller.
gpu_about() {
  local line class=""
  gpu_driver="" gpu_id=""
  [ -r "$1" ] || return 1
  while read -r line; do
    case "$line" in
      DRIVER=*) gpu_driver=${line#*=} ;;
      PCI_CLASS=*) class=${line#*=} ;;
      PCI_ID=*) gpu_id=${line#*=} ;;
    esac
  done < "$1"
  [[ "$class" =~ ^3[0-9A-F]{4}$ ]]
}

# Says whether the system may turn off the GPU at $1 when nothing uses it: it's allowed to, and no
# display that's on is connected to it.
gpu_can_sleep() {
  local f
  sys_line "$1/power/control" && [ "$REPLY" = auto ] || return 1
  for f in "$1"/drm/card*/card*-*/dpms; do
    if sys_line "$f" && [ "$REPLY" = On ] && sys_line "${f%/*}/status" && [ "$REPLY" = connected ]; then return 1; fi
  done
}

# Reads a file that holds a number that isn't negative into REPLY.
gpu_count() {
  sys_line "$1" && [[ "$REPLY" =~ ^[0-9]{1,18}$ ]]
}

# Prints the maker and model of the GPU with the PCI ID $2, such as 1002:747E, from the list of PCI
# IDs under $1 that most systems have, or nothing. The name on the box is in brackets. AMD's own list
# goes first, which comes with its driver's library, since it tells models with the same chip apart by
# their revision, $3, on lines such as "747E,	C8,	AMD Radeon RX 7800 XT".
gpu_name() {
  local f=$1/usr/share/libdrm/amdgpu.ids name
  if [ "${2%:*}" = 1002 ] && [ -n "$3" ] && [ -r "$f" ]; then
    name=$(LC_ALL=C awk -v id="$2" -v rev="$3" '
BEGIN { FS = ","; split(toupper(id), I, ":"); rev = toupper(rev) }
{ r = $2; gsub(/[ \t]/, "", r) }
NF > 2 && toupper($1) == I[2] && "0X" toupper(r) == rev {
  n = $0; sub(/^[^,]*,[^,]*,/, "", n); gsub(/^[ \t]+|[ \t\r]+$/, "", n)
  if (n != "" && n !~ /^(AMD|ATI) /) n = "AMD " n
  print n
  exit
}' "$f")
    if [ -n "$name" ]; then printf '%s' "$name"; return; fi
  fi
  for f in "$1/usr/share/misc/pci.ids" "$1/usr/share/hwdata/pci.ids"; do
    [ -r "$f" ] || continue
    LC_ALL=C awk -v id="$2" '
BEGIN { split(tolower(id), I, ":"); M["10de"] = "NVIDIA "; M["1002"] = "AMD "; M["8086"] = "Intel " }
/^#/ { next }
!/^\t/ { if (on) exit; on = index($0, I[1] " ") == 1; next }
on && index($0, "\t" I[2] " ") == 1 {
  n = substr($0, length(I[2]) + 3)
  if (i = index(n, "[")) { n = substr(n, i + 1); sub(/\].*/, "", n) }
  gsub(/^ +| +$/, "", n)
  print M[I[1]] n
  exit
}' "$f"
    return
  done
}

# Prints the fdinfo files of the GPUs that programs have open, from the /proc in $1, each ended by a
# NUL. BusyBox's find can't look at where a link goes, so there it prints those of every open file.
gpu_handles() {
  local f
  if find / -maxdepth 0 -lname x >/dev/null 2>&1; then
    find "$1"/[0-9]*/fd -maxdepth 1 -lname '/dev/dri/*' 2>/dev/null | while IFS= read -r f; do printf '%s\0' "${f%/fd/*}/fdinfo/${f##*/}"; done
  else
    printf '%s\0' "$1"/[0-9]*/fdinfo/*
  fi
}

# Reads what the programs on the Intel GPUs did since the last heartbeat, from their files in the
# /proc in $1, into gpu_busy: a line for each GPU, with its PCI address and the percentage of time
# the busiest of its kinds of engines was. It adds up the programs whose files the agent can read,
# which are its own user's unless it's root. $2 is the time in milliseconds. GPU_WORK is what they
# had done by GPU_WORK_AT. A program can have the same client open more than once.
GPU_WORK="" GPU_WORK_AT=0
gpu_work() {
  local out
  out=$({
    printf '%s\n@\n' "$GPU_WORK"
    gpu_handles "$1" | xargs -0 grep -hsE '^drm-(driver|client-id|pdev|engine|cycles|total-cycles)'
  } | LC_ALL=C awk -v ms=$(($2 - GPU_WORK_AT)) '
function client(    e) {
  if (driver == "i915" || driver == "xe") {
    for (e in CAP) ENGINES[pdev " " e] = CAP[e]
    for (e in BUSY) if (driver == "i915" || TOTAL[e] > 0) WORK[pdev " " id " " e] = BUSY[e] " " (TOTAL[e] + 0)
  }
  split("", CAP); split("", BUSY); split("", TOTAL)
}
!now { if ($0 == "@") now = 1; else if (NF == 5) PREV[$1 " " $2 " " $3] = $4 " " $5; next }
{ k = $1; sub(/:$/, "", k) }
k == "drm-driver" { client(); driver = $2; next }
k == "drm-client-id" { id = $2; next }
k == "drm-pdev" { pdev = $2; next }
sub(/^drm-engine-capacity-/, "", k) { CAP[k] = $2; next }
sub(/^drm-engine-/, "", k) || sub(/^drm-cycles-/, "", k) { BUSY[k] = $2; next }
sub(/^drm-total-cycles-/, "", k) { TOTAL[k] = $2 }
END {
  client()
  for (k in WORK) {
    print "work", k, WORK[k]
    if (!(k in PREV) || ms <= 0) continue
    split(WORK[k], C, " "); split(PREV[k], P, " "); split(k, K, " ")
    if (C[1] < P[1] || C[2] < P[2]) continue
    over = C[2] > 0 ? C[2] - P[2] : ms * 1000000
    share = over > 0 ? (C[1] - P[1]) / over : 0
    SHARE[K[1] " " K[3]] += share # More than 1 if it kept several engines busy.
  }
  for (k in SHARE) {
    split(k, K, " ")
    share = SHARE[k] / (ENGINES[k] > 1 ? ENGINES[k] : 1)
    if (share > 1) share = 1
    if (!(K[1] in PCT) || share > PCT[K[1]]) PCT[K[1]] = share
  }
  for (k in PCT) printf "busy %s %.1f\n", k, PCT[k] * 100
}')
  GPU_WORK=$(sed -n 's/^work //p' <<< "$out") GPU_WORK_AT=$2
  gpu_busy=$(sed -n 's/^busy //p' <<< "$out")
}

# Reads the average of the counters of how long the Intel GPU at $1 has been idle, in milliseconds,
# into REPLY.
gpu_idle() {
  local f n=0 sum=0
  for f in "$1"/drm/card*/gt/gt*/rc6_residency_ms "$1"/tile*/gt*/gtidle/idle_residency_ms "$1"/drm/card*/power/rc6_residency_ms; do
    case "$f" in */power/*) [ "$n" -eq 0 ] || continue ;; esac
    if gpu_count "$f"; then sum=$((sum + REPLY)) n=$((n + 1)); fi
  done
  [ "$n" -gt 0 ] && REPLY=$((sum / n))
}

# Runs nvidia-smi and puts a line for each GPU in nvidia, with commas between the fields. When the
# driver hangs, nvidia-smi does for good, so it gets NVIDIA_WAIT seconds, and isn't run again while
# it's there as NVIDIA_PID.
NVIDIA_PID="" NVIDIA_WAIT=10
nvidia_smi() {
  local cmd=nvidia-smi line end=0
  nvidia=""
  if [ -n "$NVIDIA_PID" ] && kill -0 "$NVIDIA_PID" 2>/dev/null; then return; fi
  NVIDIA_PID=""
  command -v "$cmd" >/dev/null 2>&1 || cmd=/usr/lib/wsl/lib/nvidia-smi
  command -v "$cmd" >/dev/null 2>&1 || return
  exec 7< <(exec "$cmd" --query-gpu=pci.bus_id,name,utilization.gpu,memory.used,memory.total,power.draw,temperature.gpu --format=csv,noheader,nounits 2>/dev/null)
  NVIDIA_PID=$!
  while IFS= read -r -t "$NVIDIA_WAIT" line <&7 || { end=$?; false; }; do nvidia="$nvidia${line//, /,}"$'\n'; done
  # read says more than 128 when the time is up.
  if [ "$end" -gt 128 ]; then kill "$NVIDIA_PID" 2>/dev/null; else NVIDIA_PID=""; fi
  exec 7<&-
}

# Reads the machine's GPUs into gpus, for the heartbeat, from the system under $1. $2 is the time in
# milliseconds. Must read them the same way the hub does (gpus in internal/hostmetrics). It never
# reads a GPU that the system turned off to save power, which would wake it, and leaves an idle one
# that can go to sleep alone for a minute after reading it, since reading keeps it awake. The GPU_
# arrays are the GPUs so far: their addresses, names, and what they did (GPU_LAST) when they were
# read (GPU_READ), with the usage apart (GPU_USED), how long they had been idle, and when, the energy
# they had used, in microjoules, and when, and the kind of an AMD GPU (GPU_METRICS), as gpu_shares
# reads it.
GPU_ADDR=() GPU_NAME=() GPU_READ=() GPU_LAST=() GPU_USED=() GPU_IDLE=() GPU_IDLE_AT=()
GPU_ENERGY=() GPU_ENERGY_AT=() GPU_METRICS=()
linux_gpus() {
  local LC_ALL=C root=$1 now=$2 none='"memUsed":null,"memTotal":null,"power":null,"temp":null'
  local f dir addr i c n=0 count=0 nvidia="" ask="" smi="" smi_asleep="" smi_rests="" intel="" gpu_busy="" used is a name u mu mt p t
  local dirs=() drivers=() asleep=() rests=() idx=() gpu_driver gpu_id seen=$'\n'
  gpus=""
  [ ! -e "$root/dev/dxg" ] || smi=1 ask=1 # WSL, which has no PCI devices
  for f in "$root"/sys/bus/pci/devices/*/uevent; do
    gpu_about "$f" || continue
    case "$gpu_driver" in nvidia | nouveau | amdgpu | radeon | i915 | xe) ;; *) continue ;; esac
    dir=${f%/uevent} addr=${f%/uevent} addr=${addr##*/} i=0
    while [ "$i" -lt "${#GPU_ADDR[@]}" ] && [ "${GPU_ADDR[$i]}" != "$addr" ]; do i=$((i + 1)); done
    if [ "$i" -eq "${#GPU_ADDR[@]}" ]; then
      sys_line "$dir/revision"
      GPU_ADDR[i]=$addr GPU_NAME[i]=$(gpu_name "$root" "$gpu_id" "$REPLY") GPU_READ[i]="" GPU_LAST[i]=$none GPU_USED[i]="" GPU_IDLE[i]=0 GPU_IDLE_AT[i]=""
      GPU_ENERGY[i]=0 GPU_ENERGY_AT[i]="" GPU_METRICS[i]=""
    fi
    dirs[n]=$dir drivers[n]=$gpu_driver idx[n]=$i asleep[n]="" rests[n]=""
    sys_line "$dir/power/runtime_status"
    case "$REPLY" in suspended | suspending) asleep[n]=1 ;; esac
    # Its usage is under 1%, or unknown.
    case "${GPU_USED[$i]}" in "" | 0 | 0.*)
      if [ -n "${GPU_READ[$i]}" ] && [ $((now - GPU_READ[i])) -lt 60000 ] && gpu_can_sleep "$dir"; then rests[n]=1; fi ;;
    esac
    case "$gpu_driver" in
      nvidia)
        smi=1
        [ -z "${asleep[$n]}" ] || smi_asleep=1
        if [ -n "${rests[$n]}" ]; then smi_rests=1; else ask=1; fi ;;
      i915 | xe) intel=1 ;;
    esac
    n=$((n + 1))
  done
  # nvidia-smi wakes every Nvidia GPU, also if it's asked about one, so they all wait for one that
  # rests.
  [ -z "$smi_rests" ] || ask=""
  if [ -n "$smi" ] && [ -n "$ask" ] && [ -z "$smi_asleep" ]; then nvidia_smi; fi
  [ -z "$intel" ] || gpu_work "$root/proc" "$now"

  c=0
  while [ "$c" -lt "$n" ]; do
    i=${idx[$c]} dir=${dirs[$c]} addr=${GPU_ADDR[$i]} used="" is=$none name=${GPU_NAME[$i]}
    while read -r a u; do [ "$a" != "$addr" ] || used=$u; done <<< "$gpu_busy"
    if [ -n "${asleep[$c]}" ]; then
      used=0 GPU_READ[i]="" GPU_IDLE_AT[i]="" GPU_ENERGY_AT[i]=""
    elif [ "${drivers[$c]}" = nvidia ] && { [ -n "$smi_asleep" ] || [ -n "$ask" ]; }; then
      while IFS=, read -r a name u mu mt p t; do
        # The address has 8 digits for the domain, and Linux has 4.
        [ "${#a}" -ge 12 ] && [ "$(printf '%s' "${a: -12}" | tr 'A-F' 'a-f')" = "$addr" ] || continue
        used=$u is=$(nvidia_json "$mu" "$mt" "$p" "$t") GPU_READ[i]=$now
        [ -n "${GPU_NAME[$i]}" ] || GPU_NAME[i]=$name
      done <<< "$nvidia"
      # The ones left are for WSL.
      nvidia=$(grep -iv "^[0-9a-f]*$addr," <<< "$nvidia")
      name=${GPU_NAME[$i]}
      [ -z "$smi_asleep" ] || GPU_READ[i]=""
    elif [ "${drivers[$c]}" = nvidia ]; then
      is=${GPU_LAST[$i]} used=${GPU_USED[$i]}
    elif [ -n "${rests[$c]}" ] && case "$used" in "" | 0 | 0.*) true ;; *) false ;; esac; then
      is=${GPU_LAST[$i]} used=${used:-${GPU_USED[$i]}}
    else
      gpu_read "$dir" "$i" "$now"
      GPU_READ[i]=$now
    fi
    GPU_LAST[i]=$is GPU_USED[i]=$used
    if [ -z "$name" ]; then case "${drivers[$c]}" in nvidia | nouveau) name="NVIDIA GPU" ;; amdgpu | radeon) name="AMD GPU" ;; *) name="Intel GPU" ;; esac; fi
    gpu_add "$name" "$used" "$is" "${asleep[$c]}"
    c=$((c + 1))
  done
  while IFS=, read -r a name u mu mt p t; do
    [ -z "$name" ] || gpu_add "$name" "$u" "$(nvidia_json "$mu" "$mt" "$p" "$t")" ""
  done <<< "$nvidia"
  gpus="[$gpus]"
}

# Adds the GPU called $1 to gpus, with a usage of $2, the fields $3, and asleep if $4 isn't empty.
gpu_add() {
  local name
  sensor_name gpu "$1"
  [ "$count" -lt 16 ] || return 0
  count=$((count + 1))
  gpus="$gpus${gpus:+,}{\"name\":$(json_str "$name"),\"usage\":$(num "$2"),$3,\"asleep\":$([ -n "$4" ] && echo true || echo false)}"
}

# Prints the fields of a GPU from what nvidia-smi says: MiB used and in total, watts and degrees.
# What a GPU doesn't have is in brackets, such as [N/A].
nvidia_json() {
  local used=null total=null
  if [[ "$1/$2" =~ ^[0-9]+/[1-9][0-9]*$ ]]; then used=$(($1 * 1048576)) total=$(($2 * 1048576)); fi
  printf '"memUsed":%s,"memTotal":%s,"power":%s,"temp":%s' "$used" "$total" "$(num "$3")" "$(num "$4")"
}

# Says whether the AMD GPU at $1, with $3 bytes of its own memory, uses the machine's as well since
# it's in the CPU. $2 is where it is in the GPU_ arrays. The third byte of gpu_metrics is the version
# of its layout, which is 1 for cards, and 2 or 3 for GPUs in a CPU. Older GPUs don't have it, and
# one with less than 2 GiB is taken for one in a CPU. The idea is Beszel's (see LICENSE-Beszel).
gpu_shares() {
  local f=$1/gpu_metrics at=$SECONDS
  if [ -z "${GPU_METRICS[$2]}" ] && [ -r "$f" ] && ! slow_file "$f"; then
    REPLY=$(od -An -tu1 -j2 -N1 "$f" 2>/dev/null | tr -d ' \n')
    slow_done "$f" "$at"
    GPU_METRICS[$2]=$REPLY
  fi
  case "${GPU_METRICS[$2]}" in 1) return 1 ;; 2 | 3) return 0 ;; esac
  [ "$3" -lt 2147483648 ]
}

# Reads the thousandths of a watt that the GPU at $1 drew since the last time it was asked into
# REPLY, from the energy that it counts, as Intel's cards do. $2 is where it is in the GPU_ arrays,
# and $3 the time. The first counter is the whole card's.
gpu_power() {
  local f was=${GPU_ENERGY[$2]} at=${GPU_ENERGY_AT[$2]}
  for f in "$1"/hwmon/hwmon*/energy*_input; do
    gpu_count "$f" || continue
    GPU_ENERGY[$2]=$REPLY GPU_ENERGY_AT[$2]=$3
    [ -n "$at" ] && [ "$3" -gt "$at" ] && [ "$REPLY" -ge "$was" ] && REPLY=$(((REPLY - was) / ($3 - at)))
    return
  done
  return 1
}

# Reads what the driver of the GPU at $1 says in /sys into is, and into used if it isn't known yet.
# $2 is where it is in the GPU_ arrays, and $3 the time.
gpu_read() {
  local mu=null mt=null p=null t=null f was=${GPU_IDLE[$2]} at=${GPU_IDLE_AT[$2]}
  if gpu_count "$1/gpu_busy_percent"; then used=$REPLY
  elif gpu_idle "$1"; then
    GPU_IDLE[$2]=$REPLY GPU_IDLE_AT[$2]=$3
    # The driver says how long the GPU was idle, but not how busy it was when it wasn't.
    if [ -z "$used" ] && [ -n "$at" ] && [ "$3" -gt "$at" ] && [ $(((REPLY - was) * 100)) -ge $((($3 - at) * 95)) ]; then used=0; fi
  fi
  if gpu_count "$1/mem_info_vram_used"; then
    mu=$REPLY
    if gpu_count "$1/mem_info_vram_total" && [ "$REPLY" -gt 0 ]; then mt=$REPLY; else mu=null; fi
    if [ "$mu" != null ] && gpu_shares "$1" "$2" "$mt" && gpu_count "$1/mem_info_gtt_used"; then
      f=$REPLY
      if gpu_count "$1/mem_info_gtt_total"; then mu=$((mu + f)) mt=$((mt + REPLY)); fi
    fi
  fi
  for f in "$1"/hwmon/hwmon*/power1_average "$1"/hwmon/hwmon*/power1_input; do
    if gpu_count "$f"; then p=$(milli $((REPLY / 1000))); break; fi
  done
  if [ "$p" = null ] && gpu_power "$1" "$2" "$3"; then p=$(milli "$REPLY"); fi
  for f in "$1"/hwmon/hwmon*/temp*_input; do
    if sensor_temp "$f"; then t=$(milli "$REPLY"); break; fi
  done
  is="\"memUsed\":$mu,\"memTotal\":$mt,\"power\":$p,\"temp\":$t"
}

# Reads how the machine's RAID arrays and ZFS pools are, from the /proc in $1: into mdstat, the lines
# of the kernel's list of arrays, which the hub makes sense of, and into zfs, the state of each pool.
# Unlike the zpool command, the file with a pool's state never waits for a pool that hangs.
linux_raid() {
  local LC_ALL=C line f name n=0
  mdstat="" zfs=""
  if [ -r "$1/mdstat" ]; then
    while IFS= read -r line; do
      case "$line" in md* | " "*[!\ ]*) ;; *) continue ;; esac
      [ "$n" -lt 256 ] || break
      n=$((n + 1))
      mdstat="$mdstat${mdstat:+,}$(json_str "$line")"
    done < "$1/mdstat"
  fi
  for f in "$1"/spl/kstat/zfs/*/state; do
    sys_line "$f" || continue
    name=${f%/state} name=${name##*/}
    zfs="$zfs${zfs:+,}{\"name\":$(json_str "$name"),\"state\":$(json_str "$REPLY")}"
  done
  mdstat="[$mdstat]" zfs="[$zfs]"
}

# Reads the health of the machine's drives into smart, from the report that root writes once an hour
# under $1 if someone set that up (see smart.sh), or null. Root wrote it as JSON on one line, so it
# goes to the hub as it is, with its age in seconds, since the hub's clock can differ. An old one
# goes too: a drive isn't well again because the timer stopped.
linux_smart() {
  local line at age
  smart=null
  [ -r "$1/var/lib/bield-smart/report.json" ] && IFS= read -r line < "$1/var/lib/bield-smart/report.json" || return 0
  case "$line" in '{"v":1,"at":'[0-9]*',"drives":['*']}') ;; *) return 0 ;; esac
  at=${line#*\"at\":} at=${at%%,*}
  age=$(($(date +%s) - at))
  if [ "${#line}" -le 16384 ]; then smart="{\"v\":1,\"age\":$((age > 0 ? age : 0)),${line#*,}"; fi
}

# Prints the machine's disks other than the one that holds /, for the heartbeat, from the /proc in
# $1. Must pick them the same way the hub does (disks in internal/hostmetrics): not read-only disks,
# network shares, whose server may not answer, or what holds no disk's files, such as tmpfs. A disk
# mounted twice counts once, at the shortest mount point, and so does a ZFS pool, whose datasets
# share what's free. The kernel writes a space in a mount point as \040.
linux_disks() {
  local list mnt mounts=()
  list=$(awk '
function text(s,    i, o) {
  o = ""
  while (i = index(s, "\\")) {
    if (substr(s, i, 4) == "\\040") o = o substr(s, 1, i - 1) " "
    else if (substr(s, i, 4) == "\\134") o = o substr(s, 1, i - 1) "\\"
    else return ""
    s = substr(s, i + 4)
  }
  return o s
}
{
  for (i = 7; i <= NF && $i != "-"; i++) ;
  m = text($5)
  if (i + 3 > NF || m == "") next
  if (!(m in DEV)) P[++n] = m
  DEV[m] = $3; KIND[m] = $(i + 1); SRC[m] = $(i + 2); OPT[m] = "," $(i + 3) ","
  SPACE[m] = $3
  if (KIND[m] == "zfs") { SPACE[m] = SRC[m]; sub(/\/.*/, "", SPACE[m]); SPACE[m] = "zfs:" SPACE[m] }
}
END {
  if (KIND["/"] == "overlay") {
    # Docker keeps these files on the disk that holds its containers, which an overlay does not name.
    k = split("/etc/hostname /etc/hosts /etc/resolv.conf", F, " ")
    for (i = 1; i <= k && host == ""; i++) if (SRC[F[i]] ~ /^\/dev\//) host = DEV[F[i]]
    print "overlay|" host " /"
  }
  for (i = 1; i <= n; i++) {
    m = P[i]
    if (m == "/" || m == "/boot/efi" || m == "/efi" || m ~ /^\/var\/lib\/(docker|containers|kubelet)\//) continue
    if (SPACE[m] == SPACE["/"] || OPT[m] ~ /,ro,/) continue
    if (KIND[m] != "zfs" && (SRC[m] !~ /^\/dev\// || KIND[m] ~ /^(fuse|fuse[.].*|overlay|squashfs|iso9660|udf)$/)) continue
    print SPACE[m] "|" DEV[m] " " m
  }
}' "$1/self/mountinfo" 2>/dev/null)
  while read -r _ mnt; do
    # A container has files mounted from a disk of its host, such as /etc/hosts.
    [ -n "$mnt" ] && [ -d "$mnt" ] && mounts+=("$mnt")
  done <<< "$list"
  if [ "${#mounts[@]}" -eq 0 ] || [ "${mounts[*]}" = / ]; then printf '[]'; return; fi
  { printf '%s\n@df\n' "$list"; df -kP "${mounts[@]}" 2>/dev/null; } | awk '
# Whether m, on the disk dev, is on the one that holds the / of a container. That is a disk of the
# host, which its volumes can be on too. Without its number, other disks can have the same size, and
# files can be written while df runs.
function holds_root(m, dev,    R, size, d) {
  size = USED["/"] + FREE["/"]
  if (USED[m] + FREE[m] != size) return 0
  split(KEY["/"], R, "|")
  if (R[2] != "") return dev == R[2]
  d = USED[m] - USED["/"]
  return (d < 0 ? -d : d) <= size / 100
}
/^@df$/ { df = 1; next }
!df { i = index($0, " "); if (i) KEY[substr($0, i + 1)] = substr($0, 1, i - 1); next }
match($0, /[0-9]%  *\//) {
  m = substr($0, RSTART + RLENGTH - 1)
  k = split(substr($0, 1, RSTART), F, " ")
  if (!(m in KEY) || m in USED) next
  USED[m] = F[k - 2]; FREE[m] = F[k - 1]; P[++n] = m
}
END {
  for (i = 2; i <= n; i++) {
    m = P[i]
    for (j = i - 1; j && (length(P[j]) > length(m) || (length(P[j]) == length(m) && P[j] > m)); j--) P[j + 1] = P[j]
    P[j + 1] = m
  }
  for (i = 1; i <= n; i++) {
    m = P[i]
    if (m == "/" || !(USED[m] + FREE[m])) continue
    split(KEY[m], K, "|")
    if (K[2] in SEEN) continue
    SEEN[K[2]] = 1
    if ("/" in USED && holds_root(m, K[2])) continue
    if (K[1] in FIRST) {
      f = FIRST[K[1]]
      USED[f] += USED[m]; if (FREE[m] > FREE[f]) FREE[f] = FREE[m]
      continue
    }
    FIRST[K[1]] = m; OUT[++o] = m
  }
  for (i = 1; i <= o; i++) printf "%.0f %.0f %s\n", USED[OUT[i]] * 1024, (USED[OUT[i]] + FREE[OUT[i]]) * 1024, OUT[i]
}' | LC_ALL=C sort -k3 | disks_json
}

collect_linux() {
  local t1 i1 t2 i2 p1 p2
  read -r t1 i1 <<EOF
$(cpu_sample)
EOF
  p1=$(cat /proc/[0-9]*/stat 2>/dev/null)
  sleep 1
  read -r t2 i2 <<EOF
$(cpu_sample)
EOF
  p2=$(cat /proc/[0-9]*/stat 2>/dev/null)
  usage=$(linux_usage "$p1" "$p2" $((t2 - t1)))
  cpu=$(awk -v t=$((t2 - t1)) -v i=$((i2 - i1)) 'BEGIN { if (t > 0) printf "%.1f", (1 - i / t) * 100 }')
  cores=$(grep -c '^processor' /proc/cpuinfo)
  read -r mem_total mem_used swap_total swap_used <<EOF
$(linux_memory /proc)
EOF
  # The blocks only root may fill are in neither, as for the other disks and in df's percentage.
  read -r disk_total disk_used <<EOF
$(df -kP / | awk 'NR == 2 { printf "%.0f %.0f", ($3 + $4) * 1024, $3 * 1024 }')
EOF
  disks=$(linux_disks /proc)
  drives=$(linux_drives /proc /sys)
  linux_raid /proc
  linux_smart ""
  read -r load1 load5 load15 _ <<EOF
$(cat /proc/loadavg)
EOF
  uptime_s=$(awk '{ printf "%d", $1 }' /proc/uptime)
  procs=$(awk '{ split($4, a, "/"); print a[2] }' /proc/loadavg)

  linux_sensors /sys
  local up
  read -r up _ < /proc/uptime
  up=${up/./}
  linux_gpus "" $((10#$up * 10))
  temp="$cpu_temp"
  local z t type
  [ -n "$temp" ] || for z in /sys/class/thermal/thermal_zone*; do
    [ -r "$z/temp" ] || continue
    type=$(cat "$z/type" 2>/dev/null)
    t=$(cat "$z/temp" 2>/dev/null)
    case "$type" in x86_pkg_temp|cpu*|soc*|coretemp*|acpitz) ;; *) [ -n "$temp" ] && continue ;; esac
    if [ -n "$t" ] && [ "$t" -gt 0 ] 2>/dev/null; then
      t=$(awk -v t="$t" 'BEGIN { printf "%.1f", t / 1000 }')
      temp="$t"
      [ "$type" = "x86_pkg_temp" ] && break
    fi
  done

  battery="null"
  local b sum=0 count=0 charging=false on_ac=false s
  for b in /sys/class/power_supply/BAT*; do
    [ -r "$b/capacity" ] || continue
    sum=$((sum + $(cat "$b/capacity")))
    count=$((count + 1))
    s=$(cat "$b/status" 2>/dev/null)
    [ "$s" = "Charging" ] && charging=true
  done
  for b in /sys/class/power_supply/*; do
    [ -r "$b/online" ] && [ "$(cat "$b/type" 2>/dev/null)" = "Mains" ] && [ "$(cat "$b/online")" = "1" ] && on_ac=true
  done
  [ "$count" -gt 0 ] && battery="{\"pct\":$((sum / count)),\"charging\":$charging,\"onAc\":$on_ac}"

  local iface
  iface=$(ip route show default 2>/dev/null | awk '{ for (i = 1; i <= NF; i++) if ($i == "dev") { print $(i + 1); exit } }')
  read -r net_rx net_tx <<EOF
$( [ -n "$iface" ] && sed 's/:/ /' /proc/net/dev | awk -v ifc="$iface" '$1 == ifc { print $2, $10 }')
EOF

  os_name="linux"
  # shellcheck source=/dev/null
  os_version=$(. /etc/os-release 2>/dev/null && echo "${PRETTY_NAME:-Linux}")
  model=$(cat /sys/devices/virtual/dmi/id/product_name 2>/dev/null)
  host=$(hostname)
}

# Per-process CPU from two /proc/[pid]/stat snapshots taken around the 1 s CPU sleep ($1, $2), as a
# share of the jiffies all CPUs spent in between ($3). Grouped by cgroup the same way the hub does.
linux_usage() {
  {
    printf '%s\n@@\n%s\n@@\n' "$1" "$2"
    # head labels each file ("==> /proc/1/cmdline <=="); /dev/null first so it does even for one pid.
    head -c 300 /dev/null /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' ' '
  } | LC_ALL=C awk -v ticks="$3" -v page="$PAGE_SIZE" "$USAGE_AWK"'
# comm can hold spaces and parentheses, so it runs from the first "(" to the last ")".
function parse(s,    o, f) {
  o = index(s, "(")
  if (!o || !match(s, /\)[^)]*$/)) return 0
  S_pid = substr(s, 1, o - 2) + 0
  S_comm = substr(s, o + 1, RSTART - o - 1)
  if (split(substr(s, RSTART + 2), f, " ") < 22) return 0
  S_flags = f[7]; S_ticks = f[12] + f[13]; S_start = f[20]; S_rss = f[22]
  return 1
}
function cgroup(p,    f, line, v2, sd, i) {
  f = "/proc/" p "/cgroup"; v2 = ""; sd = ""
  while ((getline line < f) > 0) {
    if (substr(line, 1, 3) == "0::") v2 = substr(line, 4)
    else if (i = index(line, ":name=systemd:")) sd = substr(line, i + 14)
  }
  close(f)
  return (v2 != "" && v2 != "/") ? v2 : (sd != "" ? sd : v2)
}
function unit(s) { sub(/\.(service|scope|slice)$/, "", s); gsub(/\\x2d/, "-", s); return s }
function app(s,    o) {
  o = s; s = unit(s); sub(/^app-/, "", s)
  if (match(s, /-[0-9a-f]+$/) && (RLENGTH > 8 || substr(s, RSTART + 1) ~ /^[0-9]+$/)) s = substr(s, 1, RSTART - 1)
  return s == "" ? o : s
}
# Sets KIND and GNAME. Must classify processes the same way the hub does.
function classify(path, kthread, name,    n, i, m, at, id, uid) {
  KIND = "other"; GNAME = name
  if (kthread) { KIND = "kernel"; GNAME = "Kernel"; return }
  n = split(path, SEG, "/"); m = 0
  for (i = 1; i <= n; i++) if (SEG[i] != "") SG[++m] = SEG[i]
  if (!m) return
  for (i = 1; i <= m; i++) {
    id = ""
    if (SG[i] ~ /^(docker|libpod|cri-containerd|crio)-[0-9a-f]+\.scope$/) { id = SG[i]; sub(/\.scope$/, "", id); sub(/.*-/, "", id) }
    else if (SG[i] == "docker" && i < m && SG[i + 1] ~ /^[0-9a-f]+$/) id = SG[i + 1]
    if (length(id) == 64) { KIND = "container"; GNAME = substr(id, 1, 12); return }
  }
  if (SG[1] == "init.scope") { KIND = "service"; GNAME = "systemd"; return }
  if (SG[1] == "user.slice") {
    at = 0
    for (i = 2; i <= m; i++) if (SG[i] ~ /^user@[0-9]+\.service$/) { at = i; break }
    if (at) {
      KIND = "user-service"
      if (at == m || SG[at + 1] == "init.scope") { GNAME = "systemd --user"; return }
      for (i = at + 1; i <= m; i++) if (SG[i] ~ /\.service$/) { GNAME = unit(SG[i]); return }
      if (SG[at + 1] == "app.slice" && at + 2 <= m && SG[at + 2] ~ /^app-.*\.slice$/) { GNAME = app(SG[at + 2]); return }
      GNAME = app(SG[m]); return
    }
    for (i = 2; i <= m; i++) if (SG[i] ~ /^session-[^.]*\.scope$/) {
      uid = "unknown"
      if (SG[2] ~ /^user-[0-9]+\.slice$/) { uid = SG[2]; sub(/^user-/, "", uid); sub(/\.slice$/, "", uid); if (uid in UNAME) uid = UNAME[uid] }
      KIND = "session"; GNAME = "Login sessions (" uid ")"; return
    }
  }
  for (i = 1; i <= m; i++) if (SG[i] ~ /\.service$/) { KIND = "service"; GNAME = unit(SG[i]); return }
  GNAME = app(SG[m])
}
BEGIN {
  LINUX = 1; sec = 1
  while ((getline line < "/etc/passwd") > 0) { split(line, pw, ":"); UNAME[pw[3]] = pw[1] }
  close("/etc/passwd")
}
$0 == "@@" { sec++; next }
sec == 1 { if (parse($0)) { T0[S_pid] = S_ticks; ST0[S_pid] = S_start }; next }
sec == 2 {
  if (parse($0)) {
    m++; ID[m] = S_pid; CO[m] = S_comm; RSS[m] = S_rss
    KT[m] = int(S_flags / 2097152) % 2
    # Not in the first snapshot: it started during the sleep, so all its time counts.
    D[m] = (S_pid in T0 && ST0[S_pid] == S_start) ? S_ticks - T0[S_pid] : S_ticks
  }
  next
}
/^==> \/proc\/[0-9]+\/cmdline <==$/ { cur = $2; sub(/^\/proc\//, "", cur); sub(/\/cmdline$/, "", cur); want = 1; next }
want { CMD[cur] = $0; want = 0 }
END {
  for (j = 1; j <= m; j++) {
    p = ID[j]; name = CO[j]; c = CMD[p]; sub(/ +$/, "", c)
    a0 = c; sub(/ .*/, "", a0); sub(/.*\//, "", a0)
    # comm is cut at 15 characters, and Node renames its main thread; argv[0] reads better then.
    if (!KT[j] && a0 != "" && ((length(name) == 15 && index(a0, name) == 1) || name ~ /^(node-)?MainThread$/)) name = a0
    if (KT[j] || c == "") c = "[" CO[j] "]"
    classify(KT[j] ? "" : cgroup(p), KT[j], name)
    add(p, name, "", ticks > 0 ? D[j] * 100 / ticks : 0, RSS[j] * page, KIND ":" GNAME, c)
  }
  emit()
}'
}

build_payload() {
  usage=null sensors="[]" fans="[]" gpus="[]" mdstat="[]" zfs="[]" smart=null
  case "$OS" in
    Darwin) collect_macos ;;
    Linux) collect_linux ;;
    *) echo "unsupported OS: $OS" >&2; exit 1 ;;
  esac
  # A truncated or empty usage object must not take the rest of the heartbeat down with it.
  case "$usage" in '{"groups":['*']}') ;; *) usage=null ;; esac
  payload=$(printf '{"v":1,"agentVersion":%s,"hostname":%s,"os":%s,"osVersion":%s,"kernel":%s,"model":%s,"arch":%s,"metrics":{"cpu":%s,"cores":%s,"load":[%s,%s,%s],"memUsed":%s,"memTotal":%s,"swapUsed":%s,"swapTotal":%s,"diskUsed":%s,"diskTotal":%s,"disks":%s,"drives":%s,"netRxTotal":%s,"netTxTotal":%s,"temp":%s,"sensors":%s,"fans":%s,"gpus":%s,"mdstat":%s,"zfs":%s,"smart":%s,"battery":%s,"uptime":%s,"procs":%s},"usage":%s}' \
    "$(json_str "$AGENT_VERSION")" "$(json_str "$host")" \
    "$(json_str "$os_name")" "$(json_str "$os_version")" "$(json_str "$(uname -r)")" \
    "$(json_str "$model")" "$(json_str "$(uname -m)")" \
    "$(num "$cpu")" "$(num "$cores")" "$(num "$load1")" "$(num "$load5")" "$(num "$load15")" \
    "$(num "$mem_used")" "$(num "$mem_total")" "$(num "$swap_used")" "$(num "$swap_total")" \
    "$(num "$disk_used")" "$(num "$disk_total")" "$disks" "$drives" "$(num "${net_rx:-}")" "$(num "${net_tx:-}")" \
    "$(num "$temp")" "$sensors" "$fans" "$gpus" "$mdstat" "$zfs" "$smart" "$battery" "$(num "$uptime_s")" "$(num "$procs")" "$usage")
  [ -z "$PREVIOUS_VERSION" ] || payload="${payload%\}},\"previousVersion\":$(json_str "$PREVIOUS_VERSION")}"
}

# Sends one heartbeat. If it fails, says why on stderr, with what the hub
# answered, and leaves the HTTP status in STATUS.
send_heartbeat() {
  local out body msg beat
  STATUS=""
  build_payload
  # While coding is watched, the threads field that the last round of reading left. Otherwise the
  # heartbeat is as it was before threads.
  if [ "$CODING" = 1 ] && [ -s "$TDIR/beat" ] && IFS= read -r beat < "$TDIR/beat"; then
    case "$beat" in '{"v":1,'*'}') payload="${payload%\}},\"threads\":$beat}" ;; esac
  fi
  # While the hub finds model runners, the hash of the last report it took.
  if [ "$INFERENCE" = 1 ] && [ -s "$IDIR/beat" ] && IFS= read -r beat < "$IDIR/beat"; then
    case "$beat" in '{"v":1,"hash":"'*'"}') payload="${payload%\}},\"inference\":$beat}" ;; esac
  fi
  # The secret goes through stdin (-K -) so it never shows up in `ps`. Bield
  # refuses POSTs without an X-Bield header, which pages on other sites can't send.
  out=$(printf 'header = "Authorization: Bearer %s"\n' "$SECRET" |
    curl -sS -m 10 -K - -w '\n%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-Bield: agent' \
      --data-binary "$payload" "$SERVER_URL/api/agent/heartbeat") || {
    echo "$(date '+%Y-%m-%d %H:%M:%S') heartbeat failed: couldn't reach $SERVER_URL" >&2
    return 1
  }
  STATUS=${out##*$'\n'}
  body=${out%$'\n'*}
  # Every answer says whether the hub wants coding sessions read: a 2xx with {"coding":{"enabled":true}}
  # in it when it does, and 204 when it does not. On the machine the hub runs on, a 409 with no coding
  # key means it does not, as does a 401 or 403 from a hub that refuses this agent.
  case "$STATUS" in
    2??)
      case "$body" in *'"coding":{"enabled":true'*) CODING=1 ;; *) CODING=0 ;; esac
      # The hub has no report of the threads, or not the latest one.
      case "$CODING$body" in 1*'"threads":{"report":true'*) [ -d "$TDIR" ] && : > "$TDIR/want" ;; esac
      # Whether to find model runners, which a hub older than agent 1.7.0 never says.
      case "$body" in *'"inference":{"enabled":true'*) INFERENCE=1 ;; *) INFERENCE=0 ;; esac
      case "$INFERENCE$body" in 1*'"inference":{"enabled":true,"report":true'*) [ -d "$IDIR" ] && : > "$IDIR/want" ;; esac
      [ "$INFERENCE" = 1 ] && inf_ports "$body"
      return 0
      ;;
  esac
  case "$body" in
    *'"coding":{"enabled":true'*) CODING=1 ;;
    *'"coding":{"enabled":false'*) CODING=0 ;;
    *) case "$STATUS" in 401 | 403 | 409) CODING=0 ;; esac ;;
  esac
  case "$STATUS" in 401 | 403 | 409) INFERENCE=0 ;; esac
  # Bield's errors look like {"error":"..."}, and may have the coding key after the message.
  msg=$(printf '%s' "$body" | sed -n -e 's/^{"error":"\(.*\)","coding":{[^}]*}}$/\1/p' -e t -e 's/^{"error":"\(.*\)"}$/\1/p')
  echo "$(date '+%Y-%m-%d %H:%M:%S') heartbeat failed with HTTP $STATUS: ${msg:-$body}" >&2
  return 1
}

# Coding sessions. When the hub says so (see the heartbeat's answer), the agent reads the files that
# AI coding tools already write on this machine and reports counts: tokens by model and hour, which
# sessions ran, and each tool's rate limits. Nothing a person typed or a model answered is read into
# the report. Claude Code, Codex and Pi write JSONL that awk reads from a saved offset, so a file is
# never read twice; OpenCode keeps SQLite, which sqlite3, or else python3, reads.
#
# The numbers sent are totals as the files show them, not changes: the hub keeps the larger of what
# it has and what arrives, so sending twice, losing the state below or rescanning is harmless.
# State, in $SDIR: f/<id>.dat per file read (its first line says how far it was read, the rest is
# what the awk programs made of it), status.tsv, sent.tsv (what the hub already has), lock/.
SESSIONS_INTERVAL="${SESSIONS_INTERVAL:-60}"
SESSIONS_DAYS="${SESSIONS_DAYS:-90}"
STATE_DIR="${BIELD_AGENT_STATE:-$HOME/.local/state/bield-agent}"
SDIR="$STATE_DIR/sessions"
# What the files in $SDIR/f mean. An agent that reads them differently starts over, once.
SESS_STATE=2
TAB=$'\t'

# Shared by the awk programs below, in the style of USAGE_AWK: POSIX awk only, and no apostrophes
# in here, because the programs sit in single quotes. A program reads what its last run left for
# this file (S state, R usage, M session and L limit lines), then @@DATA, then new lines of the
# file, and prints the same kinds of lines again. A usage row is a total for a session, a model, a
# speed and an hour (UTC, YYYY-MM-DDTHH). in is uncached input, cr cache reads, cw cache writes and
# out output with reasoning in it; reason is the part of out that was reasoning.
# shellcheck disable=SC2016
SESS_AWK='
function clean(s) { gsub(/[\001-\037\177"\\]/, "", s); return s }
function base(p) { gsub(/\/+$/, "", p); sub(/.*\//, "", p); return substr(clean(p), 1, 80) }
# The number after the first "key": in s, or 0.
function numafter(s, key,    i) {
  i = index(s, "\"" key "\":")
  return i ? substr(s, i + length(key) + 3, 24) + 0 : 0
}
# The string after the first "key":" in s, up to its closing quote. Ids, models and times have no
# escapes in them. It is "" if there is none.
function strafter(s, key,    i, r) {
  i = index(s, "\"" key "\":\"")
  if (!i) return ""
  r = substr(s, i + length(key) + 4, 400)
  i = index(r, "\"")
  return i ? substr(r, 1, i - 1) : ""
}
function okts(t) { return t ~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]/ }
# Milliseconds since the epoch of a time such as 2026-11-01T07:59:33.587Z.
function tsms(t,    y, m, d, era, yoe, doy, days) {
  y = substr(t, 1, 4) + 0; m = substr(t, 6, 2) + 0; d = substr(t, 9, 2) + 0
  if (m <= 2) y--
  era = int(y / 400); yoe = y - era * 400
  doy = int((153 * (m + (m > 2 ? -3 : 9)) + 2) / 5) + d - 1
  days = era * 146097 + yoe * 365 + int(yoe / 4) - int(yoe / 100) + doy - 719468
  return ((days * 24 + substr(t, 12, 2)) * 60 + substr(t, 15, 2)) * 60000 + substr(t, 18, 2) * 1000 + (substr(t, 20, 1) == "." ? substr(t, 21, 3) : 0)
}
# The time of ms milliseconds since the epoch, as 2026-11-01T07:59:33.587Z.
function isots(ms,    t, z, sec, era, doe, yoe, y, doy, mp, d, m) {
  t = int(ms / 1000); z = int(t / 86400); sec = t - z * 86400
  z += 719468; era = int(z / 146097); doe = z - era * 146097
  yoe = int((doe - int(doe / 1460) + int(doe / 36524) - int(doe / 146096)) / 365)
  y = yoe + era * 400; doy = doe - (365 * yoe + int(yoe / 4) - int(yoe / 100))
  mp = int((5 * doy + 2) / 153); d = doy - int((153 * mp + 2) / 5) + 1
  m = mp < 10 ? mp + 3 : mp - 9
  if (m <= 2) y++
  return sprintf("%04d-%02d-%02dT%02d:%02d:%02d.%03dZ", y, m, d, int(sec / 3600), int((sec % 3600) / 60), sec % 60, ms - t * 1000)
}
# Where the object that s starts with ends: the index of its closing brace, or the length of s.
function objend(s,    j, d, c) {
  for (j = 1; j <= length(s); j++) {
    c = substr(s, j, 1)
    if (c == "{") d++
    else if (c == "}" && --d == 0) return j
  }
  return length(s)
}
# Adds one request to its row, and the session it belongs to to the sessions.
function add(sess, model, speed, ts, i, cr, cw, o, re, cost,    h, k) {
  h = substr(ts, 1, 13)
  if (h < cutoff || sess == "" || model == "") return
  k = sess "\t" model "\t" speed "\t" h
  if (!(k in RN)) { RK[++nk] = k; RI[k] = RC[k] = RW[k] = RO[k] = RR[k] = RN[k] = RM[k] = 0 }
  RI[k] += i; RC[k] += cr; RW[k] += cw; RO[k] += o; RR[k] += re; RN[k]++; RM[k] += cost
  ts = substr(ts, 1, 19) "Z"
  if (!(sess in MF)) { MS[++ns] = sess; MF[sess] = ts; ML[sess] = ts }
  if (ts < MF[sess]) MF[sess] = ts
  if (ts > ML[sess]) ML[sess] = ts
}
function project(sess, p) { if (p != "" && MP[sess] == "") MP[sess] = p }
# Keeps the newest sighting of each limit.
function limit(id, window, used, resets, status, plan, seen) {
  if ((id in LS) && seen < LS[id]) return
  if (!(id in LS)) LK[++nl] = id
  LS[id] = seen; LW[id] = window; LU[id] = used; LR[id] = resets; LT[id] = status; LP[id] = plan
}
# Responses that another file counted already (owner TAB key lines in the file keys, owned by a
# file other than own): Claude Code copies replies into a resumed session and a forked sub-agent.
BEGIN {
  if (keys != "") {
    while ((getline line < keys) > 0) {
      i = index(line, "\t")
      if (i && substr(line, 1, i - 1) != own) OTHER[substr(line, i + 1)] = 1
    }
    close(keys)
  }
}
# Counts a response once: false if this file or another one has it already.
function first(key) {
  if ((key in OTHER) || (key in MINE)) return 0
  MINE[key] = 1; KS[++nks] = key
  return 1
}
!data && $0 == "@@DATA" { data = 1; next }
!data {
  split($0, f, "\t")
  if (f[1] == "K") { MINE[f[2]] = 1; KS[++nks] = f[2] }
  else if (f[1] == "S") ST[f[2]] = f[3]
  else if (f[1] == "R") {
    k = f[3] "\t" f[4] "\t" f[5] "\t" f[6]
    RK[++nk] = k; RI[k] = f[7] + 0; RC[k] = f[8] + 0; RW[k] = f[9] + 0; RO[k] = f[10] + 0; RR[k] = f[11] + 0; RN[k] = f[12] + 0; RM[k] = f[13] + 0
  } else if (f[1] == "M") {
    if (!(f[3] in MF)) { MS[++ns] = f[3]; MF[f[3]] = f[5]; ML[f[3]] = f[6] }
    MP[f[3]] = f[4]
  } else if (f[1] == "L") limit(f[3], f[4], f[5], f[6], f[7], f[8], f[9])
  next
}
data { parse($0) }
END {
  for (k in ST) printf "S\t%s\t%s\n", k, ST[k]
  for (j = 1; j <= nks; j++) printf "K\t%s\n", KS[j]
  for (j = 1; j <= nk; j++) {
    k = RK[j]; split(k, f, "\t")
    printf "R\t%s\t%s\t%s\t%s\t%s\t%.0f\t%.0f\t%.0f\t%.0f\t%.0f\t%.0f\t%.0f\n", tool, f[1], f[2], f[3], f[4], RI[k], RC[k], RW[k], RO[k], RR[k], RN[k], RM[k]
  }
  for (j = 1; j <= ns; j++) printf "M\t%s\t%s\t%s\t%s\t%s\n", tool, MS[j], MP[MS[j]], MF[MS[j]], ML[MS[j]]
  for (j = 1; j <= nl; j++) printf "L\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", tool, LK[j], LW[LK[j]], LU[LK[j]], LR[LK[j]], LT[LK[j]], LP[LK[j]], LS[LK[j]]
}
'

# Claude Code: ~/.claude/projects/**/*.jsonl, sub-agents included. Each response is written on
# several lines in a row, all with the whole usage, so only the first of a run counts. The keys of
# a line come in two orders, but message and usage are always laid out the same way.
CLAUDE_AWK='
# Advisor calls run on another model and are only in the usage of the response that asked them,
# in iterations, each with its own counters.
function advisors(sess, us, ts, speed,    s, j, c, d, st, el, m) {
  j = index(us, "\"iterations\":[")
  if (!j) return
  s = substr(us, j + 14)
  for (j = 1; j <= length(s); j++) {
    c = substr(s, j, 1)
    if (c == "{") { if (d++ == 0) st = j }
    else if (c == "}") {
      if (--d == 0) {
        el = substr(s, st, j - st + 1)
        m = strafter(el, "model")
        if (strafter(el, "type") == "advisor_message" && m != "" && m != "<synthetic>")
          add(sess, clean(m), speed, ts, numafter(el, "input_tokens"), numafter(el, "cache_read_input_tokens"), numafter(el, "cache_creation_input_tokens"), numafter(el, "output_tokens"), 0, 0)
      }
    } else if (c == "]" && d == 0) return
  }
}
function parse(l,    m, rest, p, u, us, mt, tail, head, ts, sess, model, id, req, key, cost, q, qt, qw, speed) {
  if (index(l, "\"type\":\"assistant\"") == 0) return
  m = index(l, "\"message\":{")
  if (!m) return
  tail = substr(l, length(l) > 3000 ? length(l) - 2999 : 1)
  head = substr(l, 1, 400)
  ts = strafter(head, "timestamp")
  if (ts == "") ts = strafter(tail, "timestamp")
  if (!okts(ts)) return
  # Claude only writes limits when one is hit: the window and when it ends.
  q = index(l, "\"quotaLimits\":{")
  if (q) {
    q = substr(l, q, 400)
    if (strafter(q, "status") == "rejected") {
      qt = strafter(q, "rateLimitType")
      qw = qt == "five_hour" ? 300 : (qt == "seven_day" ? 10080 : 0)
      if (qt != "") limit(clean(qt), qw, "", numafter(q, "resetsAt"), "rejected", "", substr(ts, 1, 19) "Z")
    }
  }
  mt = substr(l, m + 11, 300)
  model = strafter(mt, "model")
  if (model == "" || model == "<synthetic>") return
  rest = substr(l, m)
  p = index(rest, "\"stop_reason\":")
  if (!p) return
  rest = substr(rest, p)
  u = index(rest, "\"usage\":{")
  if (!u) return
  id = strafter(mt, "id"); req = strafter(tail, "requestId")
  key = id ":" req
  if (key != ":" && key == ST["last"]) return
  ST["last"] = key
  if (key != ":" && !first(key)) return
  us = substr(rest, u, 6000)
  sess = clean(strafter(tail, "sessionId"))
  cost = numafter(tail, "costUSD")
  speed = index(us, "\"speed\":\"fast\"") ? "fast" : "standard"
  add(sess, clean(model), speed, ts, numafter(us, "input_tokens"), numafter(us, "cache_read_input_tokens"), numafter(us, "cache_creation_input_tokens"), numafter(us, "output_tokens"), 0, int(cost * 1000000 + 0.5))
  if (index(us, "\"advisor_message\"")) advisors(sess, us, ts, speed)
  project(sess, base(strafter(tail, "cwd")))
}
'

# Codex: ~/.codex/sessions/**/*.jsonl. The model comes from the latest turn_context and the speed
# from the latest thread_settings_applied. A token_count carries the counters of the whole session
# and of the last request. The whole-session ones check the last request against the one before
# (they start over now and then, and a repeated event changes nothing). When they grew by more,
# because a request was interrupted before its own token_count, the token_usage_record events
# since the last snapshot account for the rest, and only if they add up exactly are they counted.
# Input includes what was cached. A forked session begins with a burst of copied history that the
# parent already counted, which ends at the first gap of a second. As in T3 Code (MIT).
CODEX_AWK='
# Reads the counters of the object at the start of s into a[1..6]: input, cached, cache write,
# output, reasoning, total. False if they are missing or do not add up.
function rd(s, a,    j) {
  j = index(s, "}"); if (j) s = substr(s, 1, j)
  if (!index(s, "\"input_tokens\":") || !index(s, "\"output_tokens\":")) return 0
  a[1] = numafter(s, "input_tokens"); a[2] = numafter(s, "cached_input_tokens"); a[3] = numafter(s, "cache_write_input_tokens")
  a[4] = numafter(s, "output_tokens"); a[5] = numafter(s, "reasoning_output_tokens")
  a[6] = index(s, "\"total_tokens\":") ? numafter(s, "total_tokens") : a[1] + a[4]
  return ok6(a)
}
function ok6(a,    j) {
  for (j = 1; j <= 6; j++) if (a[j] < 0 || a[j] != int(a[j])) return 0
  return a[2] + a[3] <= a[1] && a[5] <= a[4] && a[6] >= a[1] + a[4]
}
function ser(a) { return a[1] " " a[2] " " a[3] " " a[4] " " a[5] " " a[6] }
function bill(sess, model, speed, ts, a,    i) {
  i = a[1] - a[2] - a[3]; if (i < 0) i = 0
  add(sess, model, speed, ts, i, a[2], a[3], a[4], a[5], 0)
}
function rebase(c) {
  ST["prev"] = ser(c); ST["pend"] = ""
  if (c[1] + c[4] == 0) ST["seq"] = ""
}
# Whether this event is copied history of a forked session.
function forkcopy(ms) {
  if (ST["supp"] != 1) return 0
  if (ms - ST["anchor"] < 1000) { ST["anchor"] = ms; return 1 }
  ST["supp"] = 0; ST["sig"] = ""
  return 0
}
# Bills the pending records (pend) when, with the last request, they make up the gap between the
# previous snapshot (prev, split in p) and this one, c, exactly. The last record is the request that
# the snapshot reports, less what last says of it. False if they do not.
function bridge(prev, pend, p, c, last, sess,    n, r, f, j, k, sum, a, rem) {
  if (prev == "" || pend == "") return 0
  n = split(pend, r, ";")
  for (k = 1; k <= 6; k++) sum[k] = 0
  for (j = 1; j <= n; j++) { split(r[j], f, "|"); split(f[4], a, " "); for (k = 1; k <= 6; k++) sum[k] += a[k] }
  for (k = 1; k <= 6; k++) if (c[k] - p[k] != sum[k]) return 0
  split(r[n], f, "|"); split(f[4], a, " ")
  for (k = 1; k <= 6; k++) rem[k] = a[k] - last[k]
  if (!ok6(rem)) return 0
  for (j = 1; j <= n; j++) {
    split(r[j], f, "|"); split(f[4], a, " ")
    if (j == n) for (k = 1; k <= 6; k++) a[k] = rem[k]
    if (a[1] + a[4] > 0) bill(sess, f[2], f[3], f[1], a)
  }
  return 1
}
function parse(l,    h, pl, ts, ms, i, c, w, rl, pi, ps, id, plan, j, k, sess, u, last, cum, okl, hascum, okc, prev, pend, p, adv, restarted, seq, recon, sig, st) {
  h = substr(l, 1, 260)
  if (index(h, "\"type\":\"turn_context\"")) {
    pl = substr(l, index(l, "\"payload\":{"), 3000)
    if (strafter(pl, "model") != "") ST["model"] = clean(strafter(pl, "model"))
    return
  }
  if (index(h, "\"type\":\"session_meta\"")) {
    if (ST["meta"] == "") {
      ST["meta"] = 1
      pl = substr(l, index(l, "\"payload\":{"), 3000)
      id = strafter(pl, "id")
      if (id == "") id = strafter(pl, "session_id")
      if (id != "") ST["sess"] = clean(id)
      project(ST["sess"], base(strafter(pl, "cwd")))
      ts = strafter(h, "timestamp")
      if (okts(ts) && (index(l, "\"forked_from_id\":\"") || index(l, "\"parent_thread_id\":\""))) { ST["supp"] = 1; ST["anchor"] = tsms(ts) }
    }
    return
  }
  if (index(h, "\"payload\":{\"type\":\"thread_settings_applied\"")) {
    i = strafter(l, "service_tier")
    ST["speed"] = (i == "priority" || i == "fast") ? "fast" : (i == "ultrafast" ? "ultrafast" : "standard")
    return
  }
  sess = ST["sess"] != "" ? ST["sess"] : clean(fsess)
  if (index(h, "\"type\":\"token_usage_record\"")) {
    # A request, which only counts when a snapshot shows it was not reported. Kept until then.
    ts = strafter(h, "timestamp")
    j = index(l, "\"usage\":{")
    if (!okts(ts) || !j || ST["model"] == "" || !rd(substr(l, j + 8, 400), u)) return
    if (forkcopy(tsms(ts))) return
    ST["pend"] = ST["pend"] (ST["pend"] == "" ? "" : ";") ts "|" ST["model"] "|" (ST["speed"] == "" ? "standard" : ST["speed"]) "|" ser(u)
    return
  }
  if (index(h, "\"payload\":{\"type\":\"token_count\"") == 0) return
  ts = strafter(h, "timestamp")
  if (!okts(ts)) return
  # The limits come with every event, even ones with no usage.
  rl = index(l, "\"rate_limits\":{")
  if (rl) {
    rl = substr(l, rl, 1200)
    id = strafter(rl, "limit_id"); plan = strafter(rl, "plan_type")
    for (c = 1; c <= 2; c++) {
      pi = index(rl, c == 1 ? "\"primary\":{" : "\"secondary\":{")
      if (!pi) continue
      ps = substr(rl, pi, 200)
      w = numafter(ps, "window_minutes")
      if (w > 0 && id != "") limit(clean(id) (c == 1 ? ":primary" : ":secondary"), w, sprintf("%.2f", numafter(ps, "used_percent")), numafter(ps, "resets_at"), "ok", clean(plan), substr(ts, 1, 19) "Z")
    }
  }
  if (ST["model"] == "") return
  j = index(l, "\"last_token_usage\":{"); k = index(l, "\"total_token_usage\":{")
  if (!j && !k) return
  ms = tsms(ts)
  okl = j ? rd(substr(l, j + 19, 400), last) : 0
  hascum = k > 0
  okc = hascum ? rd(substr(l, k + 20, 400), cum) : 0
  if (forkcopy(ms)) {
    # Copied history, which the parent counted, but it is where the counters of this one start.
    sig = okl ? ser(last) : ""
    if (okc) rebase(cum)
    else if (!hascum && okl && sig != ST["sig"]) {
      if (ST["prev"] == "") { for (i = 1; i <= 6; i++) p[i] = 0 } else split(ST["prev"], p, " ")
      for (i = 1; i <= 6; i++) adv[i] = p[i] + last[i]
      ST["prev"] = ser(adv)
    }
    ST["sig"] = sig
    return
  }
  prev = ST["prev"]; pend = ST["pend"]
  if (prev != "") split(prev, p, " ")
  if (okc) rebase(cum)
  if (!okl || (hascum && !okc)) return
  # Zero requests are the size of the context, not a request.
  if (last[1] + last[4] == 0) { ST["sig"] = ""; return }
  if (okc && prev != "" && ser(cum) == prev) return
  if (last[6] != last[1] + last[4]) return
  sig = ser(last)
  st = ST["speed"] == "" ? "standard" : ST["speed"]
  if (okc) {
    # A session that a new Codex process resumed starts its counters again at this request.
    restarted = ser(cum) == sig
    seq = ts " " sig
    if (restarted && seq == ST["seq"]) { ST["prev"] = prev; return }
    if (prev == "") {
      for (i = 1; i <= 6; i++) adv[i] = cum[i] - last[i]
      recon = ok6(adv)
    } else {
      recon = 1
      for (i = 1; i <= 6; i++) if (cum[i] - p[i] != last[i]) recon = 0
    }
    if (!restarted && !recon && !bridge(prev, pend, p, cum, last, sess)) return
    if (restarted) ST["seq"] = seq
  } else {
    if (sig == ST["sig"]) return
    if (prev == "") { for (i = 1; i <= 6; i++) p[i] = 0 }
    for (i = 1; i <= 6; i++) adv[i] = p[i] + last[i]
    if (!ok6(adv)) return
    ST["prev"] = ser(adv)
  }
  ST["sig"] = sig
  bill(sess, ST["model"], st, ts, last)
}
'

# Pi: ~/.pi/agent/sessions/**/*.jsonl. A session line names the session; message and usage lines
# carry the counters and the cost Pi worked out. Written from Pi source and made-up files: no Pi was
# at hand to try it on.
PI_AWK='
function parse(l,    t, ts, u, us, mt, prov, model, id, cost, role) {
  if (index(l, "{\"type\":\"session\"")) {
    if (strafter(l, "id") != "") ST["sess"] = clean(strafter(l, "id"))
    if (strafter(l, "cwd") != "") ST["proj"] = base(strafter(l, "cwd"))
    return
  }
  u = index(l, "\"usage\":{")
  if (!u || ST["sess"] == "") return
  ts = strafter(substr(l, 1, 400), "timestamp")
  if (!okts(ts)) return
  id = strafter(substr(l, 1, 400), "id")
  if (id != "" && id == ST["last"]) return
  ST["last"] = id
  mt = substr(l, 1, u)
  role = strafter(mt, "role")
  prov = strafter(mt, "provider"); model = strafter(mt, "responseModel")
  if (model == "") model = strafter(mt, "model")
  if (role == "assistant" && model != "" && prov != "") model = prov "/" model
  else if (model == "" || role == "toolResult") model = "tools-summaries"
  us = substr(l, u, 600)
  t = index(us, "\"cost\":{")
  cost = t ? numafter(substr(us, t), "total") : 0
  if (t) us = substr(us, 1, t - 1)
  add(ST["sess"], clean(model), "standard", ts, numafter(us, "input"), numafter(us, "cacheRead"), numafter(us, "cacheWrite"), numafter(us, "output"), numafter(us, "reasoning"), int(cost * 1000000 + 0.5))
  project(ST["sess"], ST["proj"])
}
'

# Gemini CLI: ~/.gemini/tmp/<project>/chats/*.jsonl, sub-agents in a folder of their parent's. The
# first line names the session, and a message is written again each time it changes, so the first
# line of a message that has tokens counts. Input includes what was cached, and the thinking is not
# part of the output, so it is added to it. The tool tokens are input that is not in the input.
# Before 0.39, Gemini CLI kept a session as one JSON document, which is not read.
GEMINI_AWK='
function parse(l,    j, tk, id, ts, model, inp, c, o, th, tl, sess) {
  j = index(l, "\"tokens\":{")
  if (!j) {
    if (ST["sess"] == "" && index(l, "\"projectHash\":")) ST["sess"] = clean(strafter(l, "sessionId"))
    return
  }
  if (strafter(substr(l, 1, 400), "type") != "gemini") return
  tk = substr(l, j + 9, 400); tk = substr(tk, 1, objend(tk))
  inp = numafter(tk, "input"); c = numafter(tk, "cached"); o = numafter(tk, "output"); th = numafter(tk, "thoughts"); tl = numafter(tk, "tool")
  if (inp + o + th + tl == 0) return
  ts = strafter(substr(l, 1, 400), "timestamp")
  id = strafter(substr(l, 1, 200), "id")
  model = strafter(substr(l, j), "model")
  if (model == "") model = strafter(l, "model")
  if (!okts(ts) || model == "" || model == "unknown") return
  sess = ST["sess"] != "" ? ST["sess"] : clean(fsess)
  if (id != "" && !first("gemini|" sess "|" id)) return
  inp -= c; if (inp < 0) inp = 0
  add(sess, clean(model), "standard", ts, inp + tl, c, 0, o + th, th, 0)
  project(sess, base(fproj))
}
'

# Grok: ~/.grok/sessions/<folder>/<session>/updates.jsonl, where a finished turn says what it used,
# in all and by model, with what it cost in ticks of 1e-10 dollars. Input includes what was cached,
# and output the reasoning. A forked session repeats its parent's turns, so a turn counts once. As
# in T3 Code (MIT); no Grok was at hand to try it on.
GROK_AWK='
function gnum(s, k) { return numafter(s, k) }
function gcost(s) { return index(s, "\"costUsdTicks\":") ? numafter(s, "costUsdTicks") / 10000000000 : -1 }
function gtok(s) { return gnum(s, "inputTokens") + gnum(s, "outputTokens") }
function gadd(sess, pid, model, ts, s, cost,    i, cr, cw, o, re) {
  if (pid != "" && !first("grok|" sess "|" pid "|" model)) return
  cr = gnum(s, "cachedReadTokens"); cw = gnum(s, "cacheCreationTokens"); o = gnum(s, "outputTokens"); re = gnum(s, "reasoningTokens")
  i = gnum(s, "inputTokens") - cr - cw; if (i < 0) i = 0
  if (re > o) re = o
  add(sess, clean(model), "standard", ts, i, cr, cw, o, re, cost > 0 ? int(cost * 1000000 + 0.5) : 0)
}
function parse(l,    j, us, mu, rest, me, top, mus, sess, pid, ms, ts, tc, n, name, body, nm, MN, MB, MC, used, untk, left, k) {
  if (!index(l, "\"sessionUpdate\":\"turn_completed\"")) return
  j = index(l, "\"usage\":{")
  if (!j) return
  us = substr(l, j + 8); us = substr(us, 1, objend(us))
  sess = clean(strafter(l, "sessionId")); pid = clean(strafter(l, "prompt_id"))
  if (sess == "") return
  if (index(l, "\"agentTimestampMs\":")) ms = numafter(l, "agentTimestampMs")
  else { ms = numafter(l, "timestamp"); if (ms < 1e12) ms *= 1000 }
  if (ms <= 0) return
  ts = isots(ms)
  top = us; mus = ""
  mu = index(us, "\"modelUsage\":{")
  if (mu) {
    rest = substr(us, mu + 13); me = objend(rest)
    top = substr(us, 1, mu - 1) substr(rest, me + 1); mus = substr(rest, 2, me - 2)
  }
  project(sess, base(fproj))
  tc = gcost(top)
  while (match(mus, /"[^"]+":\{[^}]*\}/)) {
    body = substr(mus, RSTART, RLENGTH); mus = substr(mus, RSTART + RLENGTH)
    name = substr(body, 2, index(substr(body, 2), "\"") - 1)
    body = substr(body, length(name) + 4)
    if (name == "" || gtok(body) == 0) continue
    MN[++n] = name; MB[n] = body; MC[n] = gcost(body)
    if (MC[n] >= 0) used += MC[n]; else untk += gtok(body)
  }
  if (n == 0) {
    if (gtok(top) > 0) gadd(sess, pid, "grok", ts, top, tc)
    return
  }
  # A model without a cost of its own has a share of what the turn cost beyond the others.
  left = tc < 0 ? -1 : tc - used; if (tc >= 0 && left < 0) left = 0
  for (k = 1; k <= n; k++) {
    if (MC[k] < 0 && left >= 0 && untk > 0) MC[k] = left * gtok(MB[k]) / untk
    gadd(sess, pid, MN[k], ts, MB[k], MC[k])
  }
}
'

# Muse: ~/.local/share/muse/sessions/**/session.jsonl. A model_completed (or, for its reviews,
# automated_review_completed) event says what one inference used. Its cache counts are part of the
# input, and reasoning part of the output. A record copied into another session keeps the ID of
# the inference it came from. As in T3 Code (MIT); no Muse was at hand to try it on.
MUSE_AWK='
function parse(l,    e, ev, kind, model, m, u, us, inp, cr, cw, o, re, sess, key) {
  if (!index(l, "\"payload_type\":\"runtime.session\"")) return
  e = index(l, "\"event\":{")
  if (!e) return
  ev = substr(l, e + 8); ev = substr(ev, 1, objend(ev))
  kind = strafter(ev, "kind")
  if (kind != "model_completed" && kind != "automated_review_completed") return
  m = index(ev, "\"model\":{")
  model = m ? strafter(substr(ev, m), "model_id") : strafter(ev, "model")
  u = index(ev, "\"usage\":{")
  if (!u || model == "") return
  us = substr(ev, u + 8); us = substr(us, 1, objend(us))
  inp = numafter(us, "input_tokens"); o = numafter(us, "output_tokens")
  if (index(us, "\"cache_read_tokens\":")) cr = numafter(us, "cache_read_tokens")
  else if (index(us, "\"cached_input_tokens\":")) cr = numafter(us, "cached_input_tokens")
  else cr = numafter(us, "cached_tokens")
  if (cr > inp) cr = inp
  cw = numafter(us, "cache_write_tokens"); if (cw > inp - cr) cw = inp - cr
  re = numafter(us, "reasoning_tokens"); if (re > o) re = o
  if (inp + o == 0) return
  if (!index(l, "\"stream\":{")) return
  sess = clean(strafter(substr(l, index(l, "\"stream\":{")), "id"))
  key = strafter(l, "source_run_record_id")
  if (key == "") key = strafter(substr(l, 1, 300), "id")
  if (sess == "" || (key != "" && !first("muse|" key))) return
  add(sess, clean(model), "standard", isots(int(numafter(l, "recorded_at") / 1000)), inp - cr - cw, cr, cw, o, re, 0)
}
'

# The report is made in two steps. The first adds up what every file said (a session can have
# several files, and so can its sub-agents) and keeps only what the hub does not have yet, unless
# all is 1; it also leaves the full totals in agg, which becomes sent.tsv once the hub has them.
# The second step, after sort, writes the request bodies.
# shellcheck disable=SC2016
REPORT1_AWK='
function sev(t) { return t == "ok" ? 0 : 1 }
BEGIN {
  while ((getline line < sent) > 0) SENT[line] = 1
  close(sent)
}
$1 == "T" { if (!($2 in TS) || sev($3) > sev(TS[$2])) TS[$2] = $3; next }
$1 == "R" {
  k = $2 "\t" $3 "\t" $4 "\t" $5 "\t" $6
  if (!(k in N)) { RK[++nk] = k; for (c = 7; c <= 13; c++) V[k, c] = 0 }
  N[k] = 1
  for (c = 7; c <= 13; c++) V[k, c] += $c
  next
}
$1 == "M" {
  k = $2 "\t" $3
  if (!(k in MF)) { MK[++nm] = k; MF[k] = $5; ML[k] = $6; MP[k] = "" }
  if ($5 < MF[k]) MF[k] = $5
  if ($6 > ML[k]) ML[k] = $6
  if (MP[k] == "") MP[k] = $4
  next
}
$1 == "L" {
  k = $2 "\t" $3
  if (!(k in LS) || $9 >= LS[k]) { if (!(k in LS)) LK[++nl] = k; LS[k] = $9; LV[k] = $4 "\t" $5 "\t" $6 "\t" $7 "\t" $8 "\t" $9 }
}
function out(line,    dirty) {
  print line > agg
  dirty = all || !(line in SENT)
  return dirty
}
END {
  # The tools and limits are small, so one change sends them all.
  for (t in TS) { tl[++nt] = "T\t" t "\t" TS[t]; if (out(tl[nt])) chg = 1 }
  for (j = 1; j <= nl; j++) { ll[j] = "L\t" LK[j] "\t" LV[LK[j]]; if (out(ll[j])) chg = 1 }
  if (chg) { for (j = 1; j <= nt; j++) print tl[j]; for (j = 1; j <= nl; j++) print ll[j] }
  for (j = 1; j <= nk; j++) {
    k = RK[j]; line = "U\t" k
    for (c = 7; c <= 13; c++) line = line sprintf("\t%.0f", V[k, c])
    if (out(line)) print line
  }
  for (j = 1; j <= nm; j++) {
    k = MK[j]; line = "S\t" k "\t" MP[k] "\t" MF[k] "\t" ML[k]
    if (out(line)) print line
  }
  close(agg)
}
'

# shellcheck disable=SC2016
REPORT2_AWK='
function chunk(    f, s, i, first) {
  # A report that is shown is a whole document even when it is empty.
  if (mode != "print" && ((nu + ns == 0 && n > 0) || nu + ns + nl + nt == 0)) return
  s = "{\"v\":1,\"tools\":[" (n == 0 ? tj : "") "],\"sessions\":["
  for (i = 1; i <= ns; i++) s = s (i > 1 ? "," : "") sj[i]
  s = s "],\"usage\":["
  for (i = 1; i <= nu; i++) s = s (i > 1 ? "," : "") uj[i]
  s = s "],\"limits\":[" (n == 0 ? lj : "") "]}"
  n++
  if (mode == "print") print s
  else { f = outdir "/chunk." n ".json"; print s > f; close(f) }
  nu = 0; ns = 0
}
$1 == "T" { tj = tj (tj == "" ? "" : ",") sprintf("{\"tool\":\"%s\",\"status\":\"%s\"}", $2, $3); nt++; next }
$1 == "L" {
  lj = lj (lj == "" ? "" : ",") sprintf("{\"tool\":\"%s\",\"id\":\"%s\",\"window\":%d,\"used\":%s,\"resets\":%.0f,\"status\":\"%s\",\"plan\":\"%s\",\"seen\":\"%s\"}", $2, $3, $4, $5 == "" ? "null" : $5, $6, $7, $8, $9)
  nl++; next
}
$1 == "U" {
  uj[++nu] = sprintf("{\"tool\":\"%s\",\"session\":\"%s\",\"model\":\"%s\",\"speed\":\"%s\",\"hour\":\"%s\",\"in\":%s,\"cr\":%s,\"cw\":%s,\"out\":%s,\"reason\":%s,\"n\":%s,\"cost\":%.6f}", $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13 / 1000000)
  if (mode != "print" && nu >= maxrows) chunk()
  next
}
$1 == "S" {
  sj[++ns] = sprintf("{\"tool\":\"%s\",\"id\":\"%s\",\"project\":\"%s\",\"first\":\"%s\",\"last\":\"%s\"}", $2, $3, $4, $5, $6)
  if (mode != "print" && ns >= maxrows) chunk()
}
END { chunk() }
'

# OpenCode before it moved to SQLite: storage/message/<session>/<message>.json, one message to a
# file, written out with indents, and storage/session/<project>/<session>.json with the folder. A
# line here is a path, a tab and the whole file. A message that OpenCode has since moved into its
# database (whose IDs come in keys) is counted there.
# shellcheck disable=SC2016
OCJ_AWK='
function parse(l,    t, p, id, sess, j, tk, ca, inp, o, re, cr, cw, mo, model, ms, cost) {
  t = index(l, "\t"); p = substr(l, 1, t - 1); l = substr(l, t + 1)
  gsub(/": +/, "\":", l)
  if (index(p, "/storage/session/")) { if (strafter(l, "id") != "") project(clean(strafter(l, "id")), base(strafter(l, "directory"))); return }
  if (!index(l, "\"role\":\"assistant\"")) return
  id = p; sub(/.*\//, "", id); sub(/\.json$/, "", id)
  sess = p; sub(/\/[^\/]*$/, "", sess); sub(/.*\//, "", sess)
  if (("opencode|" id) in OTHER) return
  j = index(l, "\"tokens\":{")
  if (!j) return
  tk = substr(l, j + 9); tk = substr(tk, 1, objend(tk))
  inp = numafter(tk, "input"); o = numafter(tk, "output"); re = numafter(tk, "reasoning")
  ca = index(tk, "\"cache\":{")
  cr = ca ? numafter(substr(tk, ca), "read") : 0; cw = ca ? numafter(substr(tk, ca), "write") : 0
  if (inp + o + re + cr + cw == 0) return
  j = index(l, "\"model\":{")
  if (j) {
    mo = substr(l, j + 8); mo = substr(mo, 1, objend(mo))
    model = strafter(mo, "id"); if (model == "") model = strafter(mo, "modelID")
  }
  if (model == "") model = strafter(l, "modelID")
  j = index(l, "\"time\":{"); ms = j ? numafter(substr(l, j), "created") : 0
  if (model == "" || ms <= 0) return
  cost = numafter(l, "cost")
  add(clean(sess), clean(model), "standard", isots(ms), inp, cr, cw, o + re, re, cost > 0 ? int(cost * 1000000 + 0.5) : 0)
}
'

# Python reads OpenCode when there is no sqlite3 (Debian servers often have python3 and no sqlite3).
OC_PY='import sqlite3, sys, urllib.parse
c = sqlite3.connect("file:" + urllib.parse.quote(sys.argv[1]) + "?mode=ro", uri=True, timeout=2)
for q in sys.argv[2:]:
    for r in c.execute(q):
        print("\t".join("" if v is None else str(v) for v in r))'

# Antigravity keeps each conversation in SQLite, with what a request used in protobuf, which only
# Python reads here. It prints the usage lines of the awk programs (R and M) for every database
# under the directories it is given. A backup or a copy of a conversation holds the same responses,
# so a response counts once, by its ID. A request that has only a model number takes the name that
# other requests give that number, then the one in MODELS. Field numbers, models and the names they
# are priced under as in T3 Code (MIT).
# shellcheck disable=SC2016
AG_PY='import os, re, sqlite3, sys, time, urllib.parse
cutoff = int(sys.argv[1])
MODELS = {246: "gemini-2.5-pro", 312: "gemini-2.5-flash", 313: "gemini-2.5-flash-thinking", 329: "gemini-2.5-flash-thinking",
  330: "gemini-2.5-flash-lite", 281: "claude-sonnet-4", 282: "claude-sonnet-4", 290: "claude-opus-4", 291: "claude-opus-4",
  333: "claude-sonnet-4-5", 334: "claude-sonnet-4-5", 340: "claude-haiku-4-5", 341: "claude-haiku-4-5", 342: "gpt-oss-120b-medium",
  1026: "claude-opus-4-6", 1035: "claude-sonnet-4-6", 1016: "gemini-3.1-pro", 1036: "gemini-3.1-pro", 1037: "gemini-3.1-pro",
  1018: "gemini-3-flash-preview", 1084: "gemini-3-flash-preview", 1047: "gemini-3-flash-preview", 1020: "gemini-3.5-flash-medium",
  1021: "gemini-3.1-flash-image", 1050: "gemini-3.1-flash-lite", 1071: "gemini-3.6-flash-high", 1072: "gemini-3.6-flash-medium",
  1073: "gemini-3.6-flash-low", 1132: "gemini-3.5-flash-high", 1133: "gemini-3.5-flash-high", 1187: "gemini-3.5-flash-extra-low",
  1196: "gemini-3.6-flash", 1266: "gemini-3.6-flash", 1298: "gemini-3.7-flash-high", 1299: "gemini-3.7-flash-medium",
  1300: "gemini-3.7-flash-low", 1301: "gemini-3.7-flash-tiered", 1318: "gemini-3.8-flash-high", 1319: "gemini-3.8-flash-medium",
  1320: "gemini-3.8-flash-low", 1322: "gemini-3.8-flash-tiered", 1402: "claude-opus-5-5", 1417: "gemini-4-argon",
  1418: "gemini-4-argon", 1419: "gemini-4-argon", 1427: "gemini-4-carbon", 1437: "gemini-4-carbon", 1525: "gemini-4-hydrogen",
  1526: "gemini-4-hydrogen", 1527: "gemini-4-hydrogen", 1532: "gemini-4-neon", 1533: "gemini-4-neon",
  1537: "gemini-pro-orchestrator-neon", 1667: "gemini-pro-orchestrator", 1669: "gemini-4-hydrogen-orchestrator",
  1681: "gemini-pro-orchestrator-argon"}
RATED = {"gemini-3.7-flash-safety-le": "gemini-3.7-flash", "gemini-pro-orchestrator-neon": "gemini-4-neon",
  "gemini-pro-orchestrator-argon": "gemini-4-argon", "gemini-pro-orchestrator-g1-pro": "gemini-4-argon",
  "gemini-pro-orchestrator": "gemini-4-carbon"}
PLACEHOLDER = re.compile(r"gemini-3-flash-(agent(-[ab])?|[ab])")
VARIANT = re.compile(r"-(extra-low|low|medium|high|tiered|control|thinking|agent|orchestrator|trial|n|r)$")
def fields(b):
    out, i = {}, 0
    def varint():
        nonlocal i
        v = s = 0
        while True:
            c = b[i]; i += 1
            v |= (c & 127) << s; s += 7
            if c < 128: return v
            if s > 63: raise ValueError("varint")
    while i < len(b):
        t = varint(); n, w = t >> 3, t & 7
        if n == 0: raise ValueError("field")
        if w == 0: v = varint()
        elif w in (1, 2, 5):
            ln = varint() if w == 2 else (8 if w == 1 else 4)
            if ln > len(b) - i: raise ValueError("short")
            v = bytes(b[i:i + ln]); i += ln
            if w != 2: continue
        else: raise ValueError("wire")
        out.setdefault(n, []).append(v)
    return out
def num(f, k):
    v = f.get(k, [0])[0]
    return v if isinstance(v, int) else 0
def raw(f, k):
    v = f.get(k, [None])[0]
    return v if isinstance(v, bytes) else None
def sub(f, k):
    v = raw(f, k)
    return fields(v) if v is not None else {}
def text(f, k):
    v = raw(f, k)
    return v.decode("utf-8").strip() if v is not None else ""
def stamp(f):
    s = num(f, 1)
    return s * 1000 + num(f, 2) // 1000000 if s > 0 else None
def name(n):
    n = re.sub(r"\s+", "-", re.sub(r"\s*\(([^)]*)\)\s*$", r"-\1", n.lower()))
    if n.startswith("claude-"):
        n = re.sub(r"^claude-(\d+(\.\d+)?)-(sonnet|opus|haiku)", r"claude-\3-\1", n).replace(".", "-")
    return n
def concrete(m):
    return bool(re.match(r"(gemini-\d|claude-(sonnet|opus|haiku)-\d|gpt-)", m)) and not PLACEHOLDER.fullmatch(m)
# Effort and routing variants are priced as their model.
def rated(m):
    if PLACEHOLDER.fullmatch(m): return "gemini-3.5-flash"
    if m in RATED: return RATED[m]
    m = VARIANT.sub("", m)
    return "gemini-3-flash-preview" if m == "gemini-3-flash" else m
learned = {}
def learn(i, m):
    if i <= 0 or not concrete(m): return
    if i not in learned: learned[i] = m
    elif learned[i] is not None and learned[i] != m and rated(learned[i]) != rated(m): learned[i] = None
def meta(b, step):
    root = fields(b)
    data = root if step else sub(root, 1)
    m = sub(data, 24) if step else data
    u = raw(data, 9 if step else 4)
    us = [fields(u)] if u is not None else []
    for r in data.get(28 if step else 17, []):
        if isinstance(r, bytes):
            ru = raw(fields(r), 2)
            if ru is not None: us.append(fields(ru))
    names = [name(text(m, k)) for k in ((12, 8) if step else (19, 21))]
    model = next((n for n in names if concrete(n)), "") or next((n for n in names if n and not re.match(r"model[_-]", n)), "")
    mid = num(m, 1 if step else 3) or (num(us[0], 1) if u is not None else 0)
    ts = (stamp(sub(data, 8)) or stamp(sub(data, 1))) if step else stamp(sub(sub(data, 9), 4))
    learn(mid, model)
    return model, mid, ts, us
seen, rows, sess, convs, bad = set(), {}, {}, [], 0
def walk(d):
    for root, dirs, files in os.walk(d):
        dirs.sort()
        for f in sorted(files):
            if f.endswith(".db"): yield os.path.join(root, f)
for d in sys.argv[2:]:
    for path in walk(d):
        sid = os.path.basename(path)[:-3]
        try:
            uri = "file:" + urllib.parse.quote(path) + "?mode=ro"
            try:
                c = sqlite3.connect(uri, uri=True, timeout=2)
                tables = {r[0] for r in c.execute("SELECT name FROM sqlite_master WHERE type = ?", ("table",))}
            except sqlite3.OperationalError:
                # A read-only connection can not open a WAL database whose -wal and -shm files are
                # missing, as Antigravity leaves them. immutable=1 reads it without them, but would
                # miss a write in the -wal file, so it is only the fallback.
                c = sqlite3.connect(uri + "&immutable=1", uri=True, timeout=2)
                tables = {r[0] for r in c.execute("SELECT name FROM sqlite_master WHERE type = ?", ("table",))}
            fallback = int(os.stat(path).st_mtime * 1000)
            gens = []
            if "gen_metadata" in tables:
                gens = [(i, meta(v, False)) for i, v in c.execute("SELECT idx, data FROM gen_metadata ORDER BY idx") if v is not None]
            traj = None
            if "trajectory_metadata_blob" in tables:
                for (v,) in c.execute("SELECT data FROM trajectory_metadata_blob"):
                    if traj is None and v is not None: traj = stamp(sub(fields(v), 2))
            steps = []
            if "steps" in tables:
                steps = [(i, meta(v, True)) for i, v in c.execute("SELECT idx, metadata FROM steps ORDER BY idx") if v is not None]
            c.close()
        except Exception:
            bad += 1
            continue
        gm = {i: e for i, e in gens}
        reqs = []
        for src, entries in (("step", steps), ("gen", gens)):
            for idx, (model, mid, ts, usages) in entries:
                g = gm.get(idx) if src == "step" else None
                for u in usages:
                    out = max(num(u, 3), num(u, 9) + num(u, 10))
                    t = (num(u, 2), num(u, 5), num(u, 4), out, min(out, num(u, 9)))
                    if sum(t[:4]) == 0: continue
                    # A retry can use another model than its step or generation.
                    i = num(u, 1) or mid
                    m = model if model and i in (0, mid) else (g[0] if g and i in (0, g[1]) else "")
                    ids = ["%d:%s" % (j, text(u, j)) for j in (11, 12, 7) if text(u, j)]
                    reqs.append((m, i, ts or traj or fallback, t, ids))
        convs.append((sid, reqs))
for sid, reqs in convs:
    for m, i, ms, t, ids in reqs:
        if any(x in seen for x in ids): continue
        seen.update(ids)
        if ms < cutoff: continue
        # A number given two models priced differently is not named by either, nor by MODELS.
        l = learned.get(i, "")
        m = (m if concrete(m) else "") or l or ("" if l is None else MODELS.get(i, "")) or m or ("antigravity-model-%d" % i if i > 0 else "antigravity-unknown")
        m = rated(m)
        h = time.strftime("%Y-%m-%dT%H", time.gmtime(ms // 1000))
        r = rows.setdefault((sid, m, h), [0] * 6)
        for j in range(5): r[j] += t[j]
        r[5] += 1
        at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(ms // 1000))
        f, last = sess.get(sid, (at, at))
        sess[sid] = (min(f, at), max(last, at))
for (sid, m, h), r in sorted(rows.items()):
    print("R\tantigravity\t%s\t%s\tstandard\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t0" % (sid, m, h, *r))
for sid, (f, l) in sorted(sess.items()):
    print("M\tantigravity\t%s\t\t%s\t%s" % (sid, f, l))
if bad: print("B\t%d" % bad)'

if stat -c %s /dev/null >/dev/null 2>&1; then STAT_GNU=1; else STAT_GNU=0; fi
sess_size() { if [ "$STAT_GNU" = 1 ]; then stat -c %s "$1" 2>/dev/null; else stat -f %z "$1" 2>/dev/null; fi; }
sess_mtime() { if [ "$STAT_GNU" = 1 ]; then stat -c %Y "$1" 2>/dev/null; else stat -f %m "$1" 2>/dev/null; fi; }
# The UTC hour of a Unix time, as YYYY-MM-DDTHH. BSD date, which macOS has, takes -r; its -d is
# something else, so it is not tried there.
sess_hour() {
  if [ "$OS" = Darwin ]; then
    date -u -r "$1" '+%Y-%m-%dT%H'
  else
    date -u -d "@$1" '+%Y-%m-%dT%H' 2>/dev/null || date -u -r "$1" '+%Y-%m-%dT%H'
  fi
}

sessions_init() {
  local now
  mkdir -p "$SDIR/f" || return 1
  chmod 700 "$STATE_DIR" "$SDIR" 2>/dev/null
  if [ "$(cat "$SDIR/version" 2>/dev/null)" != "$SESS_STATE" ]; then
    rm -f "$SDIR"/f/*.dat
    printf '%s\n' "$SESS_STATE" > "$SDIR/version"
  fi
  now=$(date +%s)
  SESS_CUTOFF=$(sess_hour $((now - SESSIONS_DAYS * 86400)))
  SESS_CUTOFF_MS=$(((now - SESSIONS_DAYS * 86400) * 1000))
}

# Prints "tool<TAB>directory" for every place that holds sessions. BIELD_SESSION_HOMES lists the
# home directories to read, separated by spaces; it is $HOME if not set. The tools own variables
# (CLAUDE_CONFIG_DIR and so on) only apply to the home of the user the agent runs as.
sess_dirs() {
  local home own c x p d g
  for home in ${BIELD_SESSION_HOMES:-$HOME}; do
    own=0
    [ "$home" = "$HOME" ] && own=1
    c="$home/.claude"
    [ "$own" = 1 ] && [ -n "${CLAUDE_CONFIG_DIR:-}" ] && c="$CLAUDE_CONFIG_DIR"
    [ -d "$c/projects" ] && printf 'claude\t%s\n' "$c/projects"
    x="$home/.codex"
    [ "$own" = 1 ] && [ -n "${CODEX_HOME:-}" ] && x="$CODEX_HOME"
    [ -d "$x/sessions" ] && printf 'codex\t%s\n' "$x/sessions"
    p="$home/.pi/agent"
    [ "$own" = 1 ] && [ -n "${PI_CODING_AGENT_DIR:-}" ] && p="$PI_CODING_AGENT_DIR"
    d="$p/sessions"
    [ "$own" = 1 ] && [ -n "${PI_CODING_AGENT_SESSION_DIR:-}" ] && d="$PI_CODING_AGENT_SESSION_DIR"
    [ -d "$d" ] && printf 'pi\t%s\n' "$d"
    x="$home/.local/share"
    [ "$own" = 1 ] && [ -n "${XDG_DATA_HOME:-}" ] && x="$XDG_DATA_HOME"
    [ -d "$x/opencode" ] && printf 'opencode\t%s\n' "$x/opencode"
    [ -d "$x/muse/sessions" ] && printf 'muse\t%s\n' "$x/muse/sessions"
    g="$home"
    [ "$own" = 1 ] && [ -n "${GEMINI_CLI_HOME:-}" ] && g="$GEMINI_CLI_HOME"
    [ -d "$g/.gemini/tmp" ] && printf 'gemini\t%s\n' "$g/.gemini/tmp"
    g="$home/.grok"
    [ "$own" = 1 ] && [ -n "${GROK_HOME:-}" ] && g="$GROK_HOME"
    [ -d "$g/sessions" ] && printf 'grok\t%s\n' "$g/sessions"
    # Antigravity's IDE, app and command line each keep their own conversations.
    for g in "$home/.gemini/antigravity" "$home/.gemini/antigravity-cli" "$home/.gemini/antigravity-ide" "$home/.config/antigravity"; do
      if [ -d "$g/conversations" ]; then printf 'antigravity\t%s\n' "$g/conversations"; elif [ -d "$g" ]; then printf 'antigravity\t%s\n' "$g"; fi
    done
  done
  return 0
}

# "size mtime path" of the session files of a tool ($1) under a directory ($2) that changed
# within SESSIONS_DAYS.
sess_list() {
  local fmt='%s %Y %n' opt=-c
  [ "$STAT_GNU" = 1 ] || { fmt='%z %m %N'; opt=-f; }
  case "$1" in
    gemini) find "$2" -type f -path '*/chats/*' -name '*.jsonl' -mtime "-$SESSIONS_DAYS" -exec stat "$opt" "$fmt" {} + 2>/dev/null ;;
    grok) find "$2" -type f -name updates.jsonl -mtime "-$SESSIONS_DAYS" -exec stat "$opt" "$fmt" {} + 2>/dev/null ;;
    muse) find "$2" -type f -name session.jsonl -mtime "-$SESSIONS_DAYS" -exec stat "$opt" "$fmt" {} + 2>/dev/null ;;
    *) find "$2" -type f -name '*.jsonl' -mtime "-$SESSIONS_DAYS" -exec stat "$opt" "$fmt" {} + 2>/dev/null ;;
  esac
}

# The folder of the project a session file is about, for the tools that do not write it in the
# file: Gemini CLI keeps it next to the chats, and Grok names the session folder after it.
sess_project() {
  local d
  case "$1" in
    gemini)
      d="${2%%/chats/*}"
      [ -f "$d/.project_root" ] && head -n 1 "$d/.project_root" 2>/dev/null
      ;;
    grok)
      d="${2%/*}"
      d="${d%/*}"
      if [ -f "$d/.cwd" ]; then
        head -n 1 "$d/.cwd" 2>/dev/null
      else
        # A folder name is the path with %2F for each slash, so the part after the last one.
        d="${d##*/}"
        d="${d##*%2F}"
        d="${d##*%2f}"
        printf '%s' "$d" | sed 's/%20/ /g'
      fi
      ;;
  esac
}

# The file in $SDIR/f that holds what is known about a source file. Its name comes from a checksum
# of the path; the first line of the file says which path it is, so a clash gets another name.
sess_dat() {
  local a b id first
  read -r a b _ <<EOF
$(printf '%s' "$1" | cksum)
EOF
  id="$a-$b"
  while [ -f "$SDIR/f/$id.dat" ]; do
    IFS=$'\t' read -r _ first _ < "$SDIR/f/$id.dat"
    [ "$first" = "$1" ] && break
    id="$id-c"
  done
  printf '%s/f/%s.dat' "$SDIR" "$id"
}

# The lines of a file that can matter to the awk program of a tool, so that awk sees a few
# percent of what the file holds.
sess_filter() {
  case "$1" in
    claude) grep -a -F -e '"usage":{' -e '"quotaLimits":{' ;;
    codex) grep -a -F -e '"session_meta"' -e '"turn_context"' -e '"token_count"' -e '"token_usage_record"' -e '"thread_settings_applied"' ;;
    gemini) grep -a -F -e '"tokens":{' -e '"projectHash":' ;;
    grok) grep -a -F -e '"turn_completed"' ;;
    muse) grep -a -F -e '"model_completed"' -e '"automated_review_completed"' ;;
    *) grep -a -F -e '"usage":{' -e '{"type":"session"' ;;
  esac
}
sess_prog() {
  case "$1" in
    claude) printf '%s' "$CLAUDE_AWK" ;;
    codex) printf '%s' "$CODEX_AWK" ;;
    gemini) printf '%s' "$GEMINI_AWK" ;;
    grok) printf '%s' "$GROK_AWK" ;;
    muse) printf '%s' "$MUSE_AWK" ;;
    *) printf '%s' "$PI_AWK" ;;
  esac
}

# A checksum of the first 512 bytes of a file, or of the first n if n is less.
sess_guard() {
  local n="$2"
  [ "$n" -gt 512 ] && n=512
  head -c "$n" "$1" 2>/dev/null | cksum | tr ' ' -
}

# Reads what is new in one JSONL file: from where the last run stopped to the last complete line,
# so a line that is still being written is read next time. A file that shrank, or begins
# differently, is read again from the start.
sess_scan_file() {
  local tool="$1" size="$2" path="$3" dat off hd nhead last plen size2 consumed have fsess rc keys=""
  dat=$(sess_dat "$path")
  case "$tool" in claude | gemini | grok | muse) keys="$SDIR/keys.tsv" ;; esac
  off=0
  hd=""
  have=0
  if [ -f "$dat" ]; then
    IFS=$'\t' read -r _ _ off _ hd < "$dat"
    have=1
  fi
  # The first bytes of the part that was read tell a file that grew from one that was written
  # again: they do not change when a file grows.
  if [ "$have" = 1 ] && [ "${off:-0}" -gt 0 ]; then
    nhead=$(sess_guard "$path" "$off")
    if [ "$size" -lt "$off" ] || [ "$nhead" != "$hd" ]; then
      have=0
      off=0
    fi
  fi
  [ "$have" = 1 ] || off=0
  last=$(tail -c 1 "$path" 2>/dev/null | od -An -tx1 | tr -d ' \n')
  plen=0
  [ "$last" != 0a ] && plen=$(tail -n 1 "$path" 2>/dev/null | wc -c | tr -d ' ')
  # A file that grew meanwhile is left for next time.
  size2=$(sess_size "$path")
  [ "$size2" = "$size" ] || return 0
  consumed=$((size - plen))
  [ "$consumed" -ge "$off" ] || consumed=$off
  fsess=${path##*/}
  fsess=${fsess%.jsonl}
  [ "${#fsess}" -gt 36 ] && fsess=${fsess: -36}
  {
    [ "$have" = 1 ] && tail -n +2 "$dat"
    printf '@@DATA\n'
    [ "$consumed" -gt "$off" ] && tail -c +$((off + 1)) "$path" | head -c $((consumed - off)) | sess_filter "$tool"
  } | LC_ALL=C awk -v tool="$tool" -v cutoff="$SESS_CUTOFF" -v fsess="$fsess" -v fproj="$(sess_project "$tool" "$path")" -v own="${dat##*/}" -v keys="$keys" "$SESS_AWK$(sess_prog "$tool")" > "$dat.new"
  rc=$?
  if [ "$rc" -ne 0 ]; then
    rm -f "$dat.new"
    printf '%s\tunreadable\n' "$tool" >> "$SDIR/status.new"
    return 1
  fi
  nhead=$(sess_guard "$path" "$consumed")
  { printf 'O\t%s\t%s\t%s\t%s\n' "$path" "$consumed" "$size" "$nhead"; cat "$dat.new"; } > "$dat.tmp" && mv -f "$dat.tmp" "$dat"
  # The responses it counted, so that the files read after it in this round skip them.
  [ -n "$keys" ] && awk -F '\t' -v own="${dat##*/}" '$1 == "K" { print own "\t" $2 }' "$dat.new" >> "$keys"
  rm -f "$dat.new"
}

# Runs SQL statements on a database and prints the rows, tab separated: with sqlite3 if there is
# one, else with python3. Returns 3 if there is neither.
sess_sql() {
  local db="$1" s sql="" out
  shift
  if command -v sqlite3 >/dev/null 2>&1; then
    for s in "$@"; do sql="$sql$s;"; done
    out=$(sqlite3 -readonly -cmd '.timeout 2000' -separator "$TAB" "$db" "$sql" 2>/dev/null) && { printf '%s\n' "$out"; return 0; }
  fi
  if command -v python3 >/dev/null 2>&1; then
    out=$(python3 -I -c "$OC_PY" "$db" "$@" 2>/dev/null) && { printf '%s\n' "$out"; return 0; }
    return 1
  fi
  command -v sqlite3 >/dev/null 2>&1 && return 1
  return 3
}

# What OpenCode saved: D (session, directory), U (session, model, hour, in, cr, cw, out, reason,
# requests, cost in millionths of a dollar) and S (session, first, last) lines. OpenCode keeps one
# row per message, with its tokens in JSON, in session_message or, in older versions, message.
# Input is uncached, output leaves reasoning out, and a cost of 0 means OpenCode did not know it.
sess_oc_rows() {
  local db="$1" tables tbl cond dirq t="data" f all
  tables=$(sess_sql "$db" "SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('session_message', 'message', 'session_v2', 'session')") || return $?
  if printf '%s\n' "$tables" | grep -qx session_message; then
    tbl=session_message
    cond="type = 'assistant'"
  elif printf '%s\n' "$tables" | grep -qx message; then
    tbl=message
    cond="json_extract(data, '\$.role') = 'assistant'"
  else
    return 0
  fi
  if printf '%s\n' "$tables" | grep -qx session_v2; then
    dirq="SELECT 'D', id, directory FROM session_v2"
  elif printf '%s\n' "$tables" | grep -qx session; then
    dirq="SELECT 'D', id, directory FROM session"
  else
    dirq="SELECT 'D', '', ''"
  fi
  # A message that is still being written has no tokens yet, and is not a request.
  all="COALESCE(json_extract($t, '\$.tokens.input'), 0) + COALESCE(json_extract($t, '\$.tokens.cache.read'), 0)
       + COALESCE(json_extract($t, '\$.tokens.cache.write'), 0) + COALESCE(json_extract($t, '\$.tokens.output'), 0)
       + COALESCE(json_extract($t, '\$.tokens.reasoning'), 0)"
  f="FROM $tbl WHERE $cond AND time_created >= $SESS_CUTOFF_MS AND ($all) > 0"
  sess_sql "$db" "$dirq" \
    "SELECT 'U', session_id, COALESCE(json_extract($t, '\$.model.id'), json_extract($t, '\$.modelID'), ''),
       strftime('%Y-%m-%dT%H', time_created / 1000, 'unixepoch'),
       SUM(COALESCE(json_extract($t, '\$.tokens.input'), 0)),
       SUM(COALESCE(json_extract($t, '\$.tokens.cache.read'), 0)),
       SUM(COALESCE(json_extract($t, '\$.tokens.cache.write'), 0)),
       SUM(COALESCE(json_extract($t, '\$.tokens.output'), 0) + COALESCE(json_extract($t, '\$.tokens.reasoning'), 0)),
       SUM(COALESCE(json_extract($t, '\$.tokens.reasoning'), 0)), COUNT(*),
       CAST(ROUND(SUM(CASE WHEN COALESCE(json_extract($t, '\$.cost'), 0) > 0 THEN json_extract($t, '\$.cost') ELSE 0 END) * 1000000) AS INTEGER)
     $f GROUP BY 2, 3, 4" \
    "SELECT 'S', session_id, strftime('%Y-%m-%dT%H:%M:%SZ', MIN(time_created) / 1000, 'unixepoch'),
       strftime('%Y-%m-%dT%H:%M:%SZ', MAX(time_created) / 1000, 'unixepoch') $f GROUP BY 2"
}

# Reads every OpenCode database in a directory again when it changed, or changed lately (the
# time stamps are only to the second). What comes out is already a total, so no offset is kept.
sess_opencode() {
  local db dat sig m1 m2 now out rc osig
  for db in "$1"/opencode.db "$1"/opencode-*.db; do
    [ -f "$db" ] || continue
    dat=$(sess_dat "$db")
    now=$(date +%s)
    m1=$(sess_mtime "$db")
    m2=$(sess_mtime "$db-wal")
    [ "${m2:-0}" -gt "${m1:-0}" ] && m1=$m2
    sig="$(sess_size "$db") $(sess_mtime "$db") $(sess_size "$db-wal") ${m2:-}"
    if [ -f "$dat" ]; then
      IFS=$'\t' read -r _ _ osig < "$dat"
      if [ "$osig" = "$sig" ] && [ $((now - ${m1:-0})) -gt 120 ]; then
        printf 'opencode\tok\n' >> "$SDIR/status.new"
        continue
      fi
    fi
    out=$(sess_oc_rows "$db")
    rc=$?
    case "$rc" in
      0) ;;
      3) printf 'opencode\tneeds-sqlite\n' >> "$SDIR/status.new"; continue ;;
      *) printf 'opencode\tunreadable\n' >> "$SDIR/status.new"; continue ;;
    esac
    printf 'opencode\tok\n' >> "$SDIR/status.new"
    {
      printf 'O\t%s\t%s\n' "$db" "$sig"
      printf '%s\n' "$out" | LC_ALL=C awk -F '\t' -v cutoff="$SESS_CUTOFF" '
        function clean(s) { gsub(/[\001-\037\177"\\]/, "", s); return s }
        function base(p) { gsub(/\/+$/, "", p); sub(/.*\//, "", p); return substr(clean(p), 1, 80) }
        $1 == "D" { DIR[$2] = $3; next }
        $1 == "U" && $3 != "" && $4 >= cutoff {
          printf "R\topencode\t%s\t%s\tstandard\t%s\t%.0f\t%.0f\t%.0f\t%.0f\t%.0f\t%.0f\t%.0f\n", clean($2), clean($3), $4, $5, $6, $7, $8, $9, $10, $11
          HAS[$2] = 1
        }
        $1 == "S" { FI[$2] = $3; LA[$2] = $4 }
        END { for (s in FI) if (s in HAS) printf "M\topencode\t%s\t%s\t%s\t%s\n", clean(s), base(DIR[s]), FI[s], LA[s] }'
    } > "$dat.tmp" && mv -f "$dat.tmp" "$dat"
  done
  if [ -d "$1/storage/message" ]; then
    sess_oc_legacy "$1"
    grep -q '^opencode' "$SDIR/status.new" || printf 'opencode\tok\n' >> "$SDIR/status.new"
  fi
}

# Reads OpenCode's JSON files, from before its database, again when they or the database changed.
sess_oc_legacy() {
  local st="$1/storage" dat sig osig db t
  [ -d "$st/message" ] || return 0
  dat=$(sess_dat "$st")
  sig=$({ sess_list_json "$st/message"; sess_list_db "$1"; } | LC_ALL=C sort | cksum | tr ' ' -)
  if [ -f "$dat" ]; then
    IFS=$'\t' read -r _ _ osig < "$dat"
    [ "$osig" = "$sig" ] && return 0
  fi
  : > "$SDIR/ocids.tsv"
  for db in "$1"/opencode.db "$1"/opencode-*.db; do
    [ -f "$db" ] || continue
    for t in $(sess_sql "$db" "SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('session_message', 'message')" 2>/dev/null); do
      sess_sql "$db" "SELECT id FROM $t" 2>/dev/null | awk '{ print "db\topencode|" $0 }' >> "$SDIR/ocids.tsv"
    done
  done
  {
    printf 'O\t%s\t%s\n' "$st" "$sig"
    {
      printf '@@DATA\n'
      for t in message session; do
        [ -d "$st/$t" ] || continue
        find "$st/$t" -type f -name '*.json' -exec awk 'FNR == 1 { if (b != "") print b; b = FILENAME "\t" } { b = b $0 } END { if (b != "") print b }' {} + 2>/dev/null
      done
    } | LC_ALL=C awk -v tool=opencode -v cutoff="$SESS_CUTOFF" -v own=json -v keys="$SDIR/ocids.tsv" "$SESS_AWK$OCJ_AWK" | grep -v '^[KS]'
  } > "$dat.tmp" && mv -f "$dat.tmp" "$dat"
}

# "size mtime path" of the JSON files under a directory that changed within SESSIONS_DAYS.
sess_list_json() {
  if [ "$STAT_GNU" = 1 ]; then
    find "$1" -type f -name '*.json' -mtime "-$SESSIONS_DAYS" -exec stat -c '%s %Y %n' {} + 2>/dev/null
  else
    find "$1" -type f -name '*.json' -mtime "-$SESSIONS_DAYS" -exec stat -f '%z %m %N' {} + 2>/dev/null
  fi
}

# Reads Antigravity's conversations again when one of them changed, or changed lately. All of
# them at once, since one response can be in two. Needs python3.
sess_antigravity() {
  local dat="$SDIR/f/antigravity.dat" sig osig newest now out d st
  [ $# -gt 0 ] || return 0
  sig=$(for d in "$@"; do sess_list_db "$d"; done | LC_ALL=C sort | cksum | tr ' ' -)
  now=$(date +%s)
  newest=$(for d in "$@"; do sess_list_db "$d"; done | awk '$2 > m { m = $2 } END { print m + 0 }')
  if [ -f "$dat" ]; then
    IFS=$'\t' read -r _ _ osig st < "$dat"
    if [ "$osig" = "$sig" ] && [ $((now - newest)) -gt 120 ]; then
      printf 'antigravity\t%s\n' "${st:-ok}" >> "$SDIR/status.new"
      return 0
    fi
  fi
  if ! command -v python3 >/dev/null 2>&1; then
    printf 'antigravity\tneeds-python\n' >> "$SDIR/status.new"
    return 0
  fi
  if ! out=$(python3 -I -c "$AG_PY" "$SESS_CUTOFF_MS" "$@" 2>/dev/null); then
    printf 'antigravity\tunreadable\n' >> "$SDIR/status.new"
    return 0
  fi
  # A conversation that could not be read leaves the rest counted, and says so.
  st=ok
  printf '%s\n' "$out" | grep -q '^B' && st=unreadable
  printf 'antigravity\t%s\n' "$st" >> "$SDIR/status.new"
  { printf 'O\tantigravity\t%s\t%s\n' "$sig" "$st"; printf '%s\n' "$out" | grep -v '^B'; } > "$dat.tmp" && mv -f "$dat.tmp" "$dat"
}

# "size mtime path" of the SQLite files under a directory, with their write-ahead logs.
sess_list_db() {
  if [ "$STAT_GNU" = 1 ]; then
    find "$1" -type f \( -name '*.db' -o -name '*.db-wal' \) -exec stat -c '%s %Y %n' {} + 2>/dev/null
  else
    find "$1" -type f \( -name '*.db' -o -name '*.db-wal' \) -exec stat -f '%z %m %N' {} + 2>/dev/null
  fi
}

# Reads whatever changed since the last run, in every place there are sessions.
sess_collect() {
  local tool dir size path
  set --
  sessions_init || return 1
  : > "$SDIR/status.new"
  : > "$SDIR/cand.tsv"
  while IFS=$'\t' read -r tool dir; do
    [ -n "$tool" ] || continue
    if [ "$tool" = opencode ]; then
      sess_opencode "$dir"
      continue
    fi
    if [ "$tool" = antigravity ]; then
      set -- "$@" "$dir"
      continue
    fi
    printf '%s\tok\n' "$tool" >> "$SDIR/status.new"
    sess_list "$tool" "$dir" | while read -r size mtime path; do
      printf '%s\t%s\t%s\t%s\n' "$tool" "$size" "$path" "$mtime"
    done >> "$SDIR/cand.tsv"
  done <<EOF
$(sess_dirs)
EOF
  sess_antigravity "$@"
  # Each response Claude Code counted, and which file counted it, as the files read before said.
  awk -F '\t' '$1 == "K" { f = FILENAME; sub(/.*\//, "", f); print f "\t" $2 }' "$SDIR"/f/*.dat > "$SDIR/keys.tsv" 2>/dev/null
  # The files whose size is not what it was when they were last read. Sub-agents last, and the
  # oldest first, so a reply that a session copied from another is the first file's.
  { grep -h '^O' "$SDIR"/f/*.dat 2>/dev/null; printf '@@\n'; cat "$SDIR/cand.tsv"; } |
    awk -F '\t' '$0 == "@@" { c = 1; next } !c { SZ[$2] = $4; next }
      !($3 in SZ) || SZ[$3] != $2 { print (index($3, "/subagents/") ? 1 : 0) "\t" $4 "\t" $1 "\t" $2 "\t" $3 }' |
    LC_ALL=C sort -t "$TAB" -k1,1n -k2,2n | cut -f 3- > "$SDIR/todo.tsv"
  while IFS=$'\t' read -r tool size path; do
    sess_scan_file "$tool" "$size" "$path"
  done < "$SDIR/todo.tsv"
  mv -f "$SDIR/status.new" "$SDIR/status.tsv"
  # What a file said stays until it is older than the history that is kept.
  find "$SDIR/f" -name '*.dat' -mtime "+$SESSIONS_DAYS" -exec rm -f {} + 2>/dev/null
  return 0
}

# Makes the report from what is known: "print" shows all of it as one JSON document; "post" writes
# what the hub lacks as request bodies, $SDIR/chunk.N.json, and leaves the new totals in agg.new.
sess_report() {
  local mode="$1" all=0
  [ "$mode" = print ] && all=1
  rm -f "$SDIR"/chunk.*.json
  : > "$SDIR/agg.new"
  { awk '{ print "T\t" $0 }' "$SDIR/status.tsv" 2>/dev/null; cat "$SDIR"/f/*.dat 2>/dev/null; } |
    LC_ALL=C awk -F '\t' -v sent="$SDIR/sent.tsv" -v agg="$SDIR/agg.new" -v all="$all" "$REPORT1_AWK" |
    LC_ALL=C sort |
    LC_ALL=C awk -F '\t' -v mode="$mode" -v outdir="$SDIR" -v maxrows=400 "$REPORT2_AWK"
}

# Sends the chunks. The hub has the totals only once every chunk went through, so only then
# do they become what is known to be sent.
sess_post() {
  local c out status body
  for c in "$SDIR"/chunk.*.json; do
    [ -f "$c" ] || continue
    out=$(printf 'header = "Authorization: Bearer %s"\n' "$SECRET" |
      curl -sS -m 30 -K - -w '\n%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-Bield: agent' \
        --data-binary "@$c" "$SERVER_URL/api/agent/sessions") || {
      echo "$(date '+%Y-%m-%d %H:%M:%S') coding sessions: couldn't reach $SERVER_URL" >&2
      return 1
    }
    status=${out##*$'\n'}
    body=${out%$'\n'*}
    case "$status" in
      2??) ;;
      404)
        # An older hub. It won't learn the new route in a minute.
        echo $(($(date +%s) + 600)) > "$SDIR/backoff"
        echo "$(date '+%Y-%m-%d %H:%M:%S') coding sessions: this hub doesn't take them, so the agent asks again in 10 minutes" >&2
        return 1
        ;;
      *)
        echo "$(date '+%Y-%m-%d %H:%M:%S') coding sessions: HTTP $status: $(printf '%s' "$body" | cut -c 1-200)" >&2
        return 1
        ;;
    esac
  done
  mv -f "$SDIR/agg.new" "$SDIR/sent.tsv"
}

# Takes the lock in a state directory, $SDIR unless another is given.
sess_lock() {
  local pid l="${1:-$SDIR}/lock"
  if ! mkdir "$l" 2>/dev/null; then
    pid=$(cat "$l/pid" 2>/dev/null)
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then return 1; fi
    rm -rf "$l"
    mkdir "$l" 2>/dev/null || return 1
  fi
  printf '%s' "$$" > "$l/pid"
}

# One round: read what is new, and send what the hub does not have.
sessions_once() {
  local b
  sessions_init || return 1
  b=$(cat "$SDIR/backoff" 2>/dev/null)
  [ -n "$b" ] && [ "$b" -gt "$(date +%s)" ] 2>/dev/null && return 0
  sess_lock || return 0
  # shellcheck disable=SC2064
  trap "rm -rf '$SDIR/lock'" EXIT
  sess_collect || return 1
  sess_report post
  if ls "$SDIR"/chunk.*.json >/dev/null 2>&1; then sess_post; else mv -f "$SDIR/agg.new" "$SDIR/sent.tsv"; fi
}

# Threads: the sessions of Claude Code, Codex, OpenCode and Pi whose process is alive, and what each
# is doing, by the rules in agent/testdata/threads/README.md. A session is listed only when those
# rules tie a running process to it, so one they can't tie is left out. Only states, IDs, titles,
# folder names and times are taken from the files, never what a person typed or a model answered,
# and Claude Code's last-prompt lines, OpenCode's service.json and Codex's SQLite are not read.
# The report is the body of POST /api/agent/threads:
#   {"v":1,"threads":[{"id","tool","state","title","project","startedAt","lastActivityAt","pid",
#     "pidStart","tmux"}],"leftOut":N}
# with at most THREADS_MAX threads, the most recently active first. Times are Unix seconds, and
# pidStart is the process's start in clock ticks from /proc, or else as ps shows it. THREADS_PROC
# is where /proc is, and THREADS_NOW the time it is, for the tests.
THREADS_MAX=100
THREADS_PROC="${THREADS_PROC:-/proc}"
# Separates the fields of the files the threads reader keeps while it runs.
US=$'\037'

# Shared by the threads programs, in the style of SESS_AWK. Strings stay as JSON has them, escapes
# and all; esc() makes one from a raw string.
# shellcheck disable=SC2016
THR_AWK='
# The string after the first "k":" in s, up to its closing quote, or "".
function jget(s, k,    i, r) {
  i = index(s, "\"" k "\":\"")
  if (!i) return ""
  r = substr(s, i + length(k) + 4, 2000)
  if (!match(r, /^([^"\\]|\\.)*"/)) return ""
  return jfix(substr(r, 1, RLENGTH - 1))
}
# s with the escapes JSON has kept, any other backslash escaped and control characters as spaces.
function jfix(s,    o, i, c) {
  gsub(/[\001-\037\177]/, " ", s)
  o = ""
  while ((i = index(s, "\\"))) {
    o = o substr(s, 1, i - 1); c = substr(s, i + 1, 1)
    if (c != "" && index("\"\\/bfnrt", c)) { o = o "\\" c; s = substr(s, i + 2) }
    else if (c == "u" && substr(s, i + 2, 4) ~ /^[0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f]$/) { o = o substr(s, i, 6); s = substr(s, i + 6) }
    else { o = o "\\\\"; s = substr(s, i + 1) }
  }
  return o s
}
# The digits after the first "k": in s, or "".
function jnum(s, k,    i, r) {
  i = index(s, "\"" k "\":")
  if (!i) return ""
  r = substr(s, i + length(k) + 3, 24)
  return match(r, /^[0-9]+/) ? substr(r, 1, RLENGTH) : ""
}
# A raw string as the inside of a JSON string. 600 bytes are more than 120 characters.
function esc(s,    o, i, c) {
  s = substr(s, 1, 600); o = ""
  for (i = 1; i <= length(s); i++) {
    c = substr(s, i, 1)
    if (c == "\\" || c == "\"") o = o "\\" c
    else if (c < " " || c == "\177") o = o " "
    else o = o c
  }
  return o
}
# The first n characters of s, the inside of a JSON string: an escape, or the bytes of one UTF-8
# character, counts as one.
function cut(s, n,    o, i, l, k, d) {
  l = length(s); i = 1; o = ""
  while (i <= l && n-- > 0) {
    k = 1; d = substr(s, i, 1)
    if (d == "\\") k = (substr(s, i + 1, 1) == "u") ? 6 : 2
    else if (d >= "\300") while (i + k <= l && (d = substr(s, i + k, 1)) >= "\200" && d < "\300") k++
    o = o substr(s, i, k); i += k
  }
  return o
}
function base(p) { sub(/\/+$/, "", p); sub(/.*\//, "", p); return p }
# Seconds since the epoch of a time such as 2026-11-01T07:59:33.587Z, or 0.
function epoch(t,    y, m, d, era, yoe, doy, days) {
  if (t !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]/) return 0
  y = substr(t, 1, 4) + 0; m = substr(t, 6, 2) + 0; d = substr(t, 9, 2) + 0
  if (m <= 2) y--
  era = int(y / 400); yoe = y - era * 400
  doy = int((153 * (m + (m > 2 ? -3 : 9)) + 2) / 5) + d - 1
  days = era * 146097 + yoe * 365 + int(yoe / 4) - int(yoe / 100) + doy - 719468
  return ((days * 24 + substr(t, 12, 2)) * 60 + substr(t, 15, 2)) * 60 + substr(t, 18, 2)
}
'

# What the end of a Claude Code transcript says: waiting (the last tool use is an open question to
# the user), open (a tool runs), busy (the model has a prompt or a tool result to answer), end
# (the turn ended) or nothing. It reads message lines only, which start with parentUuid; other
# lines, of any type, are skipped.
# shellcheck disable=SC2016
THR_CLAUDE_AWK='
index($0, "{\"parentUuid\":") != 1 || index($0, "\"isSidechain\":true") || index($0, "\"isMeta\":true") { next }
index($0, "\"role\":\"assistant\"") {
  r = jget($0, "stop_reason"); last = "assistant"; stop = (r != "" && r != "tool_use")
  s = $0; k = "\"type\":\"tool_use\",\"id\":\""
  while ((i = index(s, k))) {
    s = substr(s, i + length(k)); id = substr(s, 1, index(s, "\"") - 1); s = substr(s, length(id) + 2)
    n = (index(s, ",\"name\":\"") == 1) ? substr(s, 10) : ""
    open[id] = substr(n, 1, index(n, "\"") - 1); lt = id
  }
  next
}
index($0, "\"role\":\"user\"") {
  s = $0; k = "\"tool_use_id\":\""; last = "prompt"
  while ((i = index(s, k))) { s = substr(s, i + length(k)); delete open[substr(s, 1, index(s, "\"") - 1)]; last = "result" }
}
END {
  for (id in open) o = 1
  if ((lt in open) && (open[lt] == "AskUserQuestion" || open[lt] == "ExitPlanMode")) w = 1
  if (w) print "waiting"; else if (o) print "open"; else if (last == "prompt" || last == "result") print "busy"; else if (last == "assistant" && stop) print "end"
}'

# What a Codex rollout says: 1 for a sub-agent (else 0), the folder, the start, and working,
# waiting, idle or nothing.
# shellcheck disable=SC2016
THR_CODEX_AWK='
index($0, "\"type\":\"session_meta\",\"payload\":{") {
  if (!meta) {
    meta = 1; p = substr($0, index($0, "\"payload\":{"))
    isub = index(p, "\"source\":{\"subagent\"") || index(p, "\"parent_thread_id\":\"")
    cwd = jget(p, "cwd"); ts = epoch(jget($0, "timestamp"))
  }
  next
}
{
  k = "\"payload\":{\"type\":\""; i = index($0, k)
  if (!i) next
  p = substr($0, i + length(k)); t = substr(p, 1, index(p, "\"") - 1)
  if (t == "task_started") { turn = 1; done = 0 }
  else if (t == "task_complete" || t == "turn_aborted") { turn = 0; done = 1; split("", open) }
  else if (t == "function_call" || t == "custom_tool_call") open[jget(p, "call_id")] = jget(p, "name")
  else if (t == "function_call_output" || t == "custom_tool_call_output") delete open[jget(p, "call_id")]
}
END {
  for (c in open) { o = 1; if (open[c] == "request_user_input") w = 1 }
  s = w ? "waiting" : (turn || o) ? "working" : done ? "idle" : ""
  printf "%d%s%s%s%.0f%s%s\n", isub ? 1 : 0, us, cwd, us, ts, us, s
}'

# What a Pi session file says: its ID, working, idle or nothing (Pi never waits), its name, the
# folder and the start. An empty name clears the one before.
# shellcheck disable=SC2016
THR_PI_AWK='
index($0, "{\"type\":\"session\",") == 1 { if (id == "") { id = jget($0, "id"); ts = epoch(jget($0, "timestamp")); cwd = jget($0, "cwd") }; next }
index($0, "{\"type\":\"session_info\",") == 1 { if (index($0, "\"name\":\"")) name = jget($0, "name"); next }
index($0, "{\"type\":\"message\",") == 1 {
  k = "\"message\":{\"role\":\""; i = index($0, k)
  if (i) { r = substr($0, i + length(k)); role = substr(r, 1, index(r, "\"") - 1); stop = jget($0, "stopReason") }
}
END {
  s = ""
  if (role == "user" || role == "toolResult" || (role == "assistant" && stop == "toolUse")) s = "working"
  else if (role == "assistant" && (stop == "stop" || stop == "error" || stop == "aborted" || stop == "length")) s = "idle"
  printf "%s%s%s%s%s%s%s%s%.0f\n", id, us, s, us, name, us, base(cwd), us, ts
}'

# Each OpenCode session that is not a sub-agent or archived: ID, state, title, folder, created and
# updated. Waiting is a running question tool; a permission prompt looks the same as working.
# thr_opencode keeps those that are busy or were updated since the server started.
THR_OC_SQL="SELECT s.id, CASE WHEN s.time_busy > coalesce(s.time_idle, -1) THEN CASE WHEN EXISTS (SELECT 1 FROM session_part p WHERE p.session_id = s.id AND p.type = 'tool' AND json_extract(p.data, '\$.state.status') = 'running' AND json_extract(p.data, '\$.name') = 'question') THEN 'waiting' ELSE 'working' END ELSE 'idle' END, replace(replace(replace(coalesce(s.title, ''), char(9), ' '), char(10), ' '), char(13), ' '), replace(replace(replace(s.directory, char(9), ' '), char(10), ' '), char(13), ' '), CAST(s.time_created / 1000 AS INTEGER), CAST(s.time_updated / 1000 AS INTEGER) FROM session_v2 s WHERE s.parent_id IS NULL AND s.time_archived IS NULL"

# The report from the candidate threads on stdin, the most recently active first. A candidate
# whose process is not running, is not the tool's, or started at another time than the session
# says, is left out. A process that names the session after one of the candidate's flags
# (resume, -s ...) wins over the process the candidate has.
# shellcheck disable=SC2016
THR_REPORT_AWK='
FILENAME == psf {
  tool[$1] = $3; up[$1] = $2; ticks[$1] = $4; lstart[$1] = $5
  if ($3 != "") {
    n = split($6, a, " ")
    for (i = 2; i <= n; i++) {
      if (i < n && !(($3, a[i], a[i + 1]) in by)) by[$3, a[i], a[i + 1]] = $1
      j = index(a[i], "=")
      if (j > 1 && !(($3, substr(a[i], 1, j - 1), substr(a[i], j + 1)) in by)) by[$3, substr(a[i], 1, j - 1), substr(a[i], j + 1)] = $1
    }
  }
  next
}
FILENAME == panef { pane[$1] = $2; next }
{
  t = $1; id = $2; p = $3
  if (id !~ /^[!-~]+$/ || length(id) > 128 || index(id, "\"") || index(id, "\\") || ((t, id) in seen)) next
  n = split($10, f, ",")
  for (i = 1; i <= n; i++) if ((t, f[i], id) in by) { p = by[t, f[i], id]; break }
  if (p !~ /^[1-9][0-9]*$/ || p + 0 > 2147483647 || !(p in tool) || tool[p] != t) next
  if ($4 != "" && ticks[p] != "" && $4 != ticks[p]) next
  if ($5 != "working" && $5 != "waiting" && $5 != "idle") next
  seen[t, id] = 1
  if (++count > max) { left++; next }
  tm = ""; q = p
  for (k = 0; k < 100 && q != ""; k++) { if (q in pane) { tm = pane[q]; break }; q = (q in up) ? up[q] : "" }
  pr = cut(jfix($7), 120); ti = cut(jfix($6), 120)
  if (ti == "") ti = cut((pr != "" ? pr " \302\267 " : "") substr(id, 1, 8), 120)
  st = ($8 ~ /^(0|[1-9][0-9]*)$/) ? $8 : 0; la = ($9 ~ /^(0|[1-9][0-9]*)$/) ? $9 : 0
  ps = ticks[p] != "" ? ticks[p] : "\"" cut(esc(lstart[p]), 32) "\""
  out = out (count > 1 ? "," : "") "{\"id\":\"" id "\",\"tool\":\"" t "\",\"state\":\"" $5 "\",\"title\":\"" ti "\",\"project\":\"" pr "\",\"startedAt\":" st ",\"lastActivityAt\":" la ",\"pid\":" p ",\"pidStart\":" ps ",\"tmux\":\"" cut(tm, 120) "\"}"
  list = list (count > 1 ? "," : "") "{\"id\":\"" id "\",\"tool\":\"" t "\",\"s\":\"" $5 "\",\"at\":" la "}"
  key = key t us id us ti us pr us st us p us ps us cut(tm, 120) "\n"
}
END {
  printf "{\"v\":1,\"threads\":[%s],\"leftOut\":%d}\n", out, left + 0
  if (listf != "") { printf "[%s]\n", list > listf; printf "%s%d\n", key, left + 0 > keyf }
}'

# The processes: pid, parent, tool (claude, codex, opencode, pi or empty), start in clock ticks
# from /proc (empty if it can't be read), start as ps shows it, and the command line.
thr_ps() {
  LC_ALL=C ps -Aww -o pid=,ppid=,lstart=,args= 2>/dev/null | LC_ALL=C awk -v proc="$THREADS_PROC" -v us="$US" '
    $1 ~ /^[0-9]+$/ && $2 ~ /^[0-9]+$/ && NF >= 8 {
      a = $0
      for (i = 1; i <= 7; i++) sub(/^ *[^ ]+ +/, "", a)
      t = $8; sub(/.*\//, "", t)
      if (t != "claude" && t != "codex" && t != "opencode" && t != "pi") t = ""
      ticks = ""
      if (t != "") {
        f = proc "/" $1 "/stat"
        if ((getline l < f) > 0) { sub(/.*\) /, "", l); split(l, s, " "); if (s[20] ~ /^[0-9]+$/) ticks = s[20] }
        close(f)
      }
      print $1 us $2 us t us ticks us $3 " " $4 " " $5 " " $6 " " $7 us a
    }'
}

# The tmux panes of this user: the pid of the pane's process and its target.
thr_panes() {
  command -v tmux >/dev/null 2>&1 || return 0
  tmux list-panes -a -F '#{pane_pid} #{session_name}:#{window_index}.#{pane_index}' 2>/dev/null |
    LC_ALL=C awk -v us="$US" "$THR_AWK"'$1 ~ /^[0-9]+$/ { p = $1; sub(/^[0-9]+ /, ""); print p us esc($0) }'
}

# The folder a process runs in.
thr_cwd() {
  if [ -d "$THREADS_PROC/$1" ]; then
    readlink "$THREADS_PROC/$1/cwd" 2>/dev/null
  elif command -v lsof >/dev/null 2>&1; then
    lsof -n -P -w -a -p "$1" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p' | head -n 1
  fi
}

# Whether a process of a tool runs.
thr_running() { awk -F "$US" -v t="$1" '$3 == t { f = 1; exit } END { exit !f }' "$THR/ps.tsv"; }

# working if a file changed in the last 30 seconds, else idle: for a session whose files don't say.
thr_recent() { if [ $((THR_NOW - ${1:-0})) -lt 30 ]; then echo working; else echo idle; fi; }

# The candidate threads print one per line: tool, ID, pid, the start in clock ticks the session
# says its process has (or empty), state, title, project folder, started, last activity, and the
# flags a command line names the session after.

# Claude Code writes sessions/<pid>.json for each running session; the .key file next to it is
# never read. The transcript says what the turn is doing, and holds a title set with /rename.
thr_claude() {
  local c="$1" pid id cwd started want name status updated t m title tstate state mt last
  ls "$c"/sessions/*.json >/dev/null 2>&1 || return 0
  LC_ALL=C awk -v us="$US" "$THR_AWK"'
    function row() { print jnum(s, "pid") us jget(s, "sessionId") us jget(s, "cwd") us jnum(s, "startedAt") us jget(s, "procStart") us jget(s, "name") us jget(s, "status") us jnum(s, "updatedAt"); s = "" }
    FNR == 1 && NR > 1 { row() }
    { s = s $0 }
    END { if (NR) row() }' "$c"/sessions/*.json > "$THR/claude"
  while IFS="$US" read -r pid id cwd started want name status updated; do
    case "$id" in "" | *[!A-Za-z0-9._-]*) continue ;; esac
    m=$(printf '%s' "$cwd" | LC_ALL=C sed 's/[^A-Za-z0-9]/-/g')
    t="$c/projects/$m/$id.jsonl"
    [ -f "$t" ] || t=$(find "$c/projects" -mindepth 2 -maxdepth 2 -name "$id.jsonl" 2>/dev/null | head -n 1)
    tstate="" title="" mt=0
    if [ -n "$t" ] && [ -f "$t" ]; then
      tstate=$(tail -n 1000 "$t" | grep '^{"parentUuid":' | LC_ALL=C awk "$THR_AWK$THR_CLAUDE_AWK")
      title=$(grep '^{"type":"custom-title"' "$t" | tail -n 1 | LC_ALL=C awk "$THR_AWK"'{ print jget($0, "customTitle") }')
      mt=$(sess_mtime "$t")
    fi
    case "$tstate" in
      waiting) state=waiting ;;
      *)
        case "$status" in
          busy) state=working ;;
          idle) state=idle ;;
          *) case "$tstate" in open | busy) state=working ;; end) state=idle ;; *) state=$(thr_recent "$mt") ;; esac ;;
        esac
        ;;
    esac
    last=${mt:-0}
    [ -n "$updated" ] && [ $((updated / 1000)) -gt "$last" ] && last=$((updated / 1000))
    [ -n "$title" ] || title=$name
    cwd=${cwd%/}
    printf '%s\n' "claude$US$id$US$pid$US$want$US$state$US$title$US${cwd##*/}$US$((${started:-0} / 1000))$US$last$US"
  done < "$THR/claude"
}

# "id<US>pid" of each Codex session whose lock a process holds: from /proc/locks by inode, or from
# lsof where there is no /proc.
thr_codex_holders() {
  local d="$1/thread-writer-locks"
  if [ -r "$THREADS_PROC/locks" ]; then
    # ls -i is the one portable way to get the inodes; the names are checked below.
    # shellcheck disable=SC2012
    ls -1i "$d" 2>/dev/null | LC_ALL=C awk -v us="$US" -v locks="$THREADS_PROC/locks" '
      $2 ~ /\.lock$/ { sub(/\.lock$/, "", $2); id[$1] = $2 }
      END {
        while ((getline l < locks) > 0) {
          n = split(l, f, " ")
          if (n < 6 || f[2] == "->") continue
          m = split(f[6], a, ":")
          if ((a[m] in id) && !(a[m] in done)) { done[a[m]] = 1; print id[a[m]] us f[5] }
        }
      }'
  elif command -v lsof >/dev/null 2>&1; then
    lsof -n -P -w -Fpn +d "$d" 2>/dev/null | LC_ALL=C awk -v us="$US" '
      /^p/ { p = substr($0, 2) }
      /^n/ && /\.lock$/ { n = $0; sub(/.*\//, "", n); sub(/\.lock$/, "", n); if (!(n in done)) { done[n] = 1; print n us p } }'
  fi
}

# Codex holds a lock on thread-writer-locks/<id>.lock while a process writes the session: a TUI,
# or the app-server for all of them. Only "codex resume <id>" on a command line says which TUI.
# Titles come from session_index.jsonl, where the newest line wins.
thr_codex() {
  local x="$1" id pid r row isub cwd ts tstate state title mt
  [ -d "$x/thread-writer-locks" ] || return 0
  thr_codex_holders "$x" > "$THR/holders"
  [ -s "$THR/holders" ] || return 0
  find "$x/sessions" -type f -name 'rollout-*.jsonl' > "$THR/rollouts" 2>/dev/null
  while IFS="$US" read -r id pid; do
    case "$id" in "" | *[!A-Za-z0-9._-]*) continue ;; esac
    r=$(grep -F -- "-$id.jsonl" "$THR/rollouts" | tail -n 1)
    [ -n "$r" ] || continue
    row=$(grep -E '"type":"session_meta"|"payload":\{"type":"(task_started|task_complete|turn_aborted|function_call|function_call_output|custom_tool_call|custom_tool_call_output)"' "$r" |
      LC_ALL=C awk -v us="$US" "$THR_AWK$THR_CODEX_AWK")
    IFS="$US" read -r isub cwd ts tstate <<EOF
$row
EOF
    [ "$isub" = 1 ] && continue
    mt=$(sess_mtime "$r")
    case "$tstate" in working | waiting | idle) state=$tstate ;; *) state=$(thr_recent "$mt") ;; esac
    title=""
    [ -f "$x/session_index.jsonl" ] && title=$(grep -F "\"id\":\"$id\"" "$x/session_index.jsonl" | tail -n 1 | LC_ALL=C awk "$THR_AWK"'{ print jget($0, "thread_name") }')
    cwd=${cwd%/}
    printf '%s\n' "codex$US$id$US$pid$US$US$state$US$title$US${cwd##*/}$US$ts$US$mt${US}resume"
  done < "$THR/holders"
}

# Whether a process has a file open, by the file's real path. One ls shows where all of its open
# files point. The names in fd/ are numbers.
thr_holds() {
  if [ -d "$THREADS_PROC/$1" ]; then
    # shellcheck disable=SC2012
    LC_ALL=C ls -l "$THREADS_PROC/$1/fd" 2>/dev/null | T=" -> $2" LC_ALL=C awk '
      { t = ENVIRON["T"]; if (length($0) > length(t) && substr($0, length($0) - length(t) + 1) == t) { f = 1; exit } }
      END { exit !f }'
    return
  fi
  command -v lsof >/dev/null 2>&1 && lsof -n -P -w -a -p "$1" -Fn 2>/dev/null | grep -Fqx "n$2"
}

# When a process started, in seconds since the epoch, from the start ps shows (BSD or GNU date).
thr_started() {
  local l
  l=$(awk -F "$US" -v p="$1" '$1 == p { print $5; exit }' "$THR/ps.tsv")
  [ -n "$l" ] || return 0
  LC_ALL=C date -j -f '%a %b %d %T %Y' "$l" +%s 2>/dev/null || LC_ALL=C date -d "$l" +%s 2>/dev/null
}

# An OpenCode server (opencode serve, as a service or one --standalone TUI's) runs the sessions of
# the database it has open, and a TUI started with -s or --session runs that one. A database that
# no server or several have open has only the sessions a TUI names. A session is left out unless
# it's busy, a TUI names it, or it was updated after the later of the server's start and 24 hours
# ago. A title OpenCode made up from the time is no title.
thr_opencode() {
  local d="$1" db real srvs p srv n since start
  srvs=$(awk -F "$US" '$3 == "opencode" { split($6, a, " "); if (a[2] == "serve") print $1 }' "$THR/ps.tsv")
  for db in "$d"/opencode.db "$d"/opencode-*.db; do
    [ -f "$db" ] || continue
    real="$(cd "$d" && pwd -P)/${db##*/}"
    srv=0 n=0
    for p in $srvs; do
      if thr_holds "$p" "$real"; then srv=$p n=$((n + 1)); fi
    done
    [ "$n" = 1 ] || srv=0
    since=$((THR_NOW - 86400))
    if [ "$srv" != 0 ]; then
      start=$(thr_started "$srv")
      case "$start" in "" | *[!0-9]*) ;; *) [ "$start" -gt "$since" ] && since=$start ;; esac
    fi
    sess_sql "$db" "$THR_OC_SQL" | LC_ALL=C awk -F "$TAB" -v us="$US" -v pid="$srv" -v since="$since" -v psf="$THR/ps.tsv" "$THR_AWK"'
      FILENAME == psf {
        if (split($0, f, us) >= 6 && f[3] == "opencode") {
          m = split(f[6], a, " ")
          for (i = 2; i <= m; i++) {
            if ((a[i] == "-s" || a[i] == "--session") && i < m) named[a[i + 1]] = 1
            else if (index(a[i], "--session=") == 1) named[substr(a[i], 11)] = 1
          }
        }
        next
      }
      NF >= 6 && ($2 != "idle" || $6 + 0 > since + 0 || ($1 in named)) {
        t = $3
        if (t ~ /^(New|Child) session - [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T/) t = ""
        print "opencode" us $1 us pid us "" us $2 us esc(t) us esc(base($4)) us $5 us $6 us "-s,--session"
      }' "$THR/ps.tsv" -
  done
}

# Pi names the session on its command line with --session, or else starts or continues the newest
# one in the folder it runs in, which says which only when one such pi runs there.
thr_pi() {
  local d="$1" pid mode v cwd n f row id state title proj started mt
  awk -F "$US" -v us="$US" '$3 == "pi" {
      n = split($6, a, " "); m = "cwd"; v = ""; skip = 0; pick = 0
      for (i = 2; i <= n; i++) {
        if (a[i] == "--session" && i < n) { m = "id"; v = a[i + 1] }
        else if (index(a[i], "--session=") == 1) { m = "id"; v = substr(a[i], 11) }
        else if (a[i] == "--no-session") skip = 1
        else if (a[i] == "-r" || a[i] == "--resume" || a[i] == "--session-dir" || index(a[i], "--session-dir=") == 1) pick = 1
      }
      if (pick) { m = "other"; v = "" }
      if (!skip) print $1 us m us v
    }' "$THR/ps.tsv" > "$THR/pi"
  [ -s "$THR/pi" ] || return 0
  while IFS="$US" read -r pid mode v; do
    printf '%s\n' "$pid$US$mode$US$v$US$(thr_cwd "$pid")"
  done < "$THR/pi" > "$THR/picwd"
  # Adds how many pi in the same folder may be on its newest session. A pi that picks its session
  # in a menu, or keeps its sessions elsewhere (other), may be, so it counts but isn't listed.
  awk -F "$US" -v us="$US" 'NR == FNR { if ($2 != "id") n[$4]++; next } { print $0 us n[$4] + 0 }' "$THR/picwd" "$THR/picwd" > "$THR/pirows"
  while IFS="$US" read -r pid mode v cwd n; do
    f=""
    if [ "$mode" = id ]; then
      case "$v" in
        /*) f=$v ;;
        */*) f="$cwd/$v" ;;
        "" | *[!A-Za-z0-9._-]*) ;;
        *) f=$(find "$d" -mindepth 2 -maxdepth 2 -name "*_$v.jsonl" 2>/dev/null | head -n 1) ;;
      esac
    elif [ "$mode" = cwd ] && [ -n "$cwd" ]; then
      [ "$n" = 1 ] || continue
      v=$(printf '%s' "${cwd#/}" | tr '/\\:' '---')
      # shellcheck disable=SC2012
      f=$(ls -t "$d/--$v--"/*.jsonl 2>/dev/null | head -n 1)
    fi
    [ -n "$f" ] && [ -f "$f" ] || continue
    row=$(LC_ALL=C awk -v us="$US" "$THR_AWK$THR_PI_AWK" "$f")
    IFS="$US" read -r id state title proj started <<EOF
$row
EOF
    mt=$(sess_mtime "$f")
    [ -n "$state" ] || state=$(thr_recent "$mt")
    printf '%s\n' "pi$US$id$US$pid$US$US$state$US$title$US$proj$US$started$US$mt$US"
  done < "$THR/pirows"
}

# Prints the threads report.
threads_print() {
  local THR tool dir rc
  THR=$(mktemp -d "${TMPDIR:-/tmp}/bield-threads.XXXXXX") || return 1
  THR_NOW=${THREADS_NOW:-$(date +%s)}
  thr_ps > "$THR/ps.tsv"
  thr_panes > "$THR/panes"
  sess_dirs | while IFS="$TAB" read -r tool dir; do
    case "$tool" in
      claude) thr_running claude && thr_claude "${dir%/projects}" ;;
      codex) thr_running codex && thr_codex "${dir%/sessions}" ;;
      opencode) thr_running opencode && thr_opencode "$dir" ;;
      pi) thr_running pi && thr_pi "$dir" ;;
    esac
  done > "$THR/cand.tsv"
  LC_ALL=C sort -t "$US" -k9,9nr -k1,1 -k2,2 "$THR/cand.tsv" |
    LC_ALL=C awk -F "$US" -v us="$US" -v max="$THREADS_MAX" -v psf="$THR/ps.tsv" -v panef="$THR/panes" -v listf="${THR_LIST:-}" -v keyf="${THR_KEY:-}" "$THR_AWK$THR_REPORT_AWK" "$THR/ps.tsv" "$THR/panes" -
  rc=$?
  rm -rf "$THR"
  return $rc
}

# Sending threads. While coding is watched, a job in the background, like the sessions one, reads
# the threads at most every THREADS_INTERVAL seconds and leaves the heartbeat's threads field in
# $TDIR/beat:
#   {"v":1,"hash":"<SHA-256 of the last report the hub took>","list":[{"id","tool","s","at"}]}
# with each thread's state and last activity. It posts the full report when the hub asks for one
# (the heartbeat's answer leaves $TDIR/want) or when the threads changed in more than those two,
# which the heartbeat already carries. State, in $TDIR: beat, sent (the hash of the last report the
# hub took, then of its threads without states and times), want, refused and backoff (until when
# no report is posted, after a 400 and a 404), lock/.
THREADS_INTERVAL="${THREADS_INTERVAL:-15}"
TDIR="$STATE_DIR/threads"

# The SHA-256 of a file, in lowercase hex.
thr_sha() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1"
  else
    openssl dgst -sha256 -r "$1"
  fi 2>/dev/null | awk 'NR == 1 && $1 ~ /^[0-9a-f]+$/ && length($1) == 64 { print $1 }'
}

# Posts the report, and says on stderr what went wrong.
thr_post() {
  local out status body now
  out=$(printf 'header = "Authorization: Bearer %s"\n' "$SECRET" |
    curl -sS -m 30 -K - -w '\n%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-Bield: agent' \
      --data-binary "@$TDIR/report.json" "$SERVER_URL/api/agent/threads") || {
    echo "$(date '+%Y-%m-%d %H:%M:%S') threads: couldn't reach $SERVER_URL" >&2
    return 1
  }
  status=${out##*$'\n'}
  body=${out%$'\n'*}
  now=$(date +%s)
  case "$status" in
    2??)
      printf '%s %s\n' "$1" "$2" > "$TDIR/sent"
      rm -f "$TDIR/want"
      return 0
      ;;
    404)
      case "$body" in
        # Not the route but this machine, which the hub may see again by the next round.
        *"on the tailnet"*) echo "$(date '+%Y-%m-%d %H:%M:%S') threads: HTTP 404: $(printf '%s' "$body" | cut -c 1-200)" >&2 ;;
        *)
          # An older hub. It won't learn the new route in a minute.
          echo $((now + 600)) > "$TDIR/backoff"
          rm -f "$TDIR/beat" "$TDIR/want"
          echo "$(date '+%Y-%m-%d %H:%M:%S') threads: this hub doesn't take them, so the agent asks again in 10 minutes" >&2
          ;;
      esac
      ;;
    400)
      # The hub won't take this report, and asking for it again each heartbeat won't change that.
      echo $((now + 600)) > "$TDIR/refused"
      rm -f "$TDIR/want"
      echo "$(date '+%Y-%m-%d %H:%M:%S') threads: HTTP 400, so the agent sends them again in 10 minutes: $(printf '%s' "$body" | cut -c 1-200)" >&2
      ;;
    409) rm -f "$TDIR/want" ;; # no longer watched; the next heartbeat says so
    *) echo "$(date '+%Y-%m-%d %H:%M:%S') threads: HTTP $status: $(printf '%s' "$body" | cut -c 1-200)" >&2 ;;
  esac
  return 1
}

# Whether the time in a file is still to come.
thr_until() {
  local t
  t=$(cat "$1" 2>/dev/null)
  [ -n "$t" ] && [ "$t" -gt "$(date +%s)" ] 2>/dev/null
}

# One round: read the threads, post the report if the hub needs it, and leave the heartbeat's field.
threads_once() {
  local rh kh sent="" sk="" list
  mkdir -p "$TDIR" || return 1
  chmod 700 "$STATE_DIR" "$TDIR" 2>/dev/null
  thr_until "$TDIR/backoff" && return 0
  sess_lock "$TDIR" || return 0
  # shellcheck disable=SC2064
  trap "rm -rf '$TDIR/lock'" EXIT
  # Stopped when watch goes off: bash runs this once the command in flight ends, so whatever that
  # command wrote is forgotten too, and the lock goes with the exit.
  trap 'thr_forget; exit 143' TERM
  THR_LIST="$TDIR/list" THR_KEY="$TDIR/key" threads_print > "$TDIR/report.json" || return 1
  # The order follows the last activity, which the heartbeat carries too.
  LC_ALL=C sort -o "$TDIR/key" "$TDIR/key" || return 1
  rh=$(thr_sha "$TDIR/report.json")
  kh=$(thr_sha "$TDIR/key")
  # Without a way to hash the report, the hub could never tell it has the latest one.
  [ -n "$rh" ] && [ -n "$kh" ] || return 1
  [ -f "$TDIR/sent" ] && read -r sent sk < "$TDIR/sent"
  if { [ -f "$TDIR/want" ] || [ "$kh" != "$sk" ]; } && ! thr_until "$TDIR/refused"; then
    if thr_post "$rh" "$kh"; then
      sent=$rh
    elif thr_until "$TDIR/backoff"; then
      return 1
    fi
  fi
  IFS= read -r list < "$TDIR/list" || return 1
  printf '{"v":1,"hash":"%s","list":%s}\n' "$sent" "$list" > "$TDIR/beat.new" && mv -f "$TDIR/beat.new" "$TDIR/beat"
}

# Forgets what was read and sent, such as when the hub no longer watches this machine's coding tools.
thr_forget() {
  rm -f "$TDIR/beat" "$TDIR/beat.new" "$TDIR/sent" "$TDIR/want" "$TDIR/refused" "$TDIR/report.json" "$TDIR/list" "$TDIR/key" 2>/dev/null
}

# Finding the model runners on this machine, such as Ollama or vLLM. agent/testdata/inference/README.md
# says what each one answers, and the order the probe asks in. --inference-print lists the
# listening TCP ports, sends a few GETs to 127.0.0.1 (or ::1) on the likely ones, and prints
#   {"v":1,"runners":[{"port","bind","kind","version","status","pid","process","socket","unit",
#     "unitUser","container","models":[{"id","state","type","ctx","size","quant"}]}],"leftOut":0}
# It sends only GETs that change nothing and load no model, and never a key, so a runner that
# wants one is "needs-key". Process arguments are matched in memory, never kept or printed.
# INFERENCE_PORTS, the usual ports, and INFERENCE_PROC are for tests.
INFERENCE_PORTS="${INFERENCE_PORTS:-11434 1234 8000 30000 9931 8080 5000 3000 1337 5001 9997 2242 23333 12434 13305}"
INFERENCE_PROC="${INFERENCE_PROC:-/proc}"
# Processes that serve models, by their arguments, and those whose children on other ports are
# their own helpers, by their name.
INF_RUNNER='ollama|lm ?studio|llmster|vllm|sglang|llama-server|llamafile|llama-swap|local-?ai|text-generation-(router|launcher|webui)|jan-desktop|koboldcpp|xinference|mlx_lm|tabbyapi|aphrodite|sonar serve|lmdeploy|model-runner|mlc_llm|lemond|lemonade'
INF_OWNER='^(ollama|lemond|lemonade|llama-swap|llama-server|jan|model-runner)'

# JSON, one token a line, as "path<TAB>value" lines, such as .data[0].id<TAB>"llama3.2:3b". An
# empty object or array is a value, {} or [].
# shellcheck disable=SC2016
INF_FLAT='
function at() { return d ? pa[d] (ty[d] == "{" ? "." ky[d] : "[" n[d] "]") : "" }
$0 == "{" || $0 == "[" { p = at(); if (d) has[d] = 1; d++; ty[d] = $0; pa[d] = p; n[d] = 0; wk[d] = ($0 == "{"); has[d] = 0; next }
$0 == "}" || $0 == "]" { if (d && !has[d]) print pa[d] "\t" (ty[d] == "{" ? "{}" : "[]"); if (d) d--; next }
$0 == "," { if (ty[d] == "[") n[d]++; else wk[d] = 1; next }
$0 == ":" { next }
d && ty[d] == "{" && wk[d] { ky[d] = substr($0, 2, length($0) - 2); wk[d] = 0; next }
{ if (d) has[d] = 1; print at() "\t" $0 }'

# The models of a list (b is .data or .models) as the report has them, at most 200, and on a
# second line how many more there were. psf is
# Ollama'"'"'s /api/ps, the loaded ones. A model whose ID isn'"'"'t plain text is left out, and so are
# cloud models of Ollama and Jan. A path is cut to its file name: an ID that starts with /, ./,
# ../ or ~, or that has a / and ends in a model file'"'"'s extension, such as llama-server'"'"'s
# models/7B/llama.gguf. Other IDs with a /, such as Qwen/Qwen3-8B, are names.
# shellcheck disable=SC2016
INF_LIST='
function str(s, m) { return (s ~ /^"[ -~]*"$/ && s !~ /\\/ && length(s) <= m + 2) ? s : "" }
function num(s) { return s ~ /^[0-9]+$/ ? s : "" }
function one(a, b, c) { return a != "" ? a : b != "" ? b : c }
FILENAME == psf { if ($1 ~ /^\.models\[[0-9]+\]\.name$/) up[$2] = 1; next }
index($1, b "[") == 1 {
  k = substr($1, length(b) + 2); i = k; sub(/\].*/, "", i); sub(/^[0-9]+\]\.?/, "", k)
  if (!(i in v)) { v[i] = 1; o[++n] = i }
  if (k ~ /^capabilities\[/) k = "cap" $2
  v[i, k] = $2
}
END {
  printf "["
  for (j = 1; j <= n; j++) {
    i = o[j]; id = str(one(v[i, "id"], v[i, "name"]), 256)
    if (id == "" || v[i, "remote_model"] != "" || v[i, "owned_by"] == "\"remote\"") continue
    if (id ~ /^"(\/|\.\.?\/|~)/ || (id ~ /\// && tolower(id) ~ /\.(gguf|bin|safetensors|llamafile)"$/)) {
      if (id ~ /\//) { sub(/.*\//, "", id); id = "\"" id } else id = "\"\""
    }
    if (id == "\"\"" || (id in seen)) continue
    seen[id] = 1
    if (c >= 200) { left++; continue }
    s = one(v[i, "state"], v[i, "status.value"]); t = v[i, "type"]
    if (kind == "ollama") st = (v[i, "name"] in up) ? "loaded" : "available"
    else if (s != "") st = (s == "\"loaded\"") ? "loaded" : "available"
    else if (kind ~ /^(localai|jan|mlx-lm|docker-model-runner|lemonade|tabbyapi|llama-swap)$/) st = "available"
    else st = (kind == "openai") ? "" : "loaded"
    ty = (v[i, "cap\"embedding\""] != "" || t == "\"embeddings\"") ? "embedding" : (v[i, "cap\"vision\""] != "" || t == "\"vlm\"") ? "vision" : (v[i, "cap\"completion\""] != "" || t == "\"llm\"") ? "text" : ""
    printf "%s{\"id\":%s", (c++ ? "," : ""), id
    if (st != "") printf ",\"state\":\"%s\"", st
    if (ty != "") printf ",\"type\":\"%s\"", ty
    x = num(one(v[i, "details.context_length"], v[i, "max_model_len"], v[i, "max_context_length"])); if (x != "") printf ",\"ctx\":%s", x
    x = (kind == "ollama") ? num(v[i, "size"]) : ""; if (x != "") printf ",\"size\":%s", x
    x = str(one(v[i, "details.quantization_level"], v[i, "quantization"]), 120); if (x != "" && x != "\"\"") printf ",\"quant\":%s", x
    printf "}"
  }
  print "]"
  print left + 0
}'

# The listening TCP sockets: address, pid, process name, cgroup and inode. The pid and the name are
# empty for a process this user can't see, but Linux still says its cgroup and inode. On macOS, where the agent runs as the user, lsof leaves out the sockets
# of other users' processes, so a runner started as root or another user isn't found at all.
# lsof writes a space in a process name as \x20.
inf_listen() {
  if [ "$OS" = Darwin ]; then
    lsof +c 0 -nP -iTCP -sTCP:LISTEN 2>/dev/null | LC_ALL=C awk -v us="$US" 'NR > 1 && $NF == "(LISTEN)" {
      n = $1; for (i = 2; i <= NF - 9; i++) n = n " " $i
      gsub(/\\x20/, " ", n)
      print $(NF - 1) us $(NF - 8) us n us }'
  else
    ss -ltnpeH 2>/dev/null | LC_ALL=C awk -v us="$US" '{ p = ""; n = ""; c = ""; s = ""; u = $0
      if (sub(/.*users:\(\("/, "", u)) { n = u; sub(/".*/, "", n); p = u; sub(/^[^"]*",pid=/, "", p); sub(/[^0-9].*/, "", p) }
      if (match($0, / cgroup:\/[^ ]*/)) c = substr($0, RSTART + 8, RLENGTH - 8)
      if (match($0, / ino:[1-9][0-9]*/)) s = substr($0, RSTART + 5, RLENGTH - 5)
      print $4 us p us n us c us s }'
  fi
}

# The ports to probe, at most 30: those of a runner's process first, then the ones an admin added,
# then the usual ports, each with a 0, 1 or 2 for that, the port, the address to probe, the bind,
# the pid, the cgroup, the socket's inode and the process name.
# A port that only listens on another address, or that a runner's own helper holds, is left out.
# Two programs can have a port on different loopback addresses, so the pid, cgroup, inode and name are
# those of the socket that takes connections to the address to probe.
inf_candidates() {
  local extra=""
  [ -s "$IDIR/ports" ] && read -r extra < "$IDIR/ports"
  inf_listen > "$INF/listen"
  LC_ALL=C ps -Aww -o pid=,ppid=,args= 2>/dev/null | LC_ALL=C awk -v lf="$INF/listen" -v us="$US" \
    -v usual=" $INFERENCE_PORTS " -v extra=",$extra," -v re="$INF_RUNNER" -v owner="$INF_OWNER" '
    { a = tolower($0); sub(/^ *[0-9]+ +[0-9]+ */, "", a); par[$1] = $2
      if (a ~ re) run[$1] = 1
      sub(/ .*/, "", a); sub(/.*\//, "", a); if (a ~ owner) own[$1] = 1 }
    END {
      while ((getline l < lf) > 0) {
        split(l, f, us); port = f[1]; sub(/.*:/, "", port); host = f[1]; sub(/:[^:]*$/, "", host); sub(/%.*/, "", host)
        if (port !~ /^[0-9]+$/ || port + 0 < 1 || port + 0 > 65535) continue
        if (host ~ /^127\./ || host ~ /^\[::ffff:127\./) { b = "loopback"; v4 = 1 }
        else if (host == "[::1]") { b = "loopback"; v4 = 0 }
        else if (host == "0.0.0.0" || host == "*") { b = "all"; v4 = 1 }
        else if (host == "[::]") { b = "all"; v4 = 0 }
        else continue
        if (!(port in bind)) ports[++n] = port
        if (b == "all" || !(port in bind)) bind[port] = b
        if (v4) ip4[port] = 1
        if (f[2] !~ /^[1-9][0-9]*$/) f[2] = f[3] = ""
        else listens[f[2]] = 1
        k = v4 us port; near = (b == "all") ? 2 : (host ~ /127\.0\.0\.1\]?$/ || host == "[::1]") ? 3 : 1
        if (near > best[k] + 0 || (near == best[k] && pid[k] == "" && f[2] != "")) { best[k] = near; pid[k] = f[2]; name[k] = f[3]; cg[k] = f[4]; ino[k] = f[5] }
      }
      for (i = 1; i <= n; i++) {
        p = ports[i]; k = ((p in ip4) ? 1 : 0) us p; q = pid[k]
        if (q != "" && (par[q] in own) && (par[q] in listens)) continue
        r = (q != "" && (q in run))
        x = index(extra, "," p ",")
        if (!r && !x && !index(usual, " " p " ")) continue
        nm = name[k]; gsub(/[^ -~]/, "?", nm)
        print (r ? 0 : x ? 1 : 2) us p us ((p in ip4) ? "127.0.0.1" : "[::1]") us bind[p] us q us cg[k] us ino[k] us substr(nm, 1, 120)
      }
    }' | LC_ALL=C sort -t "$US" -k1,1n -k2,2n | head -n 30
}

# GETs a path of the port being probed, with no key and a 2 s limit: the headers in $INF/h, the
# body in $INF/b, and its JSON in $INF/f. ST is the status, 000 when nothing answered and hub
# for Bield's own hub.
inf_get() {
  rm -f "$INF/h" "$INF/b"
  ST=$(curl -q -s -g -m 2 --max-filesize 1048576 --noproxy '*' --proto =http -H 'Accept: application/json' \
    -D "$INF/h" -o "$INF/b" -w '%{http_code}' "http://$HOST:$PORT$1" 2>/dev/null) || ST=000
  touch "$INF/h" "$INF/b"
  if grep -qi '^x-bield:' "$INF/h"; then ST=hub; fi
  LC_ALL=C grep -oE '"([^"\\]|\\.)*"|[][{}:,]|[^][{}:,"[:space:]]+' "$INF/b" | LC_ALL=C awk "$INF_FLAT" > "$INF/f"
}

# A value of the last reply, such as .data[0].id, as JSON.
jv() { LC_ALL=C awk -F "$TAB" -v k="$1" '$1 == k { print $2; exit }' "$INF/f"; }

# Whether a GET answers 200 with JSON that has a value at a path.
inf_has() {
  inf_get "$1"
  [ "$ST" = 200 ] && grep -qi '^content-type: *application/json' "$INF/h" && [ -n "$(jv "$2")" ]
}

# Names a server that the model list didn't, with GETs that need no key, and fails for a proxy
# or chat app that can forward to paid cloud APIs.
inf_name() {
  if inf_has /api/extra/version .result && [ "$(jv .result)" = '"KoboldCpp"' ]; then
    kind=aphrodite
    [ "$hint" = koboldcpp ] && kind=koboldcpp
  elif inf_has /.well-known/localai.json .endpoints.models; then kind=localai
  elif inf_has /.well-known/serviceinfo .software.name && [ "$(jv .software.name)" = '"TabbyAPI"' ]; then kind=tabbyapi
  elif inf_has /lmstudio-greeting .lmstudio; then kind=lmstudio
  elif inf_has /v1/cluster/auth .auth; then kind=xinference
  elif inf_has /props .build_info; then kind=llama-server
  elif [ "$status" = needs-key ] && inf_has /version .version && [ "$(wc -l < "$INF/f")" -eq 1 ]; then kind=vllm
  elif [ "$status" = needs-key ] && inf_has /live .status && [ "$(jv .status)" = '"ok"' ]; then kind=lemonade
  elif [ "$status" = needs-key ] && inf_has /openapi.json .info.title; then
    if [ "$(jv .info.title)" = '"Jan API Server Endpoints"' ]; then kind=jan
    elif grep -q '^\.paths\./v1/internal/' "$INF/f"; then kind=text-generation-webui
    elif grep -q '^\.paths\./microserving/' "$INF/f"; then kind=mlc-llm
    fi
  fi
  [ -n "$kind" ] && return 0
  if inf_has /health/liveliness '' && [ "$(jv '')" = "\"I'm alive!\"" ]; then return 1; fi
  if inf_has /api/config .name && case "$(jv .name)" in *'Open WebUI'*) true ;; *) false ;; esac; then return 1; fi
  if inf_has /api/ping .online; then return 1; fi
  case "$hint" in koboldcpp | mlx-lm | nim) kind=$hint ;; *) kind=openai ;; esac
  # Any web app answers 401 or 403, so one that nothing named counts only for a runner's process.
  [ "$status" = up ] || [ "$OTHER" = 0 ]
}

# The systemd unit of a process, its user's ID for a user unit, and its Docker container, from
# its cgroup on stdin, as /proc/<pid>/cgroup has it.
inf_cgroup() {
  LC_ALL=C awk -F/ -v us="$US" '/^0::/ || /name=systemd:/ {
      u = ""; uid = ""; c = ""
      for (i = 2; i <= NF; i++) {
        if ($i ~ /^user@[0-9]+\.service$/) { uid = $i; gsub(/[^0-9]/, "", uid) }
        else if ($i ~ /\.service$/) u = $i
        if ($i ~ /^docker-[0-9a-f]+\.scope$/) c = substr($i, 8, 12)
        else if ($(i - 1) == "docker" && $i ~ /^[0-9a-f]+$/ && length($i) == 64) c = substr($i, 1, 12)
      }
      if (/^0::/) exit
    }
    END { if (c != "") u = ""; gsub(/[^ -~]/, "?", u); print substr(u, 1, 120) us (u == "" ? "" : uid) us c }'
}

# The Docker container that publishes the port being probed on that address or on every one of its
# family. Another can have the port on another address.
inf_container() {
  command -v docker >/dev/null 2>&1 && command -v timeout >/dev/null 2>&1 || return
  timeout 2 docker ps --filter "publish=$PORT" --format '{{.Names}}|{{.Ports}}' 2>/dev/null | LC_ALL=C awk -F '|' -v p="$PORT" -v host="$HOST" '{
      n = split($2, e, /, */)
      for (i = 1; i <= n; i++) {
        if (e[i] !~ /->.*\/tcp$/) continue
        h = e[i]; sub(/->.*/, "", h); port = h; sub(/.*:/, "", port); sub(/:[^:]*$/, "", h)
        gsub(/[][]/, "", h); m = split(port, r, "-")
        if ((host == "127.0.0.1" ? h == host || h == "0.0.0.0" : h == "::1" || h == "::") && p + 0 >= r[1] + 0 && p + 0 <= r[m] + 0) { print $1; exit }
      }
    }'
}

# Probes one port, in the README's order, and prints its runner if it is one, after how many of
# its models were left out and US.
inf_probe() {
  local kind="" status=up hint="" ver="" owned created models left extra="" unit="" uid="" ctr=""
  inf_get /info
  case "$ST" in 000 | hub) return ;; esac
  case "$(sed -n 's/^[Ss]erver: *//p' "$INF/h" | head -n 1)" in
    llama.cpp*) hint=llama-server ;; KoboldCppServer*) hint=koboldcpp ;; BaseHTTP*) hint=mlx-lm ;; nginx*) hint=nim ;;
  esac
  : > "$INF/ps"
  if [ "$(jv .router)" = '"text-generation-router"' ]; then
    # TGI's GET / is its health check, which can run a generation.
    kind=tgi ver=$(jv .version)
  else
    inf_get /
    [ "$ST" = hub ] && return
    case "$(head -n 1 "$INF/b")" in
      'Ollama is running'*) kind=ollama ;;
      'Docker Model Runner is running'*) kind=docker-model-runner ;;
      '"SGLang is running"'*) kind=sglang ;;
    esac
  fi
  if [ "$kind" = ollama ]; then
    inf_get /api/ps && mv "$INF/f" "$INF/ps"
    inf_get /api/tags
    [ "$ST" = 200 ] || return
    mv "$INF/f" "$INF/list"
  else
    inf_get /v1/models
    case "$ST" in
      401 | 403) status=needs-key ;;
      200) [ -n "$(jv .data)$(jv '.data[0].id')" ] || return ;;
      *) return ;;
    esac
    cp "$INF/f" "$INF/list"
    owned=$(jv '.data[0].owned_by') created=$(jv '.data[0].created')
    if [ -z "$kind" ] && [ "$status" = up ]; then
      case "$owned" in
        '"organization_owner"') kind=lmstudio ;;
        '"vllm"') kind=vllm; [ "$hint" = nim ] && kind=nim ;;
        '"sglang"' | '"lmdeploy"' | '"lemonade"' | '"koboldcpp"' | '"llama-swap"' | '"xinference"') kind=${owned//\"/} ;;
        '"sonar"' | '"aphrodite"') kind=aphrodite ;;
        '"MLC-LLM"') kind=mlc-llm ;;
        '"docker"') kind=docker-model-runner ;;
        '"llamacpp"') kind=llama-server ;;
        '"llama.cpp"' | '"mlx"' | '"remote"') [ "$created" = 1 ] && kind=jan ;;
        '"user"') [ "$created" = 0 ] && kind=text-generation-webui ;;
        '"tabbyAPI"') kind=tabbyapi ;;
        '"humanity"') return ;; # GPT4All, left for later
      esac
    elif [ -z "$kind" ]; then
      if [ "$hint" = llama-server ]; then kind=llama-server
      elif [ "$(jv .src)" = '"llama-swap"' ]; then kind=llama-swap
      elif [ "$(jv .message)" = '"Unauthorized."' ] && [ "$(jv .object)" = '"error"' ]; then kind=lmdeploy
      fi
    fi
    [ -n "$kind" ] || inf_name || return
  fi
  if [ "$kind" = llama-server ]; then
    case "$PNAME$(LC_ALL=C awk -F "$TAB" '$1 == ".data[0].id" { print $2 }' "$INF/list")" in *llamafile* | *'"/zip/'*) kind=llamafile ;; esac
  fi
  if [ "$kind" = lmstudio ] && [ "$status" = up ] && inf_has /api/v0/models '.data[0].id'; then cp "$INF/f" "$INF/list"; fi
  models='[]' left=0
  if [ "$status" = up ]; then
    models=$(LC_ALL=C awk -F "$TAB" -v b="$([ "$kind" = ollama ] && echo .models || echo .data)" -v kind="$kind" -v psf="$INF/ps" "$INF_LIST" "$INF/ps" "$INF/list")
    left=${models##*$'\n'} models=${models%%$'\n'*}
    case "$left" in '' | *[!0-9]*) left=0 ;; esac
  fi
  ver=$(printf '%s\n' "$ver" | LC_ALL=C awk '/^"[ -~]*"$/ && !/\\/ && length($0) <= 122')
  [ -n "$PID" ] && extra=",\"pid\":$PID,\"process\":$(json_str "$PNAME")"
  if [ "$OS" = Linux ]; then
    # Only root sees the pid of another user's process, such as Docker's or ollama.service's. The
    # inode of its socket tells the hub one run from the next instead.
    if [ -n "$PID" ]; then
      IFS="$US" read -r unit uid ctr < <(inf_cgroup 2>/dev/null < "$INFERENCE_PROC/$PID/cgroup")
    else
      IFS="$US" read -r unit uid ctr < <(inf_cgroup <<< "0::$CGROUP")
      [ -n "$SOCKET" ] && extra=",\"socket\":$SOCKET"
    fi
    # A port that a container publishes belongs to Docker itself. An older ss or kernel doesn't
    # say the cgroup, and then only Docker knows.
    case "$PNAME/$unit" in
      docker-proxy/* | */docker.service | */snap.docker.dockerd.service) unit="" uid="" ctr=$(inf_container) ;;
      /) [ -n "$ctr" ] || ctr=$(inf_container) ;;
    esac
    [ -n "$unit" ] && extra="$extra,\"unit\":$(json_str "$unit")"
    [ -n "$uid" ] && extra="$extra,\"unitUser\":$(json_str "$(id -nu "$uid" 2>/dev/null || echo "$uid")")"
    [ -n "$ctr" ] && extra="$extra,\"container\":$(json_str "${ctr:0:120}")"
  fi
  printf '%s%s{"port":%s,"bind":"%s","kind":"%s"%s,"status":"%s"%s,"models":%s}\n' "$left" "$US" \
    "$PORT" "$BIND" "$kind" "${ver:+,\"version\":$ver}" "$status" "$extra" "$models"
}

# systemctl, with a 2 s limit where timeout is there.
inf_systemctl() {
  if command -v timeout >/dev/null 2>&1; then timeout 2 systemctl "$@"; else systemctl "$@"; fi
}

# The runners that systemd has a unit for but that aren't running, such as ollama.service after
# `systemctl stop ollama`: the system's units and the agent user's, by their names. Each is
# "stopped" with the usual port of its kind, since it listens on none, and is left out when a
# runner in $INF/runners already has that port or that unit. One whose port another stopped unit
# has is left out too, and counted on a last line, "<count><US>". Only names and states are read.
inf_stopped() {
  local scope names
  [ "$OS" = Linux ] && command -v systemctl >/dev/null 2>&1 || return 0
  for scope in --system --user; do
    names=$(inf_systemctl "$scope" list-unit-files --type=service --no-legend --no-pager --plain 2>/dev/null |
      LC_ALL=C awk '$2 != "masked" && $1 ~ /^[A-Za-z0-9:_.-]+\.service$/ &&
        tolower($1) ~ /^(ollama|vllm|sglang|llama|local-?ai|tgi|text-generation-inference|xinference|koboldcpp)/ { print $1 }' | head -n 20)
    [ -n "$names" ] || continue
    # shellcheck disable=SC2086 # unit names have no spaces
    paste -d "$US" <(printf '%s\n' $names) <(inf_systemctl "$scope" is-active $names 2>/dev/null) | sed "s/\$/$US$scope/"
  done | LC_ALL=C awk -F "$US" -v us="$US" -v rf="$INF/runners" -v user="$(json_str "$(id -un 2>/dev/null)")" '
    BEGIN {
      while ((getline l < rf) > 0) {
        if (match(l, /"port":[0-9]+/)) found[substr(l, RSTART + 7, RLENGTH - 7)] = 1
        if (match(l, /"unit":"[^"]*"/)) found[substr(l, RSTART + 8, RLENGTH - 9)] = 1
      }
    }
    $2 == "inactive" || $2 == "failed" {
      u = tolower($1)
      if (u ~ /^ollama/) { k = "ollama"; p = 11434 }
      else if (u ~ /^vllm/) { k = "vllm"; p = 8000 }
      else if (u ~ /^sglang/) { k = "sglang"; p = 30000 }
      else if (u ~ /^llama-?swap/) { k = "llama-swap"; p = 8080 }
      else if (u ~ /^llamafile/) { k = "llamafile"; p = 8080 }
      else if (u ~ /^llama/) { k = "llama-server"; p = 9931 }
      else if (u ~ /^local-?ai/) { k = "localai"; p = 8080 }
      else if (u ~ /^(tgi|text-generation-inference)/) { k = "tgi"; p = 3000 }
      else if (u ~ /^xinference/) { k = "xinference"; p = 9997 }
      else { k = "koboldcpp"; p = 5001 }
      # The runner found running, which says more.
      if ((p in found) || ($1 in found)) next
      # Another stopped unit has the port, and a report has each port once.
      if (p in used) { left++; next }
      used[p] = 1
      printf "0%s{\"port\":%d,\"kind\":\"%s\",\"status\":\"stopped\",\"unit\":\"%s\"%s,\"models\":[]}\n", us, p, k, $1, ($3 == "--user" && user != "\"\"" ? ",\"unitUser\":" user : "")
    }
    # The units left out, on a line of their own with no runner.
    END { if (left) print left us }'
}

# Prints the report of the model runners on this machine, at most 20 with at most 200 models
# each. leftOut counts the runners and the models that were left out for that.
inference_print() {
  local INF OTHER PORT HOST BIND PID CGROUP SOCKET PNAME
  INF=$(mktemp -d "${TMPDIR:-/tmp}/bield-inference.XXXXXX") || return 1
  inf_candidates | while IFS="$US" read -r OTHER PORT HOST BIND PID CGROUP SOCKET PNAME; do inf_probe < /dev/null; done > "$INF/runners"
  inf_stopped > "$INF/stopped"
  cat "$INF/stopped" >> "$INF/runners"
  LC_ALL=C awk -F "$US" -v max=20 '{ r = substr($0, length($1) + 2) }
    r == "" { left += $1; next }
    ++k <= max { o = o (k > 1 ? "," : "") r; left += $1; next }
    { left++ }
    END { printf "{\"v\":1,\"runners\":[%s],\"leftOut\":%d}\n", o, left }' "$INF/runners"
  rm -rf "$INF"
}

# Sending the report. While the hub finds model runners (the heartbeat's answer says
# "inference":{"enabled":true}), a job in the background, like the threads one, runs the finder
# at most every INFERENCE_INTERVAL seconds and leaves the heartbeat's inference field in
# $IDIR/beat:
#   {"v":1,"hash":"<SHA-256 of the last report the hub took>"}
# It posts the full report when it changed or when the hub asks for one (the heartbeat's answer
# leaves $IDIR/want), but never again a report the hub refused, which only a change can fix.
# While finding is off, or with a hub that never says it's on, nothing is probed or sent. State,
# in $IDIR: beat, report.json, sent (the hash of the last report the hub took), refused (that of
# the last one it refused), want, backoff (until when no report is posted, after a 404), ports (the
# extra ones to look at, such as 9000,9001), lock/.
INFERENCE_INTERVAL="${INFERENCE_INTERVAL:-60}"
IDIR="$STATE_DIR/inference"

# Keeps the ports that an admin added for this machine, from the answer to a heartbeat, $1:
# "inference":{"enabled":true,"ports":[9000,9001]}. A change starts the next round at once.
inf_ports() {
  local ports="" had=""
  case "$1" in
    *'"inference":{'*'"ports":['*)
      ports=${1#*'"inference":{'} ports=${ports%%\}*}
      case "$ports" in *'"ports":['*) ports=${ports#*'"ports":['} ports=${ports%%]*} ;; *) ports="" ;; esac
      case "$ports" in *[!0-9,]*) ports="" ;; esac
      ;;
  esac
  [ -s "$IDIR/ports" ] && read -r had < "$IDIR/ports"
  [ "$ports" = "$had" ] && return
  NEXT_INF=0
  if [ -z "$ports" ]; then
    rm -f "$IDIR/ports"
  else
    mkdir -p "$IDIR" && echo "$ports" > "$IDIR/ports.new" && mv -f "$IDIR/ports.new" "$IDIR/ports"
  fi
}

# Posts the report, whose hash is $1, and says on stderr what went wrong.
inf_post() {
  local out status body
  out=$(printf 'header = "Authorization: Bearer %s"\n' "$SECRET" |
    curl -sS -m 30 -K - -w '\n%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-Bield: agent' \
      --data-binary "@$IDIR/report.json" "$SERVER_URL/api/agent/inference") || {
    echo "$(date '+%Y-%m-%d %H:%M:%S') inference: couldn't reach $SERVER_URL" >&2
    return 1
  }
  status=${out##*$'\n'}
  body=${out%$'\n'*}
  case "$status" in
    2??)
      echo "$1" > "$IDIR/sent"
      rm -f "$IDIR/want" "$IDIR/refused"
      return 0
      ;;
    404)
      case "$body" in
        *"on the tailnet"*) echo "$(date '+%Y-%m-%d %H:%M:%S') inference: HTTP 404: $(printf '%s' "$body" | cut -c 1-200)" >&2 ;;
        *)
          echo $(($(date +%s) + 600)) > "$IDIR/backoff"
          rm -f "$IDIR/beat" "$IDIR/want"
          echo "$(date '+%Y-%m-%d %H:%M:%S') inference: this hub doesn't take reports, so the agent asks again in 10 minutes" >&2
          ;;
      esac
      ;;
    400)
      # The hub keeps the report before, and would refuse this one each time.
      echo "$1" > "$IDIR/refused"
      rm -f "$IDIR/want"
      echo "$(date '+%Y-%m-%d %H:%M:%S') inference: HTTP 400, so the agent waits for the runners to change: $(printf '%s' "$body" | cut -c 1-200)" >&2
      ;;
    409) rm -f "$IDIR/want" ;; # finding is off; the next heartbeat says so
    *) echo "$(date '+%Y-%m-%d %H:%M:%S') inference: HTTP $status: $(printf '%s' "$body" | cut -c 1-200)" >&2 ;;
  esac
  return 1
}

# One round: find the runners, post the report if the hub needs it, and leave the heartbeat's field.
inference_once() {
  local rh sent="" refused=""
  mkdir -p "$IDIR" || return 1
  chmod 700 "$STATE_DIR" "$IDIR" 2>/dev/null
  thr_until "$IDIR/backoff" && return 0
  sess_lock "$IDIR" || return 0
  # shellcheck disable=SC2064
  trap "rm -rf '$IDIR/lock'" EXIT
  # Stopped when finding goes off, as threads_once is.
  trap '[ -n "${INF:-}" ] && rm -rf "$INF"; inf_forget; exit 143' TERM
  inference_print > "$IDIR/report.json" || return 1
  rh=$(thr_sha "$IDIR/report.json")
  [ -n "$rh" ] || return 1
  [ -f "$IDIR/sent" ] && read -r sent < "$IDIR/sent"
  [ -f "$IDIR/refused" ] && read -r refused < "$IDIR/refused"
  if { [ -f "$IDIR/want" ] || [ "$rh" != "$sent" ]; } && [ "$rh" != "$refused" ]; then
    if inf_post "$rh"; then
      sent=$rh
    elif thr_until "$IDIR/backoff"; then
      return 1
    fi
  fi
  printf '{"v":1,"hash":"%s"}\n' "$sent" > "$IDIR/beat.new" && mv -f "$IDIR/beat.new" "$IDIR/beat"
}

# Forgets what was found and sent, such as when the hub no longer finds runners.
inf_forget() {
  rm -f "$IDIR/ports" "$IDIR/beat" "$IDIR/beat.new" "$IDIR/sent" "$IDIR/want" "$IDIR/refused" "$IDIR/report.json" 2>/dev/null
}

# Whether the round with this process ID is still going. If it isn't, waits for it: bash 5 keeps a
# finished job in its table until then, and the longer the table, the slower it starts any process,
# so without this a heartbeat costs several times as much after a few days.
round_going() {
  [ -n "$1" ] || return 1
  kill -0 "$1" 2>/dev/null && return 0
  wait "$1" 2>/dev/null
  return 1
}

CODING=0
NEXT_SCAN=0
SCAN_PID=""
# After a heartbeat that said coding is on, starts a round in the background, niced and not more
# often than SESSIONS_INTERVAL, so that a long first read never makes a heartbeat late.
start_sessions() {
  local now
  [ "$CODING" = 1 ] || return 0
  now=$(date +%s)
  [ "$now" -ge "$NEXT_SCAN" ] || return 0
  if round_going "$SCAN_PID"; then return 0; fi
  NEXT_SCAN=$((now + SESSIONS_INTERVAL))
  if command -v nice >/dev/null 2>&1; then
    nice -n 19 "${BASH:-/bin/bash}" "$0" --sessions-once &
  else
    "${BASH:-/bin/bash}" "$0" --sessions-once &
  fi
  SCAN_PID=$!
}

NEXT_THR=0
THR_PID=""
THR_ON=""
# The same for threads, not more often than THREADS_INTERVAL. When coding is no longer watched,
# a round still going is told to stop, what was read is forgotten, and nothing more is read. The
# loop never waits for that round, which can be in a slow read, so a heartbeat is never late.
start_threads() {
  local now
  if [ "$CODING" != 1 ]; then
    if [ -n "$THR_ON" ]; then
      # THR_PID stays, so no new round starts while that one is still going.
      [ -n "$THR_PID" ] && kill "$THR_PID" 2>/dev/null
      thr_forget
      THR_ON=""
    fi
    return 0
  fi
  THR_ON=1
  now=$(date +%s)
  [ "$now" -ge "$NEXT_THR" ] || return 0
  if round_going "$THR_PID"; then return 0; fi
  NEXT_THR=$((now + THREADS_INTERVAL))
  if command -v nice >/dev/null 2>&1; then
    nice -n 19 "${BASH:-/bin/bash}" "$0" --threads-once &
  else
    "${BASH:-/bin/bash}" "$0" --threads-once &
  fi
  THR_PID=$!
}

INFERENCE=0
NEXT_INF=0
INF_PID=""
INF_ON=""
# The same for model runners, not more often than INFERENCE_INTERVAL. When finding goes off, the
# round still going is stopped with the probes it runs, so no port is asked anything more.
start_inference() {
  local now
  if [ "$INFERENCE" != 1 ]; then
    if [ -n "$INF_ON" ]; then
      if [ -n "$INF_PID" ]; then
        kill "$INF_PID" 2>/dev/null
        command -v pkill >/dev/null 2>&1 && pkill -TERM -P "$INF_PID" 2>/dev/null
      fi
      inf_forget
      INF_ON=""
    fi
    return 0
  fi
  INF_ON=1
  now=$(date +%s)
  [ "$now" -ge "$NEXT_INF" ] || return 0
  if round_going "$INF_PID"; then return 0; fi
  NEXT_INF=$((now + INFERENCE_INTERVAL))
  if command -v nice >/dev/null 2>&1; then
    nice -n 19 "${BASH:-/bin/bash}" "$0" --inference-once &
  else
    "${BASH:-/bin/bash}" "$0" --inference-once &
  fi
  INF_PID=$!
}

if [ "${1:-}" = "--print" ]; then
  build_payload
  printf '%s\n' "$payload"
  exit 0
fi

if [ "${1:-}" = "--once" ]; then
  send_heartbeat && echo "heartbeat sent to $SERVER_URL"
  exit $?
fi

# Reads the sessions on this machine and shows the report instead of sending it. All of it, as
# the files say now; BIELD_AGENT_STATE says where to keep what it has read.
if [ "${1:-}" = "--sessions-print" ]; then
  sess_collect && sess_report print
  exit $?
fi

# Reads the live threads of the coding tools on this machine and prints the report instead of
# sending it.
if [ "${1:-}" = "--threads-print" ]; then
  threads_print
  exit $?
fi

# Finds the model runners on this machine and prints the report.
if [ "${1:-}" = "--inference-print" ]; then
  inference_print
  exit $?
fi

# One round of reading and sending, as the loop below starts it in the background.
if [ "${1:-}" = "--sessions-once" ]; then
  sessions_once
  exit $?
fi

# The same for threads.
if [ "${1:-}" = "--threads-once" ]; then
  threads_once
  exit $?
fi

# The same for model runners.
if [ "${1:-}" = "--inference-once" ]; then
  inference_once
  exit $?
fi

# What an earlier run read may be long out of date.
thr_forget
inf_forget
# shellcheck disable=SC2064
trap '[ -n "$SCAN_PID" ] && kill "$SCAN_PID" 2>/dev/null; [ -n "$THR_PID" ] && kill "$THR_PID" 2>/dev/null; [ -n "$INF_PID" ] && kill "$INF_PID" 2>/dev/null' EXIT
while true; do
  delay="$INTERVAL"
  # A hub that refuses this agent, such as after an admin revoked it, won't
  # change its mind in 15 seconds, so ask every 5 minutes instead.
  send_heartbeat || case "$STATUS" in 401 | 403 | 409) delay=300 ;; esac
  start_sessions
  start_threads
  start_inference
  sleep "$delay"
done
