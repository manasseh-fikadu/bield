package files

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/internal/ssh"
)

// On Windows, the SFTP server writes paths as /C:/Users/alice, so the file
// manager works with those, and turns them into Windows's own only for the
// PowerShell scripts that do what SFTP can't: copy, move to another drive,
// delete a folder, search and archive.
//
// Windows PowerShell 5.1's Remove-Item -Recurse and Copy-Item -Recurse
// follow junctions and symbolic links to folders, so deleting a folder with
// a link in it would delete what the link points to. The scripts walk
// folders themselves instead: a link is deleted as a link, and copying skips
// it with a warning.

// windowsProtected are the folders of a Windows machine that deleting or
// moving would take it down with, lowercased, under each drive's letter.
var windowsProtected = map[string]bool{
	"": true, "/windows": true, "/program files": true, "/program files (x86)": true, "/programdata": true,
	"/users": true, "/users/default": true, "/users/public": true, "/recovery": true, "/system volume information": true,
	"/$recycle.bin": true, "/boot": true, "/efi": true,
}

// isWindowsProtected reports whether p, as Windows OpenSSH's SFTP server
// writes it, is a drive or one of windowsProtected on one.
func isWindowsProtected(p string) bool {
	if len(p) < 3 || p[0] != '/' || p[2] != ':' {
		return false
	}
	return windowsProtected[strings.TrimSuffix(strings.ToLower(p[3:]), "/")]
}

// windowsGuard is guard on Windows, whose paths don't care about case.
func (r *Remote) windowsGuard(p, resolved, verb string) error {
	home := strings.ToLower(r.sftp.Home)
	lp, lr := strings.ToLower(p), strings.ToLower(resolved)
	if isWindowsProtected(lp) || isWindowsProtected(lr) || lr == home || strings.HasPrefix(home, lr+"/") {
		return errorf(http.StatusBadRequest, "Refusing to %s %s: the system depends on it", verb, resolved)
	}
	return nil
}

// windowsPaths turns paths from SFTP into Windows's own, for a script.
func windowsPaths(paths ...string) ([]string, error) {
	out := make([]string, len(paths))
	for i, p := range paths {
		w, ok := ssh.WindowsPath(p)
		if !ok {
			return nil, errorf(http.StatusBadRequest, "%s isn't on a drive", p)
		}
		out[i] = w
	}
	return out, nil
}

// windowsWalk has the functions that the scripts which walk folders share:
// CopyTree copies $s, a FileSystemInfo, to the path $d, and RemoveTree
// deletes what's at the path $p. Names such as Copy would lose to
// PowerShell's aliases of the same name.
const windowsWalk = `$RP=[IO.FileAttributes]::ReparsePoint
$RO=[IO.FileAttributes]::ReadOnly
function CopyTree($s,$d){
if($s.Attributes -band $RP){Warn "Skipped $($s.FullName), a link";return}
if($s -is [IO.DirectoryInfo]){$null=[IO.Directory]::CreateDirectory($d)
foreach($c in $s.EnumerateFileSystemInfos()){CopyTree $c ([IO.Path]::Combine($d,$c.Name))}}
else{$null=$s.CopyTo($d,$false)}}
function RemoveTree($p){$i=Get-Item -LiteralPath $p -Force
if($i.Attributes -band $RO){$i.Attributes=$i.Attributes -bxor $RO}
if($i.Attributes -band $RP){if($i.PSIsContainer){[IO.Directory]::Delete($i.FullName)}else{$i.Delete()};return}
if($i.PSIsContainer){foreach($c in $i.EnumerateFileSystemInfos()){RemoveTree $c.FullName};$i.Delete()}else{$i.Delete()}}
`

// windowsCopyScript copies $A[0] to $A[1].
const windowsCopyScript = windowsWalk + `CopyTree (Get-Item -LiteralPath $A[0] -Force) $A[1]`

// windowsMoveScript moves $A[0] to $A[1], which may be on another drive,
// replacing what's at $A[1] if $A[2] is "replace".
const windowsMoveScript = windowsWalk + `if($A[2] -eq 'replace' -and (Test-Path -LiteralPath $A[1])){RemoveTree $A[1]}
$s=Get-Item -LiteralPath $A[0] -Force
if([IO.Path]::GetPathRoot($s.FullName) -eq [IO.Path]::GetPathRoot($A[1])){Move-Item -LiteralPath $A[0] -Destination $A[1];exit 0}
CopyTree $s $A[1]
RemoveTree $A[0]`

