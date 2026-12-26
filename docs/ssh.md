# SSH access, terminals and files

Bield opens a shell, moves files and reads Docker on a machine by logging in to it over SSH. Nothing is installed on the machine for this, and only admins can use it. This page covers setting that access up, what Bield does with it, and what to watch for.

A machine has SSH access when the **Status** row of the **SSH access** card on its page says **Connected**. Without it, [the agent](agent.md) still reports metrics, but **Terminal**, **Files** and the other machines' **Docker** pages have nothing to log in with.

## Two ways to log in

| | Bield's key | Tailscale SSH |
| --- | --- | --- |
| How it works | Bield logs in with an SSH key of its own, which you authorize on the machine | Tailscale's own SSH server on the machine lets Bield in, as your tailnet policy says |
| Needs on the machine | `sshd`, and a line in the user's `authorized_keys` | `tailscale set --ssh`, and a rule in the tailnet policy |
| Port | The one you give, 22 by default | 22 |

Bield's key is an Ed25519 key that Bield makes the first time it needs one, in `ssh/id_ed25519` in the [data directory](configuration.md#the-data-directory). It has the comment `bield@<node name>`.

### Setting up Bield's key

Open the machine's page and find the **SSH access** card. It shows a command to run on that machine, as the user Bield should log in as. It adds one line to that user's `~/.ssh/authorized_keys`, if it isn't there already, and fixes the modes of `~/.ssh` and the file. The line looks like this:

```text
from="100.101.0.5,fd7a:115c:a1e0::5",no-agent-forwarding,no-X11-forwarding ssh-ed25519 AAAA... bield@bield
```

The key only works from Bield's own tailnet addresses, so a stolen copy of the key is no use from another machine. For the machine Bield runs on, the line also lists the loopback addresses. Agent and X11 forwarding are off for it. Port forwarding is left on, because Bield reaches the Docker socket through it.

Then tell Bield which user that was, and press **Connect**. The port is 22 unless you change it. On a Mac, turn on **Remote Login** first, under System Settings, General, Sharing.

Bield then checks the login and shows its state, the login it uses, the host key, and whether the machine has tmux and Docker. It checks a new machine at once, a failing one every 5 minutes, and a working one every hour. **Remove access** in the card's menu forgets the machine. It doesn't remove the line from `authorized_keys`. Delete the line that ends in `bield@...` yourself.

### Windows

Bield logs in to Windows 10, Windows 11 and Windows Server through Windows's own OpenSSH Server, with its key. Tailscale SSH doesn't run on Windows. The card shows the steps, all in PowerShell:

1. Turn on OpenSSH Server, in PowerShell run as an administrator. It's an optional feature that's off by default. Installing it also opens port 22 in Windows Firewall.

   ```powershell
   Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0; Set-Service sshd -StartupType Automatic; Start-Service sshd
   ```

2. Add Bield's key. Windows OpenSSH ignores the `~/.ssh/authorized_keys` of an account in the Administrators group, and reads `C:\ProgramData\ssh\administrators_authorized_keys` for all of them instead, but only if Administrators and SYSTEM are the only ones that can change it. So the card has two commands: one that adds the key to that file and sets its permissions, run in PowerShell as an administrator, for an administrator's account, and one that adds it to `~/.ssh/authorized_keys`, run as the account itself, for any other.

   Windows Server 2025 only lets administrators and members of its OpenSSH Users group log in over SSH. For an account that isn't an administrator, add it to the group, in PowerShell run as an administrator:

   ```powershell
   Add-LocalGroupMember -SID S-1-5-32-585 -Member alice
   ```

3. Tell Bield the account's name, such as `alice`, or `CORP\alice` for a domain account.

Whatever the account's default shell is, `cmd.exe` or PowerShell, Bield runs its commands in Windows PowerShell 5.1, which every Windows 10 and 11 has. It sends each script on standard input, so `cmd.exe`'s limit of 8191 characters for a command doesn't cut it short.

