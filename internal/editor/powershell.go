package editor

// On Windows, code-server listens on a port of 127.0.0.1 instead of a
// socket, which Windows OpenSSH can't forward to. Any user of the machine
// can reach that port, and can take it once code-server stops, so each start
// comes with a new token and a new certificate (see newPass), and the scripts
// keep them in root, which only the user, administrators and Windows can
// open.

// windowsPrelude starts every script on Windows, as prelude does elsewhere.
// Everything is under root, in the local data of the account Bield logs in
// as. The file current names the version in use, since a link to a folder
// needs rights an account may not have. A process is ours if its program is
// under root, so nothing has to keep a PID. Zap deletes a folder as rd does:
// it doesn't follow links, and Delete and Remove-Item fail on files that are
// read-only or have long paths.
const windowsPrelude = `function Line([string]$s){Say ($s+[char]10)}
$base=[Environment]::GetFolderPath('LocalApplicationData')
if(-not $base){throw "Windows didn't say where the local data of the account Bield logs in as is."}
$root=[IO.Path]::Combine($base,'Bield','code-server')
$run="$root\run"
$address="$run\address"
$sys=[Environment]::SystemDirectory
function Current{
	if([IO.File]::Exists("$root\current")){
		$v=[IO.File]::ReadAllText("$root\current").Trim()
		if($v -and [IO.File]::Exists("$root\$v\lib\node.exe")){$v}
	}
}
function Ours{
	Get-Process|Where-Object{
		$p=$null
		try{$p=$_.Path}catch{}
		$p -and $p.StartsWith("$root\",[StringComparison]::OrdinalIgnoreCase)
	}
}
function Running{[IO.File]::Exists($address) -and @(Ours|Where-Object{$_.ProcessName -eq 'node'}).Count -gt 0}
function Zap([string]$p){
	for($i=0;$i -lt 20;$i++){
		if([IO.File]::Exists($p)){try{[IO.File]::Delete($p)}catch{}}
		elseif([IO.Directory]::Exists($p)){& "$sys\cmd.exe" /d /s /c "rd /s /q ""\\?\$p"" 2>nul"}
		else{return}
		if($i){Start-Sleep -Milliseconds 500}
	}
	if([IO.File]::Exists($p) -or [IO.Directory]::Exists($p)){throw "Couldn't delete $p. A program may have a file in it open."}
}
function StopEditor{
	for($i=0;$i -lt 50;$i++){
		$left=@(Ours)
		if(-not $left.Count){break}
		$left|Stop-Process -Force -ErrorAction SilentlyContinue
		Start-Sleep -Milliseconds 200
	}
	if($left.Count){throw "code-server didn't stop."}
	Zap $run
}
function Config{
	$null=[IO.Directory]::CreateDirectory($root)
	if(-not [IO.File]::Exists("$root\config.yaml")){
		[IO.File]::WriteAllText("$root\config.yaml",("auth: password","cert: false","" -join [char]10))
	}
}
`

// windowsStatusScript is statusScript on Windows. While code-server runs, it
// also says where it listens, and the token and certificate it was started
// with.
const windowsStatusScript = windowsPrelude + `Line "system=Windows"
$arch=$env:PROCESSOR_ARCHITEW6432
if(-not $arch){$arch=$env:PROCESSOR_ARCHITECTURE}
Line "machine=$arch"
Line "home=/$($env:USERPROFILE.Replace('\','/'))"
$v=Current
if($v){Line "version=$v"}
if(Running){
	Say ([IO.File]::ReadAllText($address))
	Line "running=1"
}
Line "free=$([Math]::Floor([IO.DriveInfo]::new([IO.Path]::GetPathRoot($root)).AvailableFreeSpace/1024))"
`

