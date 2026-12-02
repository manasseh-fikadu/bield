# Desktops in the browser

Bield can open a Linux machine's or a Mac's screen in your browser, so you can click and type on the desktop someone is logged in to, from another device on the tailnet. A server with no screen gets a [virtual desktop](#servers-a-virtual-desktop) instead, with a terminal and a browser. Bield doesn't capture the screen itself. On Linux, it starts [x11vnc](https://github.com/LibVNC/x11vnc), a VNC server for X11, on the machine over SSH when you open the desktop, and stops it when you close it. On a Mac, it connects to Screen Sharing, the VNC server macOS has, over SSH (see [Macs](#macs)). The browser shows it with [noVNC](https://github.com/novnc/noVNC). Like the [terminal](ssh.md), only admins can open a desktop, and every open and close goes in the activity log.

It's for fixing something on a machine from the same page you watch it on. It doesn't do audio, file transfer, more than one monitor, or the login screen.

## What it needs

- **SSH access** to the machine: the **SSH access** card on its page says **Connected** (see [SSH access, terminals and files](ssh.md)).
- **Linux, with an X11 desktop someone is logged in to.** Bield opens the session logind says is active, or else the one of the user it logs in as. Without logind, it takes an X server whose socket in `/tmp/.X11-unix` belongs to that user, such as an Xvfb. With no one logged in, Bield offers a [virtual desktop](#servers-a-virtual-desktop) instead.
- **The desktop belongs to the user Bield logs in as**, since x11vnc can only open its own user's screen. If Bield logs in as `deploy` and Alice is at the screen, set up SSH access as `alice`. Logging in as root opens anyone's.
- **x11vnc** on the machine. The **Desktop** card offers to install it.
- **The desktop turned on** for the machine, by an admin. It's off for every machine until someone turns it on.

A Mac needs SSH access, Screen Sharing on, and the desktop turned on; see [Macs](#macs).

## Install x11vnc

The **Desktop** card on the machine's page says when x11vnc is missing, and **Install x11vnc** shows the command before it runs:

| Package manager | Command |
| --- | --- |
| apt (Debian, Ubuntu) | `sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y x11vnc` |
| dnf (Fedora; RHEL with EPEL) | `sudo dnf install -y x11vnc` |
| pacman (Arch) | `sudo pacman -S --noconfirm x11vnc` |
| zypper (openSUSE) | `sudo zypper --non-interactive install x11vnc` |
| apk (Alpine) | `apk add x11vnc` as root |

Bield runs it itself when it logs in as root, or when `sudo` lets that user in without a password (`sudo -n`), and shows what the package manager said. Otherwise the card shows the command for you to run on the machine, since Bield never types a password for you. `bield desktop install <device>` does the same from the command line. On apt, run `sudo apt-get update` first if the install can't find the package.

## Turn it on and open it

Flip **Allow** on the **Desktop** card, then press **Open desktop**. It opens on a page of its own, which starts x11vnc and connects in a second or two. `bield desktop enable <device>` turns it on, and `bield desktop disable <device> --yes` turns it off, which closes the desktops open on the machine.

On the desktop's page:

- **Fast** and **Sharp** pick how much the screen costs to send (see [Slow networks](#slow-networks)). Changing it reconnects.
- **Fit** scales the screen to the window. **1:1** shows it at its own size, and you scroll to see the rest.
- **Paste** sends text to the desktop's clipboard, to paste there with Ctrl+V, or types it key by key, for apps that don't read the clipboard.
- **Ctrl+Alt+Del**, **Full screen** and **Disconnect** do what they say.
- **Keyboard** brings up a phone's keyboard, whose keys go to the desktop, and phones get a row of keys a phone keyboard lacks: Esc, Tab and the arrows. A tap clicks, a long press right-clicks, and two fingers scroll.

When a desktop can't open, the page says why: the desktop is off, SSH isn't set up, no one is logged in, the session is Wayland, it's another user's, or x11vnc failed and what it said.

## Slow networks

Every change on the screen travels from the machine to the hub and on to your browser, so a desktop is only as quick as the slower of those two links, and the hub's distance from both counts twice. **Fast**, the default, keeps that small:

- **The machine scales its screen down** to the size of the view before sending it, with x11vnc's `-scale`, keeping its shape. Bield asks `xdpyinfo`, `xrandr` or `xwininfo` on the machine how big the screen is; without any of them, the screen comes at its own size. It doesn't scale below a quarter, or for less than a tenth. A 3000×2000 laptop screen in a 1500×1000 view is a quarter of the pixels.
- **The JPEG quality follows the link.** The page times how fast each large update comes in and lowers the quality on a slow link, down to 1 of 9 under 200 KB/s, and raises it on a fast one. The toolbar shows the speed it measured.

**Sharp** sends the screen at its own size and quality 5 to 8, for a fast network or small text. Your choice is kept in the browser.

What it saves, for a full screen of text on a 3000×2000 screen, measured with x11vnc 0.9.17:

| | Bytes |
| --- | --- |
| Its own size, quality 6 | 620–660 KB |
| Half size, quality 6 | 254 KB |
| Half size, quality 2 | 135–154 KB |
| Half size, quality 0 | 88–100 KB |

At 190 KB/s, a full screen takes about 3.3 seconds at its own size and about half a second at half size with low quality. A single change, such as a key you type, still takes a round trip from the browser to the machine and back through the hub. A hub near the machines it reaches makes that shorter.

## Limits

- **Two desktops at once on a machine, and eight on a Bield.** Each is an x11vnc on the machine and a stream of pixels through the hub. Close one to open another.
- **A desktop closes after 15 minutes with no key, mouse or paste from the browser.** The screen changing doesn't count. Press **Reconnect** to open it again.
- It closes too when an admin turns the desktop off, when the admin who has it open stops being one, and when Bield stops.
- A [virtual desktop](#servers-a-virtual-desktop) goes on running when the browser closes, for whatever reason, until an admin stops it or the machine restarts.

## Who can use it

Only admins, in person: a viewer gets no **Desktop** card, and an [API token](cli.md#api-tokens) can't open one, since a token isn't a person at a keyboard. Whoever has it open sees everything on the screen and acts as the user at it, so treat it like a shell. The card shows who has it open now, and the activity log has a line when an admin turns a desktop on or off, installs x11vnc or a virtual desktop, opens a desktop, and closes it, with how long it was open and why it closed, and when a virtual desktop starts, stops or is removed. Viewers don't see those lines.

## What listens where

On a Mac, see [Macs](#macs), and for a virtual desktop, [Where it runs, and what listens](#where-it-runs-and-what-listens). On Linux, nothing new listens on the machine's network. For each desktop you open, Bield starts its own x11vnc over SSH, listening only on a Unix socket in a new folder, `/tmp/bield-desktop.XXXXXX`, of mode 0700, so only the user Bield logs in as (and root) can reach it. Bield reaches the socket by forwarding it over its SSH login, as `ssh -L` does, the same way it reaches Docker and VS Code. Once Bield is connected, the socket is deleted, so no one else can connect to that x11vnc. When you close the desktop, or the connection drops, the SSH session ends, and Bield's script stops x11vnc and deletes the folder.

x11vnc runs with `-rfbport 0 -rfbportv6 0`, which turns off both of its TCP ports (with `-rfbport 0` alone, it still listens on IPv6 port 5900), and `-nopw`, since the socket is the boundary: there's no VNC password to store, type or send, and no one-time password either. x11vnc can't speak VNC on the SSH session's own input and output instead (`-inetd`), because sshd gives a command pipes, not a socket, and x11vnc drops a client that isn't on a socket.

Bield needs sshd to forward Unix sockets, which it does unless `AllowStreamLocalForwarding no` is in `sshd_config`. With [Tailscale SSH](ssh.md#two-ways-to-log-in), it works when the tailnet's control server allows port forwarding for the rule that lets Bield in. Headscale allows it for `accept` rules. It hasn't been tried with Tailscale's own control server yet.

x11vnc finds the display's `XAUTHORITY` in the environment of a process of the desktop's user, or else in `~/.Xauthority`, and runs with the client-side cache off (`-ncache 0`), so the screen isn't padded with a cache area. The page asks for the size to scale to in the connect URL (`/api/devices/{id}/desktop/connect?width=…&height=…`).

## Servers: a virtual desktop

A VPS has no screen, and no one logs in to a desktop on it. For a Linux machine like that, Bield runs a virtual desktop: a screen in memory, with a terminal and a browser on it, so you can use a web page from the server's own network, or a program that needs a window, from the device's page. It's for that, not for a full desktop.

What runs on it:

- [TigerVNC](https://tigervnc.org)'s **Xvnc**, an X server that draws in memory and is a VNC server too, so there's no x11vnc in between.
- **[IceWM](https://ice-wm.org)**, a light window manager, with a taskbar that has **Terminal** and **Browser** on it, and the same two in its menu. IceWM starts again if it quits.
- **xterm**, open in your home folder when the desktop starts.
- **Firefox** (Firefox ESR on Debian), or Chromium if that's what the machine has.

### Install it

On a machine where no one is logged in to a desktop, the **Desktop** card offers **Install virtual desktop**, and shows the command before it runs, which installs only what the machine lacks:

| Package manager | Command |
| --- | --- |
| apt (Debian) | `sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends tigervnc-standalone-server xauth icewm xterm firefox-esr fonts-dejavu-core` |
| apt (Ubuntu and distributions based on it) | The same with `firefox` for `firefox-esr`. On Ubuntu itself, that package installs Firefox as a snap |
| dnf (Fedora) | `sudo dnf install -y tigervnc-server-minimal xorg-x11-xauth icewm xterm firefox dejavu-sans-mono-fonts` |
| pacman (Arch) | `sudo pacman -S --noconfirm --needed tigervnc xorg-xauth icewm xterm firefox ttf-dejavu` |
| zypper (openSUSE) | `sudo zypper --non-interactive install xorg-x11-Xvnc xauth icewm xterm MozillaFirefox dejavu-fonts` |
| apk (Alpine) | `apk add tigervnc xauth icewm xterm firefox font-dejavu` as root |

As with x11vnc, Bield runs it itself when it logs in as root or `sudo -n` works, and otherwise shows the command for you to run. It writes down the packages that weren't installed before, so removing the desktop uninstalls those and nothing else. On Debian, the packages are about 200 MB to download and 800 MB on disk, nearly all of it Firefox. `bield desktop install <device>` does the same from the command line.

### Open, stop and remove it

Turn the desktop on and press **Open desktop**, as for any other. The first open starts the virtual desktop, the size of your browser's view, and later ones find it running, with what you left open. While it's open, it follows the view's size: make the window bigger, or go full screen, and the desktop grows to match, so there's no **Fit** or **1:1** for it.

It goes on running when you close the page. The **Desktop** card says since when, and how much memory its programs use. **Stop** closes every program on it, and the browsers that have it open; the next open starts a new one. **Remove** stops it, uninstalls the packages Bield installed for it, and deletes its files, with the browser's profile. If `sudo` wants a password, Bield deletes the files and shows the command that uninstalls the packages. `bield desktop stop <device> --yes` and `bield desktop remove <device> --yes` do the same.

### Memory

Measured on Debian 13 with TigerVNC 1.15, as the sum of each program's proportional set size (PSS), the same figure the card shows:

| What's open | Memory |
| --- | --- |
| Xvnc on its own | 15–18 MB |
| Xvnc, IceWM and a terminal, as it starts | 28–31 MB |
| With Firefox ESR on a Wikipedia article | 670–800 MB |
| With Chromium on the same article | about 520 MB |

So the desktop itself fits on the smallest VPS, and the browser is what costs: Firefox wants a machine with 2 GB of memory, or 1 GB and swap. Stop the desktop when you're done with it, since it keeps that memory until then.

### Where it runs, and what listens

The virtual desktop runs as the user Bield logs in as, in a session of its own (`setsid`), so it outlives the SSH connection that started it. Bield names that session's first process `bield-desktop`, and checks the name before it stops it, so a process ID that a restart gave to something else is left alone. A machine whose logind kills a user's processes when they log out (`KillUserProcesses=yes` in `logind.conf`, which Debian, Ubuntu and Fedora leave off) stops it as soon as Bield's SSH connection ends.

Nothing listens on the network. Xvnc runs with `-rfbport -1`, no TCP port, and `-nolisten tcp`, and listens on a Unix socket of mode 0600 in a folder of mode 0700, `/tmp/bield-vdesk.XXXXXX`, which Bield reaches by forwarding it over SSH, as for x11vnc. Only that user and root can connect, so there's no VNC password (`-SecurityTypes None`). Unlike x11vnc's, the socket stays while the desktop runs, since later visits connect to it again. The X display, from `:10` up, needs a cookie that's in the same folder, so other users of the machine can't open windows on it or read its keys.

Its files are in `~/.local/state/bield-desktop`: where it runs, the packages Bield installed, the scripts the taskbar starts, IceWM's settings, and the browser's profile, which keeps the browser's history and logins between visits until you remove the desktop. On Ubuntu, Firefox is a snap, which can't use a profile in a hidden folder, so it keeps its own in `~/snap/firefox`.

## Macs

A Mac's desktop is its Screen Sharing, which is VNC. Bield doesn't install or start anything on a Mac for it.

1. Turn on **Remote Login** and **Screen Sharing** in **System Settings → General → Sharing**. Under Screen Sharing's ⓘ, allow the accounts that may sign in.
2. Set up SSH access to the Mac in Bield, and turn its desktop on.
3. Press **Open desktop**, and sign in with the name and password of an account on the Mac. The page fills in the name of whoever is logged in at the screen.

The browser signs in with Apple's own method for Screen Sharing (ARD, security type 30): noVNC agrees on a key with the Mac (Diffie-Hellman), encrypts the name and password with it, and sends them through Bield to the Mac, which checks them. Bield passes the encrypted bytes along and never sees, stores or logs the password. The page clears it once it has sent it, so reconnecting asks again. A wrong password goes in the activity log as a warning.

Bield offers the browser only that sign-in, even when the Mac also offers a plain VNC password ("VNC viewers may control screen with password"), so the old 8-character VNC password is never used, and Bield doesn't need `sudo` on the Mac to set one. If a Mac doesn't offer ARD at all, the page says so.

Screen Sharing listens on TCP port 5900 on every network interface of the Mac, not only on the tailnet, whatever Bield does: that's macOS. Bield doesn't use that port from the network. It connects to `127.0.0.1:5900` from the Mac itself, through its SSH login, as `ssh -L` does, so sshd on the Mac has to allow TCP forwarding, which it does unless `AllowTcpForwarding no` is in `sshd_config`. To keep others on the Mac's network away from port 5900, allow only the accounts you need under Screen Sharing's ⓘ, or turn on the macOS firewall.

A Mac sends its screen at its own size, since Screen Sharing can't scale it down the way x11vnc does, so a Mac with a large display is slow over a slow link. **Ctrl+Alt+Del** isn't on a Mac's toolbar.

## Wayland, Windows and servers

- **Wayland:** classic VNC servers can't capture a Wayland screen, so the card says so when the session is Wayland, from logind's session type (what `XDG_SESSION_TYPE` says in the session). Log in to an X11 (Xorg) session, which most distributions offer on the login screen, to open it from Bield.
- **Windows:** not yet. Bield can't log in to Windows over SSH, and Windows has RDP, not VNC.
- **Servers with no screen:** see [Servers: a virtual desktop](#servers-a-virtual-desktop).

## noVNC's licence

The viewer is noVNC 1.7.0, whose core is under the [Mozilla Public License 2.0](https://www.mozilla.org/MPL/2.0/), with the zlib code it vendors (pako) under the MIT licence. Its files carry no "Incompatible With Secondary Licenses" notice, so MPL 2.0 lets them be part of a larger work under the AGPL-3.0, as Bield's binary is, while those files themselves stay under the MPL. Their source is in `web/node_modules/@novnc/novnc` after `bun install`, and at <https://github.com/novnc/noVNC>.
