# SPDX-License-Identifier: MIT
# Bield agent for Windows: sends a metrics heartbeat to the hub every INTERVAL seconds, the same
# heartbeat as agent.sh. Runs on Windows PowerShell 5.1, which comes with Windows, and reads
# everything from CIM and the performance counters it serves, so it needs no modules.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File agent.ps1 -Print
#
# -Print (or --print) shows the heartbeat and sends nothing. -Once (or --once) sends one and
# says what the hub answered. With neither, it sends one every INTERVAL seconds. A reading that
# fails is left null, as agent.sh does, so a counter one machine lacks never stops the heartbeat.

$ErrorActionPreference = 'Stop'

# Keep in step with AGENT_VERSION in agent.sh.
$AgentVersion = '1.6.0'

$Mode = 'loop'
foreach ($a in $args) {
  switch -Regex ($a) {
    '^--?print$' { $Mode = 'print' }
    '^--?once$' { $Mode = 'once' }
    default {
      [Console]::Error.WriteLine("unknown option: $a (use -Print or -Once)")
      exit 2
    }
  }
}

# Runs Read and returns what it gives, or $null if it fails.
function Read-Value([scriptblock]$Read) {
  try { & $Read } catch { $null }
}

# Writes Value as JSON. Text keeps to ASCII, with every other character escaped, so the console's
# code page can't change it, and control characters become spaces, as in agent.sh.
function Write-Json([System.Text.StringBuilder]$Sb, $Value) {
  $inv = [Globalization.CultureInfo]::InvariantCulture
  if ($null -eq $Value) {
    [void]$Sb.Append('null')
  } elseif ($Value -is [bool]) {
    [void]$Sb.Append($(if ($Value) { 'true' } else { 'false' }))
  } elseif ($Value -is [string] -or $Value -is [char]) {
    [void]$Sb.Append('"')
    foreach ($c in ([string]$Value).ToCharArray()) {
      $n = [int]$c
      if ($c -eq '"') { [void]$Sb.Append('\"') }
      elseif ($c -eq '\') { [void]$Sb.Append('\\') }
      elseif ($n -eq 13) { }
      elseif ($n -lt 32 -or $n -eq 127) { [void]$Sb.Append(' ') }
      elseif ($n -gt 126) { [void]$Sb.Append('\u' + $n.ToString('x4', $inv)) }
      else { [void]$Sb.Append($c) }
    }
    [void]$Sb.Append('"')
  } elseif ($Value -is [Collections.IDictionary]) {
    [void]$Sb.Append('{')
    $first = $true
    foreach ($k in $Value.Keys) {
      if (-not $first) { [void]$Sb.Append(',') }
      $first = $false
      Write-Json $Sb ([string]$k)
      [void]$Sb.Append(':')
      Write-Json $Sb $Value[$k]
    }
    [void]$Sb.Append('}')
  } elseif ($Value -is [Collections.IEnumerable]) {
    [void]$Sb.Append('[')
    $first = $true
    foreach ($v in $Value) {
      if (-not $first) { [void]$Sb.Append(',') }
      $first = $false
      Write-Json $Sb $v
    }
    [void]$Sb.Append(']')
  } elseif ($Value -is [double] -or $Value -is [single] -or $Value -is [decimal]) {
    if ([double]::IsNaN($Value) -or [double]::IsInfinity($Value)) { [void]$Sb.Append('null') }
    else { [void]$Sb.Append($Value.ToString('0.##', $inv)) }
  } else {
    [void]$Sb.Append(([IFormattable]$Value).ToString($null, $inv))
  }
}

# The processes, grouped as agent.sh groups them: the heaviest 12 groups and 12 processes by CPU
# and by memory, from two samples of the performance counters a second apart. CPU is a share of
# the whole machine, and memory is the private working set, as Task Manager shows it.
function Get-Usage($Before, $After, $Processes, [int]$Cores) {
  $prev = @{}
  foreach ($r in $Before) { $prev[[int]$r.IDProcess] = $r }
  $info = @{}
  foreach ($p in $Processes) { if ($p) { $info[[int]$p.ProcessId] = $p } }
  $services = @{}
  foreach ($s in @(Read-Value { Get-CimInstance Win32_Service -Filter "State='Running'" -Property Name, ProcessId })) {
    if (-not $s -or -not $s.ProcessId) { continue }
    $id = [int]$s.ProcessId
    if (-not $services.ContainsKey($id)) { $services[$id] = New-Object System.Collections.Generic.List[string] }
    $services[$id].Add([string]$s.Name)
  }
  $span = [long]@($After)[0].Timestamp_Sys100NS - [long]@($Before)[0].Timestamp_Sys100NS
  $most = [double]$span * [math]::Max(1, $Cores)

  $rows = New-Object System.Collections.Generic.List[object]
  foreach ($r in $After) {
    $id = [int]$r.IDProcess
    # Idle and _Total, which aren't processes.
    if ($id -eq 0) { continue }
    $ticks = [long]$r.PercentProcessorTime
    $old = $prev[$id]
    # Not in the first sample: it started in between, so all its time counts.
    if ($old -and [long]$old.PercentProcessorTime -le $ticks) { $ticks -= [long]$old.PercentProcessorTime }
    $cpu = 0.0
    if ($most -gt 0) { $cpu = [math]::Min(100.0, 100.0 * $ticks / $most) }
    $p = $info[$id]
    $exe = if ($p) { [string]$p.Name } else { [string]$r.Name -replace '#\d+$', '' }
    $name = $exe -replace '\.exe$', ''
    $cmd = "[$name]"
    if ($p -and $p.CommandLine) { $cmd = [string]$p.CommandLine }
    elseif ($p -and $p.ExecutablePath) { $cmd = [string]$p.ExecutablePath }
    if ($id -eq 4 -or $exe -ceq 'Registry' -or $exe -ceq 'Memory Compression' -or $exe -ceq 'Secure System') {
      $group = 'kernel:Kernel'
    } elseif ($services.ContainsKey($id)) {
      $group = 'service:' + (($services[$id] | Sort-Object) -join ', ')
    } else {
      $group = 'other:' + $name
    }
    $rows.Add([pscustomobject]@{
        Index = $rows.Count; Pid = $id; Name = $name; Cpu = $cpu; Mem = [long]$r.WorkingSetPrivate
        Group = $group; Cmd = $cmd
      })
  }

  $groups = [ordered]@{}
  foreach ($r in $rows) {
    if (-not $groups.Contains($r.Group)) {
      $groups[$r.Group] = [pscustomobject]@{ Index = $groups.Count; Key = $r.Group; Cpu = 0.0; Mem = [long]0; N = 0; Names = @{} }
    }
    $g = $groups[$r.Group]
    $g.Cpu += $r.Cpu; $g.Mem += $r.Mem; $g.N++
    if (-not $g.Names.ContainsKey($r.Name)) { $g.Names[$r.Name] = [pscustomobject]@{ Name = $r.Name; Cpu = 0; Mem = [long]0 } }
    $g.Names[$r.Name].Cpu += [math]::Floor($r.Cpu * 10)
    $g.Names[$r.Name].Mem += $r.Mem
  }
  $groupList = @($groups.Values)

  $out = [ordered]@{ groups = (New-Object System.Collections.Generic.List[object]); procs = (New-Object System.Collections.Generic.List[object]) }
  $chosen = @{}
  foreach ($by in 'Cpu', 'Mem') {
    $groupList | Where-Object { $_.$by -gt 0 } | Sort-Object $by -Descending | Select-Object -First 12 | ForEach-Object { $chosen[$_.Index] = $true }
  }
  foreach ($g in $groupList) {
    if (-not $chosen[$g.Index]) { continue }
    $top = @($g.Names.Values | Sort-Object @{ Expression = 'Cpu'; Descending = $true }, @{ Expression = 'Mem'; Descending = $true } |
        Select-Object -First 3 | ForEach-Object { $_.Name })
    $out.groups.Add(@($g.Key, [math]::Round($g.Cpu, 2), $g.Mem, $g.N, $top))
  }
  $chosen = @{}
  foreach ($by in 'Cpu', 'Mem') {
    $rows | Where-Object { $_.$by -gt 0 } | Sort-Object $by -Descending | Select-Object -First 12 | ForEach-Object { $chosen[$_.Index] = $true }
  }
  $tc = 0.0; $tm = [long]0
  foreach ($r in $rows) {
    $tc += $r.Cpu; $tm += $r.Mem
    if (-not $chosen[$r.Index]) { continue }
    $p = $info[$r.Pid]
    $user = ''
    if ($p) { $user = [string](Read-Value { (Invoke-CimMethod -InputObject $p -MethodName GetOwner).User }) }
    $cmd = $r.Cmd
    if ($cmd.Length -gt 160) { $cmd = $cmd.Substring(0, 160) }
    $out.procs.Add(@($r.Pid, $r.Name, $user, [math]::Round($r.Cpu, 2), $r.Mem, $r.Group, $cmd))
  }
  $out.total = @([math]::Round($tc, 2), $tm, $rows.Count)
  $out
}

# The network interface the default route goes out of, and the bytes it has received and sent.
function Get-NetTotals {
  $index = Read-Value {
    (Get-CimInstance -Namespace root/StandardCimv2 MSFT_NetRoute -Filter "DestinationPrefix='0.0.0.0/0'" |
        Sort-Object RouteMetric | Select-Object -First 1).InterfaceIndex
  }
  $best = $null
  $routed = $null
  foreach ($n in [Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces()) {
    if ($n.OperationalStatus -ne 'Up' -or $n.NetworkInterfaceType -eq 'Loopback') { continue }
    $ip = $n.GetIPProperties()
    $i = Read-Value { $ip.GetIPv4Properties().Index }
    if ($null -ne $index -and $i -eq $index) { $best = $n; break }
    # Without the route table, the first interface with an IPv4 gateway.
    if (-not $routed) {
      foreach ($gw in $ip.GatewayAddresses) {
        if ($gw.Address.AddressFamily -eq 'InterNetwork' -and -not $gw.Address.Equals([Net.IPAddress]::Any)) { $routed = $n; break }
      }
    }
  }
  if (-not $best) { $best = $routed }
  if ($best) {
    $st = $best.GetIPStatistics()
    [long]$st.BytesReceived
    [long]$st.BytesSent
  }
}

function Get-Payload {
  $os = Read-Value { Get-CimInstance Win32_OperatingSystem }
  $cs = Read-Value { Get-CimInstance Win32_ComputerSystem }
  $cores = [Environment]::ProcessorCount
  if ($cs -and $cs.NumberOfLogicalProcessors) { $cores = [int]$cs.NumberOfLogicalProcessors }

  # CPU, for the machine and for each process, over one second.
  $cpuQuery = { Get-CimInstance Win32_PerfRawData_PerfOS_Processor -Filter "Name='_Total'" -Property Name, PercentProcessorTime, Timestamp_Sys100NS }
  $procQuery = { Get-CimInstance Win32_PerfRawData_PerfProc_Process -Property Name, IDProcess, PercentProcessorTime, Timestamp_Sys100NS, WorkingSetPrivate }
  $cpu1 = Read-Value $cpuQuery
  $procs1 = @(Read-Value $procQuery)
  if ($cpu1 -or $procs1[0]) { Start-Sleep -Seconds 1 }
  $cpu2 = Read-Value $cpuQuery
  $procs2 = @(Read-Value $procQuery)
  $cpu = $null
  if ($cpu1 -and $cpu2) {
    $span = [long]$cpu2.Timestamp_Sys100NS - [long]$cpu1.Timestamp_Sys100NS
    if ($span -gt 0) {
      $idle = ([long]$cpu2.PercentProcessorTime - [long]$cpu1.PercentProcessorTime) / [double]$span
      $cpu = [math]::Round([math]::Min(100, [math]::Max(0, 100 * (1 - $idle))), 1)
    }
  }
  $processes = @(Read-Value { Get-CimInstance Win32_Process -Property Handle, ProcessId, Name, CommandLine, ExecutablePath })
  $usage = $null
  if ($procs1[0] -and $procs2[0]) { $usage = Read-Value { Get-Usage $procs1 $procs2 $processes $cores } }

  $memUsed = $null; $memTotal = $null; $uptime = $null; $osVersion = ''; $kernel = ''
  if ($os) {
    $memTotal = [long]$os.TotalVisibleMemorySize * 1024
    $memUsed = $memTotal - [long]$os.FreePhysicalMemory * 1024
    $uptime = [long]((Get-Date) - $os.LastBootUpTime).TotalSeconds
    $osVersion = ([string]$os.Caption).Trim() -replace '^Microsoft ', ''
    $kernel = [string]$os.Version
  }
  # Windows 10 and later name their feature update (24H2) and patch level (UBR) only here.
  $cv = Read-Value { Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' }
  if ($cv) {
    if ($osVersion -and $cv.PSObject.Properties['DisplayVersion']) { $osVersion += ' ' + $cv.DisplayVersion }
    if ($kernel -and $cv.PSObject.Properties['UBR']) { $kernel += '.' + $cv.UBR }
  }

  $swapTotal, $swapUsed = Read-Value {
    $t = [long]0; $u = [long]0
    foreach ($f in @(Get-CimInstance Win32_PageFileUsage)) { $t += [long]$f.AllocatedBaseSize; $u += [long]$f.CurrentUsage }
    $t * 1MB
    $u * 1MB
  }
  $diskTotal, $diskUsed = Read-Value {
    $d = Get-CimInstance Win32_LogicalDisk -Filter "DeviceID='$($env:SystemDrive)'"
    if ($d -and $d.Size) {
      [long]$d.Size
      [long]$d.Size - [long]$d.FreeSpace
    }
  }
  $netRx, $netTx = Read-Value { Get-NetTotals }

  $temp = Read-Value {
    $k = (@(Get-CimInstance Win32_PerfFormattedData_Counters_ThermalZoneInformation) | Measure-Object Temperature -Maximum).Maximum
    if ($k -gt 0) { [math]::Round($k - 273.15, 1) }
  }
  $battery = Read-Value {
    $b = @(Get-CimInstance Win32_Battery)
    if ($b.Count -gt 0) {
      $status = @($b | ForEach-Object { [int]$_.BatteryStatus })
      [ordered]@{
        pct = [int]($b | Measure-Object EstimatedChargeRemaining -Average).Average
        # 6 to 9 are kinds of charging, and 1, 4 and 5 mean it runs on the battery.
        charging = @($status | Where-Object { $_ -ge 6 -and $_ -le 9 }).Count -gt 0
        onAc = @($status | Where-Object { $_ -ne 1 -and $_ -ne 4 -and $_ -ne 5 }).Count -gt 0
      }
    }
  }

  $arch = $env:PROCESSOR_ARCHITEW6432
  if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
  switch ([string]$arch) {
    'AMD64' { $arch = 'x86_64' }
    'ARM64' { $arch = 'aarch64' }
    'x86' { $arch = 'i686' }
  }
  $procCount = $null
  if ($processes[0]) { $procCount = $processes.Count }

  $beat = [ordered]@{
    v = 1
    agentVersion = $AgentVersion
    hostname = [string](Read-Value { [Net.Dns]::GetHostName() })
    os = 'windows'
    osVersion = [string]$osVersion
    kernel = [string]$kernel
    model = [string](Read-Value { ([string]$cs.Model).Trim() })
    arch = [string]$arch
    metrics = [ordered]@{
      cpu = $cpu
      cores = $cores
      # Windows has no load average.
      load = @($null, $null, $null)
      memUsed = $memUsed
      memTotal = $memTotal
      swapUsed = $swapUsed
      swapTotal = $swapTotal
      diskUsed = $diskUsed
      diskTotal = $diskTotal
      netRxTotal = $netRx
      netTxTotal = $netTx
      temp = $temp
      battery = $battery
      uptime = $uptime
      procs = $procCount
    }
    usage = $usage
  }
  $sb = New-Object System.Text.StringBuilder
  Write-Json $sb $beat
  $sb.ToString()
}

function Write-Log([string]$Message) {
  [Console]::Error.WriteLine((Get-Date -Format 'yyyy-MM-dd HH:mm:ss') + ' ' + $Message)
}

# Sends one heartbeat and returns whether the hub took it. If it didn't, says why on stderr, with
# what the hub answered, and leaves the HTTP status in $script:Status.
function Send-Heartbeat {
  $script:Status = 0
  $body = [Text.Encoding]::UTF8.GetBytes((Get-Payload))
  $resp = $null
  try {
    $req = [Net.HttpWebRequest]::Create("$ServerUrl/api/agent/heartbeat")
    $req.Method = 'POST'
    $req.Timeout = 10000
    $req.ContentType = 'application/json'
    # Bield refuses POSTs without an X-Bield header, which pages on other sites can't send.
    $req.Headers.Add('Authorization', "Bearer $Secret")
    $req.Headers.Add('X-Bield', 'agent')
    $req.ContentLength = $body.Length
    $stream = $req.GetRequestStream()
    $stream.Write($body, 0, $body.Length)
    $stream.Close()
    $resp = $req.GetResponse()
  } catch {
    $e = $_.Exception
    while ($e -and -not ($e -is [Net.WebException])) { $e = $e.InnerException }
    if ($e) { $resp = $e.Response }
    if (-not $resp) {
      Write-Log "heartbeat failed: couldn't reach $ServerUrl"
      return $false
    }
  }
  $code = [int]$resp.StatusCode
  # An answer can break off halfway, which counts as not reaching the hub, as with curl in agent.sh.
  # Windows PowerShell's .NET Framework doesn't throw when it does, and hands back what came, so
  # compare it with the length the hub promised.
  try {
    $buf = New-Object IO.MemoryStream
    $resp.GetResponseStream().CopyTo($buf)
    if ($resp.ContentLength -ge 0 -and $buf.Length -ne $resp.ContentLength) { throw 'the answer broke off' }
    $text = [Text.Encoding]::UTF8.GetString($buf.ToArray())
  } catch {
    Write-Log "heartbeat failed: couldn't read the answer from $ServerUrl"
    return $false
  } finally {
    $resp.Close()
  }
  $script:Status = $code
  if ($script:Status -ge 200 -and $script:Status -lt 300) { return $true }
  # Bield's errors look like {"error":"..."}, and may have the coding key after the message.
  $msg = $text
  if ($text -match '^\{"error":"(.*?)"(,"coding":\{[^}]*\})?\}$') { $msg = $Matches[1] }
  Write-Log "heartbeat failed with HTTP $($script:Status): $msg"
  $false
}

if ($Mode -eq 'print') {
  [Console]::Out.WriteLine((Get-Payload))
  exit 0
}

# Settings come from the environment, and the settings file, if there is one, wins, as in agent.sh.
# It's in the local AppData, not the roaming one, so the secret, which belongs to this machine,
# doesn't follow the account to other machines.
$Conf = $env:BIELD_AGENT_CONF
if (-not $Conf) { $Conf = [IO.Path]::Combine([Environment]::GetFolderPath('LocalApplicationData'), 'bield-agent', 'env') }
$Settings = @{ SERVER_URL = $env:SERVER_URL; SECRET = $env:SECRET; INTERVAL = $env:INTERVAL }
if (Test-Path -LiteralPath $Conf -PathType Leaf) {
  foreach ($line in Get-Content -LiteralPath $Conf) {
    if ($line -match '^\s*([A-Z_]+)=(.*)$' -and $Settings.ContainsKey($Matches[1])) {
      $Settings[$Matches[1]] = $Matches[2].Trim() -replace "^'(.*)'$", '$1' -replace '^"(.*)"$', '$1'
    }
  }
}
$ServerUrl = ([string]$Settings.SERVER_URL).TrimEnd('/')
$Secret = [string]$Settings.SECRET
if (-not $ServerUrl) {
  [Console]::Error.WriteLine("SERVER_URL is not set (expected in $Conf)")
  exit 1
}
if (-not $Secret) {
  [Console]::Error.WriteLine("SECRET is not set (expected in $Conf); enroll this machine again from the Agents page in Bield")
  exit 1
}
$Interval = 0
if (-not [int]::TryParse([string]$Settings.INTERVAL, [ref]$Interval) -or $Interval -lt 1) { $Interval = 15 }

# Windows PowerShell 5.1 only offers TLS 1.2 when asked.
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
[Net.ServicePointManager]::Expect100Continue = $false

if ($Mode -eq 'once') {
  if (Send-Heartbeat) {
    Write-Output "heartbeat sent to $ServerUrl"
    exit 0
  }
  exit 1
}

while ($true) {
  $delay = $Interval
  # A hub that refuses this agent, such as after an admin revoked it, won't change its mind in
  # 15 seconds, so ask every 5 minutes instead.
  if (-not (Send-Heartbeat) -and @(401, 403, 409) -contains $script:Status) { $delay = 300 }
  Start-Sleep -Seconds $delay
}