// windowsInstallScript is installScript on Windows, with the same arguments.
// Windows has curl and tar since Windows 10 1803 and Windows Server 2019.
// The tarball's own folder is left out, which keeps paths under Windows's
// limit of 260 characters.
const windowsInstallScript = windowsPrelude + `$version,$url,$sum,$null=$A
foreach($tool in 'curl.exe','tar.exe'){
	if(-not [IO.File]::Exists("$sys\$tool")){throw "This machine has no $tool, which Windows has since Windows 10 1803 and Windows Server 2019."}
}
$null=[IO.Directory]::CreateDirectory($root)
$sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
& "$sys\icacls.exe" $root /inheritance:r /grant:r "*${sid}:(OI)(CI)F" '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' /q
if($LASTEXITCODE){throw "Couldn't keep other users out of $root."}
StopEditor
$tmp="$root\.install"
Zap $tmp
try{
	$null=[IO.Directory]::CreateDirectory("$tmp\new")
	Line "Downloading $url"
	& "$sys\curl.exe" -fsSL --retry 2 -o "$tmp\code-server.tar.gz" $url
	if($LASTEXITCODE){throw "This machine couldn't download code-server from GitHub."}
	$f=[IO.File]::OpenRead("$tmp\code-server.tar.gz")
	try{$got=[BitConverter]::ToString([Security.Cryptography.SHA256CryptoServiceProvider]::new().ComputeHash($f)).Replace('-','').ToLowerInvariant()}finally{$f.Dispose()}
	if($got -ne $sum){throw "The download's SHA-256 is $got, not $sum as Bield expects, so Bield didn't install it."}
	Line "Checked the SHA-256, unpacking"
	& "$sys\tar.exe" -xzf "$tmp\code-server.tar.gz" -C "$tmp\new" --strip-components 1
	if($LASTEXITCODE){throw "Couldn't unpack the download."}
	Config
	$said=& "$tmp\new\lib\node.exe" "$tmp\new" --config "$root\config.yaml" --version
	if($LASTEXITCODE){throw "code-server doesn't run on this machine: $said"}
	Zap "$root\$version"
	for($i=0;;$i++){
		# Antivirus can have a new file open for a moment.
		try{[IO.Directory]::Move("$tmp\new","$root\$version");break}catch{if($i -ge 30){throw}}
		Start-Sleep -Milliseconds 500
	}
}finally{
	Zap $tmp
}
[IO.File]::WriteAllText("$root\current",$version)
foreach($old in [IO.Directory]::GetDirectories($root)){
	$name=[IO.Path]::GetFileName($old)
	if($name -match '^\d' -and $name -ne $version){Zap $old}
}
Line "Installed code-server $version"
`

// windowsRelay is a script Node loads before code-server on Windows.
//
// code-server can't hand a TLS connection to the process that runs
// extensions, so it relays a WebSocket through a Unix socket, at a path
// Windows can't listen on, and the WebSocket never opens. This has it use a
// port of 127.0.0.1 instead. A named pipe wouldn't do, as Node can't hand one
// to another process on Windows. code-server sends a random ID over each
// connection it makes there, and ignores those without it.
//
// Only code-server's inner process relays, and the processes that one starts
// don't need this script, so it takes itself out of their arguments.
const windowsRelay = `if (process.env.CODE_SERVER_PARENT_PID) {
	process.execArgv.length = 0;
	const net = require("net");
	const { SocketProxyProvider } = require(require("path").join(process.argv[1], "..", "socket"));
	SocketProxyProvider.prototype.startProxyServer = function () {
		return (this._proxyServer ??= new Promise((resolve, reject) => {
			const server = net.createServer({ noDelay: true }, (connection) => {
				connection.on("error", () => connection.destroy());
				this.onProxyConnect.emit(connection);
			});
			server.once("error", reject);
			server.listen(0, "127.0.0.1", () => {
				this.proxyPipe = { host: "127.0.0.1", port: server.address().port, noDelay: true };
				resolve(server);
			});
		}));
	};
}`

