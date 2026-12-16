# SPDX-License-Identifier: MIT
# Removes the Bield agent from a Windows machine, and asks the hub to forget it. It needs PowerShell
# as administrator. The hub serves this script to anyone.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

__LAYOUT__

if (-not (Test-Admin)) {
  Fail 'Run this in PowerShell as administrator: the agent runs as a scheduled task, which only an administrator can remove.'
}

# Stop the agent first, so no heartbeat arrives after the hub forgets it.
Stop-Agent

$settings = Read-Conf
if ($settings.SERVER_URL) {
  $url = $settings.SERVER_URL.TrimEnd('/')
  $res = Invoke-Hub 'DELETE' "$url/api/agent/enrollment" ([string]$settings.SECRET)
  if (-not $res) {
    [Console]::Error.WriteLine("Couldn't reach Bield, so revoke the agent on its Agents page.")
  } elseif ($res.Status -ge 200 -and $res.Status -lt 300) {
    [Console]::Out.WriteLine("Bield forgot this machine's agent.")
  } elseif ($res.Status -eq 401) {
    # An admin revoked the agent, and Bield forgot it already.
    [Console]::Out.WriteLine("Bield doesn't know this agent's secret: it was revoked. If Bield's Agents page still lists it, revoke it there.")
  } else {
    [Console]::Error.WriteLine("Bield answered HTTP $($res.Status), so revoke the agent on its Agents page.")
  }
}

if (Test-Path -LiteralPath $Dir) { Remove-Item -LiteralPath $Dir -Recurse -Force }
[Console]::Out.WriteLine("Removed $Name.")
