#!/bin/bash
# SPDX-License-Identifier: MIT
# Reads the S.M.A.R.T. health of this machine's drives with smartctl, and writes it to a file that
# the Bield agent reads. Only root can ask a drive, so bield-smart.timer runs this as root once an
# hour (see smart-install.sh), and the agent runs without. It takes nothing from the agent or from
# Bield, changes nothing on the drives, and leaves out their serial numbers.
set -u

OUT=${1:-/var/lib/bield-smart/report.json}
SYS=${2:-/sys}

# smartctl's status is a sum of flags, and 255 has all of them, so it can also say that the drive
# sleeps.
ASLEEP=255

# Makes a JSON object of what smartctl says in lines such as "json.smart_status.passed = true;",
# whose values are JSON already, or nothing for a drive without S.M.A.R.T., such as a virtual one.
# The model has no braces, so that a report can be split at them.
# shellcheck disable=SC2016
DRIVE_AWK='
function num(v) { return v ~ /^[0-9]+$/ ? v : "" }
# The raw value of an attribute, if its name fits, since makers use the numbers for different things:
# 197 is no count of sectors on some SSDs. It can have more after the number, such as "0 (0 1)".
function raw(id, name,    v) { if (LABEL[id] !~ name) return ""; v = RAW[id]; gsub(/"/, "", v); sub(/[^0-9].*/, "", v); return num(v) }
function add(k, v) { if (v != "") o = o ",\"" k "\":" v }
{
  i = index($0, " = ")
  if (substr($0, 1, 5) != "json." || !i) next
  k = substr($0, 6, i - 6); v = substr($0, i + 3); sub(/;$/, "", v)
  if (match(k, /^ata_smart_attributes\.table\[[0-9]+\]\./)) {
    row = substr(k, 1, RLENGTH); f = substr(k, RLENGTH + 1)
    if (f == "id") ID[row] = v
    else if (f == "name") LABEL[ID[row]] = v
    else if (f == "value") VALUE[ID[row]] = v
    else if (f == "raw.string") RAW[ID[row]] = v
  } else if (match(k, /^ata_device_statistics\.pages\[[0-9]+\]\.table\[[0-9]+\]\./)) {
    f = substr(k, RLENGTH + 1)
    if (f == "name") stat = v
    else if (f == "value" && stat == "\"Percentage Used Endurance Indicator\"") used = num(v)
  } else V[k] = v
}
END {
  h = "nvme_smart_health_information_log."
  passed = V["smart_status.passed"]
  if (passed != "true" && passed != "false") passed = ""
  temp = num(V["temperature.current"]); hours = num(V["power_on_time.hours"])
  if (passed == "" && hours == "") exit
  model = V["model_name"]; if (model == "") model = V["scsi_model_name"]
  gsub(/[{}]/, "", model)
  if (used == "") used = num(V["endurance_used.current_percent"])
  if (used == "") used = num(V[h "percentage_used"])
  if (used == "") used = num(V["scsi_percentage_used_endurance_indicator"])
  # What a drive has left, for those that only say it as an attribute.
  n = split("177 Wear_Leveling_Count 202 Percent_Lifetime_Remain 231 SSD_Life_Left 233 Media_Wearout_Indicator", W, " ")
  for (i = 1; i < n && used == ""; i += 2)
    if (LABEL[W[i]] == "\"" W[i + 1] "\"" && num(VALUE[W[i]]) != "" && VALUE[W[i]] + 0 <= 100) used = 100 - VALUE[W[i]]
  moved = raw(5, "Reallo|Retired"); if (moved == "") moved = num(V["scsi_grown_defect_list"])
  o = "{\"name\":\"" name "\",\"at\":" now
  add("model", model); add("passed", passed); add("temp", temp); add("hours", hours); add("used", used)
  add("spare", num(V[h "available_spare"])); add("spareMin", num(V[h "available_spare_threshold"]))
  add("warning", num(V[h "critical_warning"])); add("mediaErrors", num(V[h "media_errors"]))
  add("reallocated", moved); add("pending", raw(197, "Pending_Sector")); add("uncorrectable", raw(198, "Uncorrect"))
  print o "}"
}'

now=$(date +%s)
last=""
if [ -r "$OUT" ]; then last=$(tr '}' '\n' < "$OUT"); fi

drives="" count=0
for dir in "$SYS"/block/*; do
  name=${dir##*/}
  [ -e "$dir/device" ] && [ "$count" -lt 32 ] || continue
  case "$name" in
    nvme*c*n*) continue ;; # one path of a drive that has several
    sd[a-z]* | hd[a-z]* | nvme[0-9]*n[0-9]*) ;;
    *) continue ;;
  esac
  # Asking a drive that sleeps would wake it, so its last answer stays. Finding out what kind of
  # drive it is could wake it too, and the kernel knows that for SATA.
  vendor="" kind=()
  if [ -r "$dir/device/vendor" ]; then read -r vendor < "$dir/device/vendor"; fi
  if [ "$vendor" = ATA ]; then kind=(-d sat); fi
  said=$(timeout 60 smartctl ${kind[@]+"${kind[@]}"} --json=g -n "standby,$ASLEEP" -i -H -A -l ssd "/dev/$name" < /dev/null 2>/dev/null)
  if [ "$?" -eq "$ASLEEP" ]; then
    drive=$(sed -n 's/^.*\({"name":"'"$name"'",.*\)$/\1/p' <<< "$last")
    drive=${drive:-"{\"name\":\"$name\",\"at\":$now"}
    drive="${drive%,\"asleep\":true},\"asleep\":true}"
  else
    drive=$(LC_ALL=C awk -v name="$name" -v now="$now" "$DRIVE_AWK" <<< "$said")
  fi
  [ -n "$drive" ] || continue
  drives="$drives${drives:+,}$drive" count=$((count + 1))
done

# A rename, so the agent never reads half a report.
umask 022
printf '{"v":1,"at":%s,"drives":[%s]}\n' "$now" "$drives" > "$OUT.new" && mv -f "$OUT.new" "$OUT"