On Windows you get [Terminal](#terminal), [Files](#files) and [VS Code](vscode.md#on-a-windows-machine). A terminal is the account's default shell, or PowerShell when it opens in a folder. Windows has no tmux, so a terminal ends with its tab. The rest needs sh, or a socket SSH can't forward: Windows has no **Stopping what runs** here, its **Disks** come from its agent and can't be opened, and Docker Desktop's socket is a named pipe that Windows OpenSSH won't forward. **Install over SSH** installs the [agent](agent.md#installing-it-on-windows) on Windows when Bield logs in as an administrator. A Windows desktop through Remote Desktop doesn't need SSH at all, but one through TightVNC, on Windows Home, does: see [Desktops in the browser](desktop.md#windows).

If Bield can't connect, check that the `OpenSSH-Server-In-TCP` rule in Windows Firewall allows the network profile Windows gave the Tailscale adapter.

The terminal, files and VS Code on Windows have been tested on Windows Server 2022 and 2025, in CI, but not yet on Windows 10 or 11 (see [Tried, and not tried](#tried-and-not-tried)). If something doesn't work there, [open an issue](https://github.com/manasseh-fikadu/bield/issues/new) with the Windows version and edition (`winver` shows both, such as Windows 11 Pro 24H2), Bield's version (`bield version`), what you did, step by step, and the message Bield or Windows showed. Leave out passwords, keys and tokens.

### The machine Bield runs on

Bield reaches its own machine on `127.0.0.1`, and falls back to the machine's tailnet address if sshd only listens there. The card offers **Authorize Bield as `<user>`**, which adds the key to the `authorized_keys` of the user Bield runs as, with one click.

- **Install script:** Bield runs as `bield`, an account with no login shell, and sshd doesn't run commands for such an account. The card says so instead of offering the button, and Bield refuses to authorize an account whose shell is `nologin` or `false`. Run the command the card shows as your own user, and enter that user.

If Bield logs in to any machine as an account like that, its check fails with what the shell said, such as `This account is currently not available.`, and so does opening its files. Give the account a shell, or set up access as another user.
- **Docker:** inside a container, `127.0.0.1` is the container itself, which has no SSH server, so the loopback login doesn't reach the host. If the host is on the tailnet, set it up as an ordinary machine.

### Tailscale SSH

If a machine runs [Tailscale SSH](https://tailscale.com/kb/1193/tailscale-ssh) (`sudo tailscale set --ssh`), the card says so and only asks for the user. Bield never uses its key there. Bield tries it, and the tailnet policy decides. If the policy says no, the card says why and shows a rule to add under `ssh` in the policy file:

| Why | What it means |
| --- | --- |
| The rule needs a check | The policy's `check` action wants someone to confirm in a browser, which Bield can't do. Use an `accept` rule for Bield. |
| The policy doesn't let Bield's node in | Bield's node, or its tag, isn't a source in any `ssh` rule for that machine. |
| The policy doesn't let that user in | Or the machine has no account for it. |

The rule it shows is a starting point. A tagged device can't be the source of a `check` rule, and a rule can't name an untagged machine that belongs to another user, so the card sometimes leaves a placeholder such as `tag:servers`. On Headscale, the user is written `alice@`, as its policy wants ([Bield and Headscale](headscale.md#tailscale-ssh)). Press **Check** on the machine once the policy is saved.

Tailscale SSH answers on port 22 of the node's tailnet address, so a machine whose own sshd listens somewhere else can only be reached with Bield's key.

### Host keys

The first time Bield connects to a machine, it pins the machine's host key and writes the fingerprint in the [activity log](pages.md#activity). If the key changes later, Bield refuses to log in, because that can mean someone is posing as the machine. The card shows the pinned key and the offered one. After a reinstall, press **Trust the new key**. **Forget the host key** in the menu pins whatever the machine offers next, which is only safe if you trust the network right now.

## Terminal

**Terminal** is a shell in the browser, in tabs. Pick a machine at the top, press **New**, and choose a **tmux session** or a **Shell that ends with its tab**. The **Terminal** button on a machine's page does it for you: it opens a tab at once.

If the machine has tmux, a tmux tab is a session called `web-1`, `web-2` and so on. Closing the tab leaves the session running, and what's in it too, so a build keeps going. Bield saves tmux tabs in the browser, so a reload brings them back. The **Terminal** button on a machine's page attaches to the newest `web-` session that no one is using, or starts a new one. **Sessions** lists every tmux session on the machine, so you can attach to one in a tab or end it. A plain shell, which is all a machine without tmux has, ends with its connection, and its tab doesn't come back after a reload.

The terminal shows what the shell sends, and Bield never records what you type. The [activity log](pages.md#activity) says that a terminal was opened, by whom, and on which machine.

**Open a terminal here** in the file manager starts a terminal in the folder you're looking at.

## Files

**Files** is a file manager for a machine's disk, over SFTP as the SSH user. The machine's own permissions are the limit, so a user that can't read a folder can't read it here either.

- Browse with a path bar, bookmarks, search in a folder and sorting. Hidden files can be shown.
- Open a file to preview it: text and code with syntax colors, Markdown, images, video, audio, PDFs, Word documents and spreadsheets.
- Edit text files in the browser. If the file changed on the machine since you opened it, Bield refuses the save and tells you, instead of overwriting it.
- Upload files or a folder, by dragging or from the menu. Uploads can be up to 10 GiB a file, they're written to a hidden temporary file, and the name changes when the upload is complete.
- Download a file, or a selection as a `.tar.gz`, or a `.zip` on Windows.
- Rename, duplicate, copy, move, delete and make folders or empty files. System folders, the home folder and the ones above it can't be deleted or moved.
- On Windows, paths look like `/C:/Users/alice`, as Windows OpenSSH writes them. Copying and deleting a folder walk it without following links, so deleting a folder never deletes what a link or junction in it points to, and copying leaves links out and says which. Moving a folder to another drive is a copy and then a delete, so Bield refuses it if the folder has a link in it, and nothing is moved.
- Keyboard: arrows, `Enter`, `Space`, `Backspace` for up a folder, `/` to search, `F2` to rename, `Delete`. Press `?` for the list.

Remote images in Markdown files don't load, since Bield's [content security policy](../SECURITY.md#in-the-browser) allows images from Bield only. The activity log has one line when files are uploaded, edited, moved, copied, renamed, deleted or archived, and one when a file's content is read.

## Docker on other machines

The Docker page reaches another machine's Docker through the same SSH login, by forwarding its Docker socket. Nothing needs to listen on a port, and you don't have to turn on Docker's TCP API. Bield finds the system socket, a rootless one and Docker Desktop's. The SSH user has to be able to use the socket. For the system Docker, that means being in the `docker` group, which is as good as root on the machine. If Bield finds a socket it can't use, the **Docker** row of the **SSH access** card says why.

Tailscale SSH doesn't forward the system socket, even for root: it only forwards sockets in the user's home, `/tmp` and `/run/user`. There, Bield runs `docker system dial-stdio` on the machine instead, so the machine needs the `docker` command, version 18.09 or later. See [the Docker section of SECURITY.md](../SECURITY.md#files-docker-and-what-bield-reaches-out-to).

## Disks

A machine's page lists its **Disks**: each file system with how full it is, its free space and how many of its inodes are used, from `df` over SSH. It leaves out tmpfs, overlay, squashfs and the other file systems that hold no disk's files, and lists a disk mounted in several places once. Viewers see the list too, as they see Docker's overview. Without SSH access, the list has [the disks the machine reports](agent.md#which-disks), without their inodes or folders.

An admin can open a file system to see which folders fill it. Bield runs `du -x -d 1` on the folder, so it sizes one level at a time and stays on that file system, and you click down from the mount point to the folder that grew. Each folder links to [Files](#files). On the file system that holds Docker's data, Docker's own share shows too, with how much of its images and build cache isn't in use.

`du` reads every folder under the one it sizes, which takes a while on a big disk. Bield stops it after 55 seconds and shows the folders it finished, keeps each scan for five minutes, and starts one `du` when two people ask for the same folder at once. **Scan again** starts a new one. A user that isn't root can't read some folders, so Bield runs `du` with `sudo -n` when the user can use sudo without a password, and otherwise says how many folders it couldn't read, which count as empty.

`bield disk <device>` and `bield disk usage <device> [path]` do the same [from the command line](cli.md).

## Stopping what runs

The **Running now** list on a machine's page and the full list behind it have a menu on each row, for admins, to stop what's using the machine:

- **Containers**: Stop and Restart, the same as on the Docker page. These go through Docker, so they work wherever the Docker page does.
- **Services**: Stop and Restart run `systemctl stop` or `systemctl restart` over SSH. A system service needs root, so when the SSH user isn't root Bield runs it with `sudo -n`, and if sudo wants a password Bield says so instead of waiting for one: log in as root, or let the user run `systemctl` with sudo without a password. A user service runs `systemctl --user` as that user: directly if it's the SSH user, and otherwise as root with `--machine user@`, which needs systemd 248 or later.
- **Processes**: Stop sends SIGTERM. Force stop sends SIGKILL. The menu offers it once Stop has been sent, for a process that ignores SIGTERM, and it asks again first. Bield only signals a process it saw in the machine's latest sample, and first checks that the PID still has the name it had and was already running then, so a PID that was given to another process since isn't signalled. A process of another user takes root or `sudo -n`, as for services.

Bield runs as a user of its own with no capabilities, so this goes over SSH even on the machine Bield runs on, as [Terminal and Files](#the-machine-bield-runs-on) do. On a machine without SSH access, the actions show disabled, with a link to set it up.

Bield refuses to stop or restart itself, `tailscaled`, `netbird`, `sshd` and a container that runs Bield, Tailscale or NetBird unless you confirm that too, since any of them can cut Bield off from the machine. For a process, it goes by the name the machine gives it when you stop it, not only the one the agent reported. It never stops PID 1. Everything it does is in the activity log, with the machine, what it stopped and who did it. `bield services stop`, `bield services restart` and `bield processes stop` do the same [from the command line](cli.md), with `--allow-protected` for the second yes.

## VS Code

With SSH access, Bield can also install code-server on the machine and open it as VS Code in your browser, on a port of its own. See [VS Code in the browser](vscode.md).

## Install an agent over SSH

If a machine has SSH access, the dialog for adding its agent can run the install for you instead of showing you a command to paste. See [The agent](agent.md#installing-it).

## Good practice

- Use a user that has only what you want admins to have. Whatever that user can do, every admin can do from Bield.
- Don't hand out SSH to your tailnet just because Bield has it. The `from=` option makes the key useless anywhere but Bield.
- Back up the data directory, since `ssh/id_ed25519` is in it. Without the key, you set access up again.

## Quantum computers

Someone who records an SSH connection today could decrypt it once they have a large enough quantum computer. Bield asks for a key exchange that prevents that, `mlkem768x25519-sha256`, on every connection, and sshd has it since OpenSSH 9.9. With an older sshd, Bield uses the best key exchange both have, which doesn't prevent it. Update OpenSSH on those machines. To see whether a machine's sshd has it, run `sudo sshd -T | grep -i kexalgorithms` there.

Bield's own key is still Ed25519. A quantum computer could forge a login with it, but only once one exists, so nothing recorded today is at risk from it. The post-quantum replacement, `ssh-mldsa44-ed25519`, only works with OpenSSH 10.6 or later, which most systems don't have yet.

## Tried, and not tried

Tried: Bield's key against OpenSSH on Linux, tmux, the Docker socket through the SSH forward, and a Tailscale SSH policy that holds the login for a `check`, on a real tailnet.

Docker over Tailscale SSH: Unraid 7.4.1 in a virtual machine, with its Tailscale plugin and Docker 29.8.2, on a Headscale tailnet.

Windows: Windows Server 2022 and 2025, in CI, through Windows's own OpenSSH Server with Windows PowerShell 5.1: turning it on, the commands that add Bield's key, logging in as an administrator and as another account, with `cmd.exe` and with PowerShell as the default shell, the terminal, and in the file manager listing, uploading, copying, moving to another drive, deleting, searching and downloading a zip. VS Code is installed, started, opened, updated and removed there too. Not tried: Windows 10 and 11, a domain account, and the Windows Firewall rule, since CI logs in to its own machine.

Not tried on a real tailnet: a Tailscale SSH login that the policy accepts. The tests cover that, and the other refusals, with a fake server. Not tried at all: a Mac as the target, and a machine other than Bield's own, reached over the tailnet with Bield's key.
