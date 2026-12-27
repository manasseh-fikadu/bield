# SPDX-License-Identifier: MIT
# Puts back the version of the Bield agent from before its last update on a Windows machine. The
# agent keeps its secret. It needs PowerShell as administrator. The hub serves this script to anyone.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

__LAYOUT__

if (-not (Test-Admin)) {
  Fail 'Run this in PowerShell as administrator: only an administrator can change the agent.'
}
if (-not (Test-Path -LiteralPath $PreviousFile -PathType Leaf)) {
  Fail "There's no earlier version of the agent on this machine to go back to."
}
$new = Get-AgentVersion ([IO.File]::ReadAllText($AgentFile))
$old = Get-AgentVersion ([IO.File]::ReadAllText($PreviousFile))

# The earlier version stays until the end, so this can run again if it's cut short.
Stop-ScheduledTask -TaskName $Name
Copy-Item -LiteralPath $AgentFile -Destination "$AgentFile.new" -Force
Copy-Item -LiteralPath $PreviousFile -Destination $AgentFile -Force
[Console]::Out.WriteLine("Sending a heartbeat with version $old ...")
$sent = Send-Heartbeat
if ($sent) {
  Remove-Item -LiteralPath $PreviousFile -Force
} else {
  Copy-Item -LiteralPath "$AgentFile.new" -Destination $AgentFile -Force
}
Remove-Item -LiteralPath "$AgentFile.new" -Force
Start-ScheduledTask -TaskName $Name
if (-not $sent) {
  Fail "Version $old's heartbeat failed, so version $new stays. Fix what it says above, and go back again."
}
[Console]::Out.WriteLine("Done. The agent is back on version $old.")
