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
// folders themselves instead: a link is deleted as a link, copying leaves it
// out with a warning, and a move to another drive, which is a copy and a
// delete, refuses a folder with one.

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

// sameDrive reports whether a and b, as Windows OpenSSH's SFTP server writes
// them, are on one drive. Renaming a folder to another drive fails there as
// if it weren't allowed.
func sameDrive(a, b string) bool {
	da, _, _ := strings.Cut(strings.TrimPrefix(a, "/"), "/")
	db, _, _ := strings.Cut(strings.TrimPrefix(b, "/"), "/")
	return strings.EqualFold(da, db)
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

// windowsLinks has IsLink, which says whether $i, a FileSystemInfo, is a
// symbolic link or a junction. The attribute alone doesn't say: OneDrive's
// files and folders have it too, and they aren't links.
const windowsLinks = `$RP=[IO.FileAttributes]::ReparsePoint
function IsLink($i){($i.Attributes -band $RP) -and ('SymbolicLink','Junction') -contains $i.LinkType}
`

// windowsWalk has the functions that the scripts which walk folders share.
//
// CopyTree copies $s, a FileSystemInfo, to the path $d. It leaves links out,
// or with $Strict, fails at one. Windows PowerShell can't tell what the
// junctions in a user's folder are, such as Application Data, since no one
// may list them, so a folder like that counts as a link.
//
// RemoveTree deletes what's at the path $p. Deleting a link to a folder as an
// empty folder deletes the link, and only a real folder says that it isn't
// empty, with the code -2147024751, so RemoveTree needs no IsLink, which can
// be wrong.
//
// Staged copies $s to a new name next to $d, and returns the name, and Place
// renames what's at $from to $to, with the file that was there put back if
// that fails, so a copy that fails leaves what was there before.
const windowsWalk = windowsLinks + `$RO=[IO.FileAttributes]::ReadOnly
$Strict=$false
function Skip($s){if($Strict){throw "Can't move $($s.FullName) to another drive, since it's a link. Nothing was moved"}
Warn "Left out $($s.FullName), a link"}
function CopyTree($s,$d){
if(IsLink $s){Skip $s;return}
if($s -isnot [IO.DirectoryInfo]){$null=$s.CopyTo($d,$false);return}
try{$items=@($s.EnumerateFileSystemInfos())}catch{if($s.Attributes -band $RP){Skip $s;return};throw}
$null=[IO.Directory]::CreateDirectory($d)
foreach($c in $items){CopyTree $c ([IO.Path]::Combine($d,$c.Name))}}
function RemoveTree($p){$i=Get-Item -LiteralPath $p -Force
if($i.Attributes -band $RO){$i.Attributes=$i.Attributes -bxor $RO}
if(-not $i.PSIsContainer){$i.Delete();return}
if($i.Attributes -band $RP){try{[IO.Directory]::Delete($i.FullName);return}catch{if($_.Exception.InnerException.HResult -ne -2147024751){throw}}}
foreach($c in $i.EnumerateFileSystemInfos()){RemoveTree $c.FullName}
$i.Delete()}
function Beside($p){[IO.Path]::Combine([IO.Path]::GetDirectoryName($p),'.bield-'+[Guid]::NewGuid().ToString('N'))}
function Staged($s,$d){$t=Beside $d
try{CopyTree $s $t}catch{if(Test-Path -LiteralPath $t){RemoveTree $t};throw}
$t}
function Place($from,$to,$replace){$old=$null
if($replace -and (Test-Path -LiteralPath $to)){$old=Beside $to;[IO.File]::Move($to,$old)}
try{if([IO.Directory]::Exists($from)){[IO.Directory]::Move($from,$to)}else{[IO.File]::Move($from,$to)}}
catch{if($old){[IO.File]::Move($old,$to)};throw}
if($old){RemoveTree $old}}
`

// windowsCopyScript copies $A[0] to $A[1], replacing the file that's there
// if $A[2] is "replace".
const windowsCopyScript = windowsWalk + `$s=Get-Item -LiteralPath $A[0] -Force
if(IsLink $s){throw "$($s.FullName) is a link, which Bield can't copy on Windows"}
$t=Staged $s $A[1]
try{Place $t $A[1] ($A[2] -eq 'replace')}catch{RemoveTree $t;throw}`

// windowsMoveScript moves $A[0] to $A[1], which may be on another drive,
// replacing the file that's there if $A[2] is "replace".
const windowsMoveScript = windowsWalk + `$s=Get-Item -LiteralPath $A[0] -Force
if([IO.Path]::GetPathRoot($s.FullName) -eq [IO.Path]::GetPathRoot($A[1])){Place $A[0] $A[1] ($A[2] -eq 'replace');exit 0}
` + windowsMoveAcross

// windowsMoveAcross is the part of windowsMoveScript that moves $s to
// another drive. It only deletes $A[0] once everything in it is at $A[1].
const windowsMoveAcross = `$Strict=$true
$t=Staged $s $A[1]
try{Place $t $A[1] ($A[2] -eq 'replace')}catch{RemoveTree $t;throw}
RemoveTree $A[0]`

// windowsDeleteScript deletes $A[0], and what's in it.
const windowsDeleteScript = windowsWalk + `RemoveTree $A[0]`

// windowsSearchScript is searchScript on Windows: it prints the paths of
// what's in the folder $A[0], $A[1] folders down at most, whose names are
// like the pattern $A[2], as SFTP writes them, each followed by a NUL. It
// doesn't go into links, or into folders it can't open.
const windowsSearchScript = windowsLinks + `$q=[Collections.Generic.Queue[object]]::new()
$q.Enqueue(@([IO.DirectoryInfo]::new($A[0]),1))
$max=[int]$A[1]
while($q.Count){$d,$n=$q.Dequeue()
try{$items=@($d.EnumerateFileSystemInfos())}catch{continue}
foreach($i in $items){
if($i.Name -like $A[2]){Say ('/'+$i.FullName.Replace('\','/')+[char]0)}
if($i -is [IO.DirectoryInfo] -and $n -lt $max -and -not (IsLink $i) -and $i.Name -ne '.git' -and $i.Name -ne 'node_modules'){$q.Enqueue(@($i,($n+1)))}}}`

// windowsArchiveScript is archiveScript on Windows, which writes a zip
// file instead, since Windows opens those itself: the files and folders
// named $A[1], $A[2] and so on, in the folder $A[0]. It goes on past files
// it can't read, and says which on stderr. It doesn't go into links.
//
// Windows PowerShell's ZipArchive asks its stream for its position, which
// standard output has none of, so Counted counts what goes through it.
const windowsArchiveScript = windowsLinks + `Add-Type -AssemblyName System.IO.Compression
class Counted:IO.Stream{[IO.Stream]$To;[long]$N=0
Counted([IO.Stream]$s){$this.To=$s}
[bool]get_CanRead(){return $false}
[bool]get_CanSeek(){return $false}
[bool]get_CanWrite(){return $true}
[long]get_Length(){return $this.N}
[long]get_Position(){return $this.N}
[void]set_Position([long]$p){throw [NotSupportedException]::new()}
[int]Read([byte[]]$b,[int]$i,[int]$n){throw [NotSupportedException]::new()}
[long]Seek([long]$i,[IO.SeekOrigin]$f){throw [NotSupportedException]::new()}
[void]SetLength([long]$n){throw [NotSupportedException]::new()}
[void]Write([byte[]]$b,[int]$i,[int]$n){$this.To.Write($b,$i,$n);$this.N+=$n}
[void]Flush(){$this.To.Flush()}}
$z=[IO.Compression.ZipArchive]::new([Counted]::new($O),[IO.Compression.ZipArchiveMode]::Create,$true)
function AddEntry($i,$name){
if(IsLink $i){Warn "Left out $($i.FullName), a link";return}
if($i -is [IO.DirectoryInfo]){$null=$z.CreateEntry($name+'/')
try{$items=@($i.EnumerateFileSystemInfos())}catch{Warn "Couldn't read $($i.FullName): $($_.Exception.Message)";return}
foreach($c in $items){AddEntry $c ($name+'/'+$c.Name)};return}
try{$f=$i.OpenRead()}catch{Warn "Couldn't read $($i.FullName): $($_.Exception.Message)";return}
try{$e=$z.CreateEntry($name);$e.LastWriteTime=$i.LastWriteTime;$w=$e.Open();$f.CopyTo($w);$w.Dispose()}finally{$f.Dispose()}}
foreach($n in $A[1..($A.Count-1)]){AddEntry (Get-Item -LiteralPath ([IO.Path]::Combine($A[0],$n)) -Force) $n}
$z.Dispose()`

// runWindows is run on Windows, with a PowerShell script. It returns what a
// script that worked warned of, a line each.
func (r *Remote) runWindows(ctx context.Context, timeout time.Duration, what, script string, args ...string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := r.mgr.ExecPowerShell(ctx, r.ID, script, args...)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errorf(http.StatusGatewayTimeout, "%s took too long", what)
		}
		return nil, err
	}
	said := strings.TrimSpace(string(res.Stderr))
	if res.Code != 0 {
		// A script warns first, and says why it stopped last.
		why := said[strings.LastIndexByte(said, '\n')+1:]
		if why == "" {
			why = fmt.Sprintf("%s failed (exit %d)", what, res.Code)
		}
		return nil, errorf(http.StatusBadRequest, "%s", why)
	}
	if said == "" {
		return nil, nil
	}
	return strings.Split(said, "\n"), nil
}