// windowsStartScript is startScript on Windows. $A[0] is the idle timeout in
// seconds, $A[1] the token, $A[2] the certificate and $A[3] its key, in PEM,
// and $A[4] the certificate's hash. It answers what the address file says:
// where code-server listens, the token and the hash, of the editor that runs
// already if one does.
//
// code-server takes the token as HASHED_PASSWORD, which it expects in its
// session cookie, and drops from its environment. It would listen where PORT
// and CODE_SERVER_HOST say, whatever its flags are, so those go. Port 0 has
// Windows pick a free one, which code-server writes in its log. The key is
// only on the disk until code-server has read it.
//
// sshd has every process of a session in a job, which ends them all with the
// session, but lets a process leave it. Start-Process can't ask for that, so
// this calls CreateProcess, with CREATE_BREAKAWAY_FROM_JOB and
// CREATE_NO_WINDOW. It hands down no handles: one to the script's output
// would keep the SSH session open for as long as code-server runs.
//
//nolint:dupword // CreateProcess takes two empty pointers in a row.
const windowsStartScript = windowsPrelude + `Add-Type -Namespace Bield -Name Native -MemberDefinition @'
[StructLayout(LayoutKind.Sequential)] public struct StartupInfo {
	public int Size; public IntPtr Reserved, Desktop, Title; public int X, Y, Width, Height, Columns, Rows, Fill, Flags;
	public short Show, Reserved2Size; public IntPtr Reserved2, Stdin, Stdout, Stderr;
}
[StructLayout(LayoutKind.Sequential)] public struct ProcessInfo { public IntPtr Process, Thread; public int ProcessId, ThreadId; }
[DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)] static extern bool CreateProcess(
	string program, System.Text.StringBuilder command, IntPtr processAttributes, IntPtr threadAttributes, bool inherit,
	uint flags, IntPtr environment, string directory, ref StartupInfo startup, out ProcessInfo info);
public static int Start(string program, string command, string directory) {
	StartupInfo startup = new StartupInfo();
	startup.Size = Marshal.SizeOf(typeof(StartupInfo));
	ProcessInfo info;
	if (!CreateProcess(program, new System.Text.StringBuilder(command), IntPtr.Zero, IntPtr.Zero, false,
		0x01000000 | 0x08000000, IntPtr.Zero, directory, ref startup, out info)) {
		throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error());
	}
	return info.ProcessId;
}
'@
$idle,$token,$cert,$key,$hash=$A
$v=Current
if(-not $v){Line "code-server isn't installed on this machine.";exit 3}
if(Running){Say ([IO.File]::ReadAllText($address));exit 0}
StopEditor
foreach($d in $run,"$root\data","$root\extensions"){$null=[IO.Directory]::CreateDirectory($d)}
Config
[IO.File]::WriteAllText("$run\cert.pem",$cert)
[IO.File]::WriteAllText("$run\key.pem",$key)
[IO.File]::WriteAllText("$run\relay.js",@'
` + windowsRelay + `
'@)
foreach($n in 'PORT','CODE_SERVER_HOST','PASSWORD'){[Environment]::SetEnvironmentVariable($n,$null)}
$env:HASHED_PASSWORD=$token
$flags='--bind-addr 127.0.0.1:0 --auth password --disable-telemetry --disable-update-check --disable-proxy --disable-getting-started-override'
$command="""$root\$v\lib\node.exe"" -r ""$run\relay.js"" ""$root\$v"" --config ""$root\config.yaml"" $flags --idle-timeout-seconds $idle"+
	" ""--cert=$run\cert.pem"" ""--cert-key=$run\key.pem"" --session-socket \\.\pipe\bield-code-server-$($hash.Substring(0,16))"+
	" --user-data-dir ""$root\data"" --extensions-dir ""$root\extensions"" >""$run\log"" 2>&1 <nul"
$started=[Bield.Native]::Start("$sys\cmd.exe","cmd.exe /d /s /c ""$command""",$env:USERPROFILE)
$env:HASHED_PASSWORD=$null
function Log{
	if(-not [IO.File]::Exists("$run\log")){return ''}
	$f=[IO.File]::Open("$run\log",'Open','Read','ReadWrite,Delete')
	try{[IO.StreamReader]::new($f).ReadToEnd()}finally{$f.Dispose()}
}
function Fail([string]$why){
	$said=Log
	try{StopEditor}catch{}
	throw ($why+[char]10+$said.Substring([Math]::Max(0,$said.Length-4096)))
}
for($i=0;;$i++){
	if((Log) -match 'server listening on https://127\.0\.0\.1:(\d+)'){$port=$Matches[1];break}
	if(-not (Get-Process -Id $started -ErrorAction SilentlyContinue)){Fail 'code-server stopped as it started:'}
	if($i -ge 225){Fail "code-server didn't start in 45 seconds:"}
	Start-Sleep -Milliseconds 200
}
[IO.File]::Delete("$run\key.pem")
$said="addr=127.0.0.1:$port","token=$token","cert=$hash","" -join [char]10
[IO.File]::WriteAllText("$address.new",$said)
[IO.File]::Move("$address.new",$address)
Say $said
`

// windowsStopScript is stopScript on Windows.
const windowsStopScript = windowsPrelude + `StopEditor
Line "Stopped"
`

// windowsRemoveScript is removeScript on Windows. code-server's heartbeat
// and logs are in code-server\Data in the account's local data there.
const windowsRemoveScript = windowsPrelude + `StopEditor
if($A[0] -eq 'keep'){
	if([IO.Directory]::Exists($root)){
		foreach($old in [IO.Directory]::GetDirectories($root)){if([IO.Path]::GetFileName($old) -match '^(\d|\.install$)'){Zap $old}}
	}
	Zap "$root\current"
	Zap "$root\config.yaml"
	Line "Removed code-server, and kept its settings and extensions in $root"
	exit 0
}
Zap $root
function Children([string]$d){if([IO.Directory]::Exists($d)){[IO.Directory]::GetFileSystemEntries($d)|ForEach-Object{[IO.Path]::GetFileName($_)}}}
$bield=[IO.Path]::GetDirectoryName($root)
if(-not @(Children $bield).Count){Zap $bield}
$cs="$base\code-server"
$logs='code-server-stdout.log','code-server-stderr.log'
if(-not @(Children $cs|Where-Object{$_ -ne 'Data'}).Count -and
	-not @(Children "$cs\Data"|Where-Object{$_ -notin 'heartbeat','coder-logs'}).Count -and
	-not @(Children "$cs\Data\coder-logs"|Where-Object{$_ -notin $logs}).Count){Zap $cs}
Line "Removed code-server, its settings and its extensions"
`
