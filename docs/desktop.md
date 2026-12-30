# Desktops in the browser

Bield can open a Linux machine's or a Mac's screen in your browser, so you can click and type on the desktop someone is logged in to, from another device on the tailnet. A server with no screen gets a [virtual desktop](#servers-a-virtual-desktop) instead, with a terminal and a browser. An X11 desktop can come [as video](#faster-video), which is the fastest way. Otherwise Bield doesn't capture the screen itself. On Linux, it starts [x11vnc](https://github.com/LibVNC/x11vnc), a VNC server for X11, on the machine over SSH when you open the desktop, and stops it when you close it. On a Mac, it connects to Screen Sharing, the VNC server macOS has, over SSH (see [Macs](#macs)). The browser shows it with [noVNC](https://github.com/novnc/noVNC). On [Wayland](#wayland), it uses wayvnc, GNOME's Desktop Sharing or KDE's KRdp, the last two over RDP. On [Windows](#windows), it's Remote Desktop, through Apache Guacamole's guacd, or on Windows Home, [TightVNC](#windows-home-tightvnc) over SSH. Like the [terminal](ssh.md), only admins can open a desktop, and every open and close goes in the activity log.

It's for fixing something on a machine from the same page you watch it on. It doesn't do audio, file transfer, more than one monitor, or the login screen.

## What it needs

- **SSH access** to the machine: the **SSH access** card on its page says **Connected** (see [SSH access, terminals and files](ssh.md)).
- **Linux, with an X11 or [Wayland](#wayland) desktop someone is logged in to.** Bield opens the session logind says is active, or else the one of the user it logs in as. Without logind, it takes an X server whose socket in `/tmp/.X11-unix` belongs to that user, such as an Xvfb. With no one logged in, Bield offers a [virtual desktop](#servers-a-virtual-desktop) instead.
- **The desktop belongs to the user Bield logs in as**, since x11vnc can only open its own user's screen. If Bield logs in as `deploy` and Alice is at the screen, set up SSH access as `alice`. Logging in as root opens anyone's.
- **x11vnc** on the machine. The **Desktop** card offers to install it.
- **The desktop turned on** for the machine, by an admin. It's off for every machine until someone turns it on.

A Mac needs SSH access, Screen Sharing on, and the desktop turned on; see [Macs](#macs). A Windows machine needs no SSH access, but guacd next to Bield; see [Windows](#windows). Windows Home needs SSH access and TightVNC instead; see [Windows Home: TightVNC](#windows-home-tightvnc).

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

When a desktop can't open, the page says why: the desktop is off, SSH isn't set up, no one is logged in, it's another user's, what it needs on Wayland isn't set up, or x11vnc failed and what it said.

## Faster: video

VNC sends a picture of what changed, waits for the browser to ask for the next, and goes through Bield both ways. That's fine nearby, and slow when the machine is far away or much of the screen moves. On Linux with X11, and for a [virtual desktop](#servers-a-virtual-desktop), a machine can send its screen as H.264 video over WebRTC instead, straight to your browser.

It takes a small program on the machine, `bield-desktop`. Press **Make it faster** on the **Desktop** card, or run `bield desktop video install <device>`, once for each machine. The machine downloads it from Bield's releases on GitHub (about 5 MB), checks its SHA-256 against the one in Bield, and puts it in `~/.local/share/bield/desktop` of the user Bield logs in as. It needs no root and no package manager, on amd64 and arm64. There's no service: Bield starts it over SSH when you open the desktop, and it stops when you close it. When an upgrade of Bield needs a newer one, the card says so, and the desktop comes through VNC until you press **Update bield-desktop**. **Remove bield-desktop** or `bield desktop video remove <device> --yes` deletes it.

You use the desktop the same way. What's different:

- **It only sends what changes, and only the newest picture.** A still screen sends next to nothing. On a slow link you get fewer pictures rather than late ones, and the picture sharpens once the screen is still.
- **Fast** sends the screen at the size it shows at, and **Sharp** at its own size. It uses 0.2 to 8 Mbit/s, following what the link can carry.
- **Your browser draws the mouse pointer**, so it moves at once.
- **The browser and the machine talk over UDP**, on ports 4720 to 4739 of the machine. If they can't reach each other, the video goes through Bield, on its UDP port 4709 (see [What listens where](#what-listens-where)). The line under the page's title says which. If UDP doesn't get through at all, the page shows the desktop through VNC after a few seconds, and says so in the toolbar, so keep x11vnc installed.

In a test with the video going through Bield, a round trip of 320 ms and 1.5 Mbit/s from the machine, a key showed on the screen after about 0.37 seconds, and a scrolling page moved at about 15 pictures a second. Straight from a machine nearby, a key took about 0.05 seconds, and a scrolling page moved at 27 or more.

Encoding uses the machine's processor while the screen changes, not its graphics card. Macs, Windows and [Wayland](#wayland) desktops don't have video.

## Slow networks

This is about VNC. [Video](#faster-video) does better on a slow network.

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

- **Two desktops at once on a machine, and eight on a Bield.** Each is an x11vnc or bield-desktop on the machine and a stream of pixels, most of the time through the hub. Close one to open another.
- **A desktop closes after 15 minutes with no key, mouse or paste from the browser.** The screen changing doesn't count. Press **Reconnect** to open it again.
- It closes too when an admin turns the desktop off, when the admin who has it open stops being one, and when Bield stops.
- A [virtual desktop](#servers-a-virtual-desktop) goes on running when the browser closes, for whatever reason, until an admin stops it or the machine restarts.

## Who can use it

Only admins, in person: a viewer gets no **Desktop** card, and an [API token](cli.md#api-tokens) can't open one, since a token isn't a person at a keyboard. Whoever has it open sees everything on the screen and acts as the user at it, so treat it like a shell. The card shows who has it open now, and the activity log has a line when an admin turns a desktop on or off, installs x11vnc, bield-desktop, wayvnc, KRdp or a virtual desktop, opens a desktop, and closes it, with how long it was open and why it closed, and when a virtual desktop starts, stops or is removed. Viewers don't see those lines.

## What listens where

On a Mac, see [Macs](#macs), and for a virtual desktop, [Where it runs, and what listens](#where-it-runs-and-what-listens). On Linux, through VNC, nothing new listens on the machine's network. For each desktop you open, Bield starts its own x11vnc over SSH, listening only on a Unix socket in a new folder, `/tmp/bield-desktop.XXXXXX`, of mode 0700, so only the user Bield logs in as (and root) can reach it. Bield reaches the socket by forwarding it over its SSH login, as `ssh -L` does, the same way it reaches Docker and VS Code. Once Bield is connected, the socket is deleted, so no one else can connect to that x11vnc. When you close the desktop, or the connection drops, the SSH session ends, and Bield's script stops x11vnc and deletes the folder.

x11vnc runs with `-rfbport 0 -rfbportv6 0`, which turns off both of its TCP ports (with `-rfbport 0` alone, it still listens on IPv6 port 5900), and `-nopw`, since the socket is the boundary: there's no VNC password to store, type or send, and no one-time password either. x11vnc can't speak VNC on the SSH session's own input and output instead (`-inetd`), because sshd gives a command pipes, not a socket, and x11vnc drops a client that isn't on a socket.

Bield needs sshd to forward Unix sockets, which it does unless `AllowStreamLocalForwarding no` is in `sshd_config`. With [Tailscale SSH](ssh.md#two-ways-to-log-in), it works when the tailnet's control server allows port forwarding for the rule that lets Bield in. Headscale allows it for `accept` rules. It hasn't been tried with Tailscale's own control server yet.

x11vnc finds the display's `XAUTHORITY` in the environment of a process of the desktop's user, or else in `~/.Xauthority`, and runs with the client-side cache off (`-ncache 0`), so the screen isn't padded with a cache area. The page asks for the size to scale to in the connect URL (`/api/devices/{id}/desktop/connect?width=…&height=…`).

For a desktop that comes as [video](#faster-video), `bield-desktop` listens on one UDP port of the machine, from 4720 to 4739, only while the desktop is open. It answers only the browser that Bield set it up with: each side has the fingerprint of the other's certificate, which they swapped through Bield over SSH and your signed-in browser, and WebRTC encrypts everything with those. Bield starts a relay on UDP port 4709 of its own tailnet address, only while such a desktop is open. It takes the browser's packets to that machine's ports 4720 to 4739 and nowhere else, with a password made for that one session, and it can't read or change the video or your keys.

If your [tailnet policy](tailscale.md#tailnet-policy) isn't the default one that allows everything, let admins reach UDP port 4709 of Bield, and Bield reach UDP ports 4720 to 4739 of the machines. Letting the admins' own devices reach those ports of the machines too makes the video go straight there. A firewall on the machine that filters the tailnet needs the same ports open. In host mode, a firewall on Bield's machine needs 4709.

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

## Wayland

x11vnc can't capture a Wayland screen, so on Wayland Bield uses what the desktop has for it. It knows the session is Wayland from logind (what `XDG_SESSION_TYPE` says in it), and finds `WAYLAND_DISPLAY`, `XDG_RUNTIME_DIR` and the session's D-Bus in the environment of one of the user's programs. On Wayland it only opens the desktop of the user it logs in as, even as root, since the compositor answers only to its own user. The **Desktop** card says which of these the desktop uses, and what's missing.

| Desktop | What Bield uses | What you do |
| --- | --- | --- |
| sway, Hyprland, labwc, river and other wlroots desktops | [wayvnc](https://github.com/any1/wayvnc), over VNC | Install wayvnc: the card offers to |
| GNOME | GNOME Remote Desktop (Desktop Sharing), over RDP | Turn Desktop Sharing on |
| KDE Plasma 6 | [KRdp](https://invent.kde.org/plasma/krdp), over RDP | Install KRdp: the card offers to |

### wlroots desktops: wayvnc

wayvnc runs as x11vnc does: Bield starts it over SSH when you open the desktop, on a Unix socket in a new `/tmp/bield-desktop.XXXXXX` folder of mode 0700, forwards the socket, and stops it when you close the desktop. It reads an empty configuration file, so a `~/.config/wayvnc/config` you have isn't used, and has a control socket of its own, so it doesn't clash with a wayvnc you run. Nothing listens on the network. wayvnc sends the screen at its own size, since it can't scale it down as x11vnc does, but **Fast** still lowers the JPEG quality on a slow link.

### GNOME: Desktop Sharing

GNOME has its own RDP server, which you turn on once:

1. In **Settings → System → Remote Desktop**, turn on **Desktop Sharing** and **Remote Control**. Without Remote Control, Bield could only watch, so it doesn't open the desktop.
2. Under **Login Details**, keep or set the user name and password.
3. Set up SSH access as the user logged in to GNOME, and turn the desktop on in Bield.

When you open the desktop, Bield reads the user name and password with `grdctl status --show-credentials` over SSH, and the browser signs in with them. Bield doesn't keep them or show them anywhere else. GNOME shows its screen-sharing icon in the top bar while the desktop is open.

GNOME Remote Desktop listens on port 3389 on every network interface of the machine, not only the tailnet, and has no setting for that: that's GNOME. Bield doesn't use that port from the network. It connects to `127.0.0.1:3389` from the machine itself, through its SSH login, so sshd has to allow TCP forwarding (it does unless `AllowTcpForwarding no` is in `sshd_config`). To keep others on the machine's network away from the port, use a firewall, or turn Desktop Sharing off when you don't need it. Ubuntu and Fedora install GNOME Remote Desktop with GNOME; on Debian it's the `gnome-remote-desktop` package.

### KDE: KRdp

For KDE, Bield starts KRdp's `krdpserver` over SSH when you open the desktop and stops it when you close it, as it does x11vnc:

- It listens only on `127.0.0.1`, on the first free port from 13389, which Bield reaches through its SSH login, so sshd has to allow TCP forwarding.
- Its certificate is a new self-signed one in the run folder, and it signs in with the user name `bield` and a random password made for that one desktop. KRdp takes the password only on its command line, so while the desktop is open, other users of the machine can read it in the process list, and could connect to that port on the machine with it. On a machine you share with other users, keep that in mind.
- It runs with `--plasma`, so KWin lets it capture the screen without asking.

KRdp sends the screen as H.264 only, so the browser has to decode H.264, as current Chrome, Edge, Firefox and Safari do. On KDE, the packages are `krdp` and `openssl`, which makes the certificate. KRdp has been tried in a container with no GPU, which got as far as signing in; it hasn't been tried on a real Plasma machine yet.

### RDP in the browser

For GNOME and KDE, the browser speaks RDP with [IronRDP](https://github.com/Devolutions/IronRDP), compiled to WebAssembly, which the desktop's page loads the first time (about 6 MB). It connects through a WebSocket to Bield, which can't pass the browser a TCP connection, so Bield takes the browser's first RDP message to the desktop's RDP server through SSH, makes the TLS connection with the server in the browser's place, and passes the server's certificate to the browser, which binds its sign-in (NLA) to it. Then Bield carries the RDP inside TLS. That's IronRDP's RDCleanPath protocol. Bield doesn't check the server's certificate, since SSH already proved which machine it is and the TLS leg runs inside SSH.

The browser types characters as the characters your keyboard makes, so the desktop types what you see on your keys whatever its own layout, and sends shortcuts such as Ctrl+C, the arrows and F-keys as keys. **Fast** and **Sharp** don't apply: the RDP server picks how it sends the screen. Idle desktops close after 15 minutes, as VNC ones do.

## Windows

A Windows machine's desktop is its Remote Desktop, which speaks RDP. Bield reaches it over the tailnet, without SSH, through [guacd](https://guacamole.apache.org/doc/gug/guacamole-architecture.html#guacd), the proxy of Apache Guacamole, which runs next to Bield and speaks RDP to the machine. The browser draws what guacd sends with Guacamole's JavaScript client. Bield doesn't install anything on the Windows machine.

What it needs:

- **Windows Pro, Enterprise, Education or Server.** Windows Home can't be a Remote Desktop host: use [TightVNC](#windows-home-tightvnc) there. Bield can't tell the edition, so the Desktop card says so under **Open desktop**, and in the reason it gives when Remote Desktop doesn't answer on port 3389, which is what Home does.
- **Remote Desktop on**, in **Settings → System → Remote Desktop**. Turning it on adds a Windows Firewall rule for port 3389. If the card says Remote Desktop isn't answering on a machine that isn't Home, check that the rule is on for the network profile of the Tailscale adapter.
- **An account on the machine with a password.** Sign in with its name, such as `alice`, `DOMAIN\alice` or a Microsoft account's email, and its password, not a PIN. An account set to sign in only with Windows Hello can't sign in over Remote Desktop.
- **guacd on Bield's machine**, and Bield started with `--guacd 127.0.0.1:4822` (or `BIELD_GUACD`). See below.
- **The desktop turned on** for the machine, by an admin, as for any other.

Then press **Open desktop** and sign in. Windows checks the name and password. Bield hands them to guacd for that connection and doesn't keep them, so reconnecting asks again. A wrong password goes in the activity log as a warning. While the desktop is open, Windows locks the machine's own screen: Windows 10 and 11 have one session at a time, so whoever was at the screen is disconnected, and finds their programs as they left them when they sign in again.

With **Fit**, the desktop takes the size of the view and follows it when the window changes. **Paste**, **Ctrl+Alt+Del**, the phone keys and touch work as on other desktops. Sound, file transfer and printers are off.

**Not tried yet.** Windows desktops through Remote Desktop and guacd haven't been tried on a real Windows machine: you may be the first. If yours doesn't open, or misbehaves once it does, [open an issue](https://github.com/manasseh-fikadu/bield/issues/new) with the Windows version and edition (`winver` shows both, such as Windows 11 Pro 24H2), Bield's version (`bield version`), what you did, step by step, and the message Bield or Windows showed. Leave out passwords, keys and tokens.

### Running guacd

guacd has to run on the same machine as Bield, in the same network, since it connects to Remote Desktop through Bield on `127.0.0.1` (see [Where it connects](#where-it-connects)). With Docker, on the host's network and bound to loopback, so nothing else can reach it:

```sh
docker run -d --name guacd --restart unless-stopped --network host guacamole/guacd:1.6.0 -b 127.0.0.1
```

Then add `--guacd 127.0.0.1:4822` to Bield's command, or `BIELD_GUACD=127.0.0.1:4822` to its environment, and restart it. If Bield itself runs in Docker, run guacd in its network instead, with `--network container:bield` in place of `--network host`. guacd's own image listens on every interface unless it's told otherwise, which is what `-b 127.0.0.1` is for: anyone who can reach guacd can make it connect anywhere.

### Where it connects

Remote Desktop listens on port 3389 of the Windows machine. That's Windows; Bield only connects to it on the machine's tailnet address, from the hub. guacd can't reach the tailnet when Bield runs its own Tailscale node, so for each desktop Bield connects to Remote Desktop itself, listens on a new port on `127.0.0.1`, and tells guacd to connect there. It takes the first connection, within 30 seconds, and stops listening, and passes the bytes between it and Remote Desktop until either side closes. The traffic to the Windows machine is inside WireGuard, which is why guacd doesn't check Remote Desktop's own certificate, which Windows makes itself.

### Windows Home: TightVNC

Windows Home can't host Remote Desktop, but it can run a VNC server. Once an admin gives Bield the password of [TightVNC](https://www.tightvnc.com/) 2.8 on the machine, Bield opens its desktop through TightVNC rather than Remote Desktop. TightVNC listens only on the machine itself, on `127.0.0.1` port 5900, and Bield reaches it over SSH, as it does a Mac's Screen Sharing. It doesn't need guacd. Bield doesn't install, update or set up TightVNC: you install it by hand, as below, and Bield only connects to it.

What it needs:

- **OpenSSH Server, and Bield's SSH access** to the machine, as in [Windows](ssh.md#windows). Bield forwards port 5900 through it, which Windows OpenSSH allows unless `AllowTcpForwarding no` is in `C:\ProgramData\ssh\sshd_config`.
- **TightVNC Server 2.8 as a service**, with a password, listening only on loopback. The steps follow.
- **The desktop turned on** for the machine, by an admin, as for any other.

To set up TightVNC, signed in to the machine as an administrator:

1. Download TightVNC 2.8's installer for 64-bit Windows from [its download page](https://www.tightvnc.com/download.php) (2.8.91 when this was written). The page leads with TightVNC 4 now, which these steps and Bield haven't been tried with.
2. Run it. TightVNC Viewer isn't needed, so the **Custom** setup can leave it out. Keep **Register TightVNC Server as a system service (recommended)** on, and turn off **Add exception for TightVNC to Windows Firewall**: nothing needs to reach port 5900 from outside the machine.
3. At the end, the installer asks for passwords. Under **Password for Remote Access**, pick **Require password-based authentication** and enter a password. That's the one Bield needs. It's at most 8 characters, since VNC passwords are, in plain ASCII: no accented letters. The **Administrative Password** is for TightVNC's own settings, and Bield doesn't use it.
4. Open the service's settings: right-click TightVNC's icon in the notification area and pick **Configuration...**, or in the Start menu, open **TightVNC Service - Control Interface** first if there's no icon.
5. On the **Server** tab, keep **Accept incoming connections** on, with **Main server port** 5900, and keep a **Primary password** set. Turn off **Serve Java Viewer to Web clients**: that web server, on port 5800, listens on every address whatever the settings below say.
6. On the **Access Control** tab, under **Loopback Connections**, turn on **Allow loopback connections**, then **Allow only loopback connections**, and press **OK**. The first matters as much: TightVNC turns away connections from the machine itself unless it's on, and that's where SSH's forward comes from. With the second, TightVNC listens only on `127.0.0.1`.
7. Check, in PowerShell:

   ```powershell
   Get-NetTCPConnection -State Listen -LocalPort 5900 | Select-Object LocalAddress
   ```

   It should say only `127.0.0.1`. Bield asks the machine the same, over SSH, each time it shows the Desktop card and before each open, and doesn't connect while anything else listens on port 5900, such as `0.0.0.0`, which is every address.

[TightVNC's MSI guide](https://www.tightvnc.com/doc/win/TightVNC_2.7_for_Windows_Installing_from_MSI_Packages.pdf) has the same settings as `msiexec` properties for a silent install (`SET_ALLOWLOOPBACK`, `SET_LOOPBACKONLY` and `SET_ACCEPTHTTPCONNECTIONS` among them), though a password typed in a command stays in PowerShell's history.

Then, on the machine's Desktop card in Bield, press **Use a VNC server** and type the same password, or run `bield desktop vnc <device>` and type it there (see [the command line](cli.md)). Bield keeps it in its database, like the secrets of its [notification channels](notifications.md), signs in to TightVNC with it in the browser's place, and never shows it again or writes it in a log. The activity log says who saved, changed or forgot it, and when a sign-in fails. The card's **Forget it**, or `bield desktop vnc forget <device> --yes`, goes back to Remote Desktop.

Unlike Remote Desktop, TightVNC shows the machine's own screen as it is, so whoever sits at the machine sees what you do, and you see the sign-in screen if no one is signed in. VNC's own sign-in is weak, and nothing in VNC is encrypted, which is why TightVNC listens only on the machine and Bield reaches it through SSH.

**Not tried yet.** TightVNC through Bield hasn't been tried on a real Windows Home machine, only against a fake VNC server in Bield's tests. If yours doesn't open, or misbehaves once it does, [open an issue](https://github.com/manasseh-fikadu/bield/issues/new) with the Windows version and edition (`winver` shows both, such as Windows 11 Home 24H2), the TightVNC version, Bield's version (`bield version`), what the `Get-NetTCPConnection` command above says, what you did, step by step, and the message Bield showed. Leave out passwords, keys and tokens.

## Licences

The viewer is noVNC 1.7.0, whose core is under the [Mozilla Public License 2.0](https://www.mozilla.org/MPL/2.0/), with the zlib code it vendors (pako) under the MIT licence. Its files carry no "Incompatible With Secondary Licenses" notice, so MPL 2.0 lets them be part of a larger work under the AGPL-3.0, as Bield's binary is, while those files themselves stay under the MPL. Their source is in `web/node_modules/@novnc/novnc` after `bun install`, and at <https://github.com/novnc/noVNC>.

`bield-desktop` is under the AGPL-3.0, as Bield is, and has [x264](https://www.videolan.org/developers/x264.html) in it, which is under the GNU General Public License version 2 or later. Its licence is in the archive the machine downloads, and its source is next to that archive in the release. Bield itself doesn't contain x264. `make desktop-agent` builds the program in Docker.

[noble-ciphers](https://github.com/paulmillr/noble-ciphers), which encrypts the sign-in to a Mac when Bield is on plain HTTP, is under the MIT licence.

IronRDP, which speaks RDP in the browser, is under the MIT licence or the Apache License 2.0. Its WebAssembly build is in `web/src/lib/desktop/ironrdp`, with both licences and the commit it was built from, and `make ironrdp` builds it again in Docker.

guacamole-common-js, Guacamole's JavaScript client for Windows desktops, is under the Apache License 2.0, which the AGPL-3.0 is compatible with. Its build is in `web/src/lib/desktop/guacamole`, with Apache's licence and notice and the release it came from, and `make guacamole` builds it again from that release's source. guacd isn't part of Bield: it's a separate program, under the same licence.

TightVNC isn't part of Bield either. It's a separate program, under the GNU General Public License version 2, or a commercial licence from its makers, that you install yourself: Bield doesn't bundle or download it, and only speaks VNC to it.