// replaceMode is the argument that has a script replace a file.
func replaceMode(replace bool) string {
	if replace {
		return "replace"
	}
	return ""
}

// copyWindows copies src to dst on Windows, replacing the file that's there
// if replace. It returns warnings about what it left out.
func (r *Remote) copyWindows(ctx context.Context, src, dst string, replace bool) ([]string, error) {
	args, err := windowsPaths(src, dst)
	if err != nil {
		return nil, err
	}
	return r.runWindows(ctx, copyTimeout, "Copy", windowsCopyScript, append(args, replaceMode(replace))...)
}

// moveWindows moves src to dst on Windows, replacing the file that's there
// if replace, for when SFTP's rename can't, as across drives.
func (r *Remote) moveWindows(ctx context.Context, src, dst string, replace bool) error {
	args, err := windowsPaths(src, dst)
	if err != nil {
		return err
	}
	_, err = r.runWindows(ctx, copyTimeout, "Move", windowsMoveScript, append(args, replaceMode(replace))...)
	return err
}

// deleteWindows deletes the folder p, and what's in it, on Windows.
func (r *Remote) deleteWindows(ctx context.Context, p string) error {
	args, err := windowsPaths(p)
	if err != nil {
		return err
	}
	_, err = r.runWindows(ctx, deleteTimeout, "Delete", windowsDeleteScript, args...)
	return err
}