// windowsDeleteScript deletes $A[0], and what's in it.
const windowsDeleteScript = windowsWalk + `RemoveTree $A[0]`

// windowsSearchScript is searchScript on Windows: it prints the paths of
// what's in the folder $A[0], $A[1] folders down at most, whose names are
// like the pattern $A[2], as SFTP writes them, each followed by a NUL. It
// doesn't go into links, or into folders it can't open.
const windowsSearchScript = `$q=[Collections.Generic.Queue[object]]::new()
$q.Enqueue(@([IO.DirectoryInfo]::new($A[0]),1))
$max=[int]$A[1]
while($q.Count){$d,$n=$q.Dequeue()
try{$items=@($d.EnumerateFileSystemInfos())}catch{continue}
foreach($i in $items){
if($i.Name -like $A[2]){Say ('/'+$i.FullName.Replace('\','/')+[char]0)}
if($i -is [IO.DirectoryInfo] -and $n -lt $max -and -not ($i.Attributes -band [IO.FileAttributes]::ReparsePoint) -and $i.Name -ne '.git' -and $i.Name -ne 'node_modules'){$q.Enqueue(@($i,($n+1)))}}}`

// windowsArchiveScript is archiveScript on Windows, which writes a zip
// file instead, since Windows opens those itself: the files and folders
// named $A[1], $A[2] and so on, in the folder $A[0]. It goes on past files
// it can't read, and says which on stderr. It doesn't go into links.
const windowsArchiveScript = `Add-Type -AssemblyName System.IO.Compression
$z=[IO.Compression.ZipArchive]::new($O,[IO.Compression.ZipArchiveMode]::Create,$true)
function AddEntry($i,$name){
if($i.Attributes -band [IO.FileAttributes]::ReparsePoint){Warn "Skipped $($i.FullName), a link";return}
if($i -is [IO.DirectoryInfo]){$null=$z.CreateEntry($name+'/')
try{$items=@($i.EnumerateFileSystemInfos())}catch{Warn "Couldn't read $($i.FullName): $($_.Exception.Message)";return}
foreach($c in $items){AddEntry $c ($name+'/'+$c.Name)};return}
try{$f=$i.OpenRead()}catch{Warn "Couldn't read $($i.FullName): $($_.Exception.Message)";return}
try{$e=$z.CreateEntry($name);$e.LastWriteTime=$i.LastWriteTime;$w=$e.Open();$f.CopyTo($w);$w.Dispose()}finally{$f.Dispose()}}
foreach($n in $A[1..($A.Count-1)]){AddEntry (Get-Item -LiteralPath ([IO.Path]::Combine($A[0],$n)) -Force) $n}
$z.Dispose()`

// runWindows is run on Windows, with a PowerShell script.
func (r *Remote) runWindows(ctx context.Context, timeout time.Duration, what, script string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := r.mgr.ExecPowerShell(ctx, r.ID, script, args...)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errorf(http.StatusGatewayTimeout, "%s took too long", what)
		}
		return err
	}
	if res.Code != 0 {
		first, _, _ := strings.Cut(strings.TrimSpace(string(res.Stderr)), "\n")
		if first == "" {
			first = fmt.Sprintf("%s failed (exit %d)", what, res.Code)
		}
		return errorf(http.StatusBadRequest, "%s", first)
	}
	return nil
}

// copyWindows copies src to dst on Windows.
func (r *Remote) copyWindows(ctx context.Context, src, dst string) error {
	args, err := windowsPaths(src, dst)
	if err != nil {
		return err
	}
	return r.runWindows(ctx, copyTimeout, "Copy", windowsCopyScript, args...)
}

// moveWindows moves src to dst on Windows, replacing what's there if
// replace, for when SFTP's rename can't, as across drives.
func (r *Remote) moveWindows(ctx context.Context, src, dst string, replace bool) error {
	args, err := windowsPaths(src, dst)
	if err != nil {
		return err
	}
	mode := ""
	if replace {
		mode = "replace"
	}
	return r.runWindows(ctx, copyTimeout, "Move", windowsMoveScript, append(args, mode)...)
}

// deleteWindows deletes the folder p, and what's in it, on Windows.
func (r *Remote) deleteWindows(ctx context.Context, p string) error {
	args, err := windowsPaths(p)
	if err != nil {
		return err
	}
	return r.runWindows(ctx, deleteTimeout, "Delete", windowsDeleteScript, args...)
}
