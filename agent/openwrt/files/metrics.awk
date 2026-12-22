# SPDX-License-Identifier: MIT
# System metrics only. Match agent.sh's units and default interface selection.
function quote(s,   n, parts, i, out) {
    gsub(/[[:cntrl:]]/, " ", s)
    n = split(s, parts, "\\")
    out = parts[1]
    for (i = 2; i <= n; i++) out = out "\\\\" parts[i]
    gsub(/"/, "\\\"", out)
    return "\"" out "\""
}
function bytes(n) { return sprintf("%.0f", n * 1024) }
BEGIN {
    rx = tx = cpu = used = diskUsed = diskTotal = "null"
    split(before, prev, " ")
    if (split(disk, df, " ") == 2 && df[2] > 0) {
        diskUsed = bytes(df[1])
        diskTotal = bytes(df[2])
    }
}
$1 == "cpu" {
    for (i = 2; i <= 9; i++) total += $i
    delta = total - prev[1]
    if (delta > 0 && prev[1] > 0) {
        busy = 100 * (1 - ($5 + $6 - prev[2]) / delta)
        cpu = sprintf("%.1f", busy < 0 ? 0 : (busy > 100 ? 100 : busy))
    }
}
/^cpu[0-9]+ / { cores++ }
$1 == "MemTotal:" { mt = $2 }
$1 == "MemAvailable:" { available = $2; haveMem = 1 }
$1 == "SwapTotal:" { st = $2 }
$1 == "SwapFree:" { sf = $2 }
FILENAME == "/proc/loadavg" { l1 = $1; l5 = $2; l15 = $3; split($4, tasks, "/") }
FILENAME == "/proc/uptime" { uptime = int($1) }
FILENAME == "/proc/net/dev" && $1 == nic ":" { rx = $2; tx = $10 }
END {
    if (!mt || !cores || !tasks[2]) exit 1
    if (haveMem && available <= mt) used = bytes(mt - available)
    printf "{\"v\":1,\"agentVersion\":%s,\"os\":\"linux\",", quote(version)
    printf "\"hostname\":%s,\"osVersion\":%s,\"model\":%s,", quote(ENVIRON["HOST_LABEL"]), quote(ENVIRON["RELEASE"]), quote(ENVIRON["MODEL"])
    printf "\"kernel\":%s,\"arch\":%s,", quote(kernel), quote(arch)
    printf "\"metrics\":{\"cpu\":%s,\"cores\":%d,\"load\":[%s,%s,%s],", cpu, cores, l1, l5, l15
    printf "\"memUsed\":%s,\"memTotal\":%s,\"swapUsed\":%s,\"swapTotal\":%s,", used, bytes(mt), bytes(st - sf), bytes(st)
    printf "\"diskUsed\":%s,\"diskTotal\":%s,\"netRxTotal\":%s,\"netTxTotal\":%s,", diskUsed, diskTotal, rx, tx
    printf "\"temp\":null,\"battery\":null,\"uptime\":%d,\"procs\":%d},\"usage\":null}\n", uptime, tasks[2]
}
