# SPDX-License-Identifier: MIT
# A made-up Windows machine for agent.ps1, so its tests run where CIM doesn't. Dot-source it, then
# run the script: PowerShell finds these functions before the cmdlets of the same names.
#
# It has 4 cores, and between the two samples of the counters, one second apart, the CPU is 75%
# idle; chrome (two processes) uses 60% of the machine, the svchost that runs Dnscache and NlaSvc
# 2.5%, the kernel 1%, and newproc, which started in between, 5%.

$global:FakeSample = @{}

function Get-CimInstance {
  param([Parameter(Position = 0)][string]$ClassName, [string]$Filter, [string[]]$Property, [string]$Namespace)
  $n = $global:FakeSample[$ClassName] = 1 + [int]$global:FakeSample[$ClassName]
  $at = [long]133000000000000000 + $n * 10000000
  $perf = { param($Name, $IDProcess, $Ticks, $Mem) [pscustomobject]@{
      Name = $Name; IDProcess = $IDProcess; PercentProcessorTime = [uint64]$Ticks; Timestamp_Sys100NS = [uint64]$at; WorkingSetPrivate = [uint64]$Mem
    } }
  switch ($ClassName) {
    'Win32_OperatingSystem' {
      [pscustomobject]@{
        Caption = 'Microsoft Windows 11 Pro'; Version = '10.0.26100'; TotalVisibleMemorySize = [uint64]16777216
        FreePhysicalMemory = [uint64]4194304; LastBootUpTime = (Get-Date).AddHours(-1)
      }
    }
    'Win32_ComputerSystem' { [pscustomobject]@{ NumberOfLogicalProcessors = [uint32]4; Model = 'Test PC ' } }
    'Win32_PerfRawData_PerfOS_Processor' {
      [pscustomobject]@{ Name = '_Total'; PercentProcessorTime = [uint64](50000000 + $n * 7500000); Timestamp_Sys100NS = [uint64]$at }
    }
    'Win32_PerfRawData_PerfProc_Process' {
      & $perf 'Idle' 0 ($n * 30000000) 8192
      & $perf '_Total' 0 ($n * 40000000) 999999999
      & $perf 'System' 4 (1000000 + $n * 400000) 155648
      & $perf 'chrome' 100 (90000000 + $n * 20000000) 314572800
      & $perf 'chrome#1' 101 (5000000 + $n * 4000000) 104857600
      & $perf 'svchost' 200 (3000000 + $n * 1000000) 10485760
      if ($n -gt 1) { & $perf 'newproc#2' 300 2000000 1048576 }
    }
    'Win32_Process' {
      [pscustomobject]@{ Handle = '4'; ProcessId = [uint32]4; Name = 'System'; CommandLine = $null; ExecutablePath = $null }
      [pscustomobject]@{ Handle = '100'; ProcessId = [uint32]100; Name = 'chrome.exe'; CommandLine = '"C:\Program Files\Google\Chrome\Application\chrome.exe"'; ExecutablePath = 'C:\Program Files\Google\Chrome\Application\chrome.exe' }
      [pscustomobject]@{ Handle = '101'; ProcessId = [uint32]101; Name = 'chrome.exe'; CommandLine = '"C:\Program Files\Google\Chrome\Application\chrome.exe" --type=renderer'; ExecutablePath = 'C:\Program Files\Google\Chrome\Application\chrome.exe' }
      [pscustomobject]@{ Handle = '200'; ProcessId = [uint32]200; Name = 'svchost.exe'; CommandLine = 'C:\Windows\system32\svchost.exe -k NetworkService -p'; ExecutablePath = 'C:\Windows\system32\svchost.exe' }
    }
    'Win32_Service' {
      [pscustomobject]@{ Name = 'NlaSvc'; ProcessId = [uint32]200 }
      [pscustomobject]@{ Name = 'Dnscache'; ProcessId = [uint32]200 }
    }
    'Win32_PageFileUsage' { [pscustomobject]@{ AllocatedBaseSize = [uint32]2048; CurrentUsage = [uint32]512 } }
    'Win32_LogicalDisk' { [pscustomobject]@{ DeviceID = 'C:'; Size = [uint64]500GB; FreeSpace = [uint64]200GB } }
    'Win32_PerfFormattedData_Counters_ThermalZoneInformation' { [pscustomobject]@{ Temperature = [uint32]321 } }
    'Win32_Battery' { [pscustomobject]@{ EstimatedChargeRemaining = [uint16]80; BatteryStatus = [uint16]2 } }
    default { throw "Invalid class: $ClassName" }
  }
}

function Invoke-CimMethod {
  param($InputObject, [string]$MethodName)
  if ($InputObject.ProcessId -eq 4) { throw 'Access denied' }
  [pscustomobject]@{ ReturnValue = 0; User = 'alice' }
}

function Get-ItemProperty {
  param([Parameter(Position = 0)][string]$Path)
  [pscustomobject]@{ DisplayVersion = '24H2'; UBR = 2605 }
}
