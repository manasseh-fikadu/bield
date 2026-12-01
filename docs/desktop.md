# Desktops in the browser

Bield can open a Linux machine's screen in your browser, so you can click and type on the desktop someone is logged in to, from another device on the tailnet. Bield doesn't capture the screen itself: it starts [x11vnc](https://github.com/LibVNC/x11vnc), a VNC server for X11, on the machine over SSH when you open the desktop, and stops it when you close it. The browser shows it with [noVNC](https://github.com/novnc/noVNC). Like the [terminal](ssh.md), only admins can open a desktop, and every open and close goes in the activity log.

It's for fixing something on a machine from the same page you watch it on. It doesn't do audio, file transfer, more than one monitor, or the login screen.

## What it needs

- **SSH access** to the machine: the **SSH access** card on its page says **Connected** (see [SSH access, terminals and files](ssh.md)).
- **Linux, with an X11 desktop someone is logged in to.** Bield opens the session logind says is active, or else the one of the user it logs in as. Without logind, it takes an X server whose socket in `/tmp/.X11-unix` belongs to that user, such as an Xvfb.
- **The desktop belongs to the user Bield logs in as**, since x11vnc can only open its own user's screen. If Bield logs in as `deploy` and Alice is at the screen, set up SSH access as `alice`. Logging in as root opens anyone's.
- **x11vnc** on the machine. The **Desktop** card offers to install it.
- **The desktop turned on** for the machine, by an admin. It's off for every machine until someone turns it on.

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

## Who can use it

Only admins, in person: a viewer gets no **Desktop** card, and an [API token](cli.md#api-tokens) can't open one, since a token isn't a person at a keyboard. Whoever has it open sees everything on the screen and acts as the user at it, so treat it like a shell. The card shows who has it open now, and the activity log has a line when an admin turns a desktop on or off, installs x11vnc, opens a desktop, and closes it, with how long it was open and why it closed. Viewers don't see those lines.

## What listens where

Nothing new listens on the machine's network. For each desktop you open, Bield starts its own x11vnc over SSH, listening only on a Unix socket in a new folder, `/tmp/bield-desktop.XXXXXX`, of mode 0700, so only the user Bield logs in as (and root) can reach it. Bield reaches the socket by forwarding it over its SSH login, as `ssh -L` does, the same way it reaches Docker and VS Code. Once Bield is connected, the socket is deleted, so no one else can connect to that x11vnc. When you close the desktop, or the connection drops, the SSH session ends, and Bield's script stops x11vnc and deletes the folder.

x11vnc runs with `-rfbport 0 -rfbportv6 0`, which turns off both of its TCP ports (with `-rfbport 0` alone, it still listens on IPv6 port 5900), and `-nopw`, since the socket is the boundary: there's no VNC password to store, type or send, and no one-time password either. x11vnc can't speak VNC on the SSH session's own input and output instead (`-inetd`), because sshd gives a command pipes, not a socket, and x11vnc drops a client that isn't on a socket.

Bield needs sshd to forward Unix sockets, which it does unless `AllowStreamLocalForwarding no` is in `sshd_config`. With [Tailscale SSH](ssh.md#two-ways-to-log-in), it works when the tailnet's control server allows port forwarding for the rule that lets Bield in. Headscale allows it for `accept` rules. It hasn't been tried with Tailscale's own control server yet.

x11vnc finds the display's `XAUTHORITY` in the environment of a process of the desktop's user, or else in `~/.Xauthority`, and runs with the client-side cache off (`-ncache 0`), so the screen isn't padded with a cache area. The page asks for the size to scale to in the connect URL (`/api/devices/{id}/desktop/connect?width=…&height=…`).

## Wayland, Macs, Windows and servers

- **Wayland:** classic VNC servers can't capture a Wayland screen, so the card says so when the session is Wayland, from logind's session type (what `XDG_SESSION_TYPE` says in the session). Log in to an X11 (Xorg) session, which most distributions offer on the login screen, to open it from Bield.
- **macOS:** not yet. Macs come next, through Screen Sharing, which is VNC too, but listens on TCP port 5900 on every interface and needs its own password mode.
- **Windows:** not yet. Bield can't log in to Windows over SSH, and Windows has RDP, not VNC.
- **Servers with no screen:** not yet. A virtual desktop for a VPS is a later step.

## noVNC's licence

The viewer is noVNC 1.7.0, whose core is under the [Mozilla Public License 2.0](https://www.mozilla.org/MPL/2.0/), with the zlib code it vendors (pako) under the MIT licence. Its files carry no "Incompatible With Secondary Licenses" notice, so MPL 2.0 lets them be part of a larger work under the AGPL-3.0, as Bield's binary is, while those files themselves stay under the MPL. Their source is in `web/node_modules/@novnc/novnc` after `bun install`, and at <https://github.com/novnc/noVNC>.
