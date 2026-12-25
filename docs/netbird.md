# Bield and NetBird

Bield can watch a [NetBird](https://netbird.io) network instead of a tailnet, on NetBird Cloud or on a server of your own. It uses the NetBird that already runs on its machine. The devices, their groups and who owns them come from NetBird's management API, which Bield reads with an access token that can't change anything.

Everything else works as it does on Tailscale: the agent, SSH access with Bield's key, terminals, files, Docker, checks and alerts. This page covers setting it up, who can sign in, and what differs.

## Set it up

### 1. Put Bield's machine on NetBird

[Install NetBird](https://docs.netbird.io/how-to/installation) on it and connect it. For a server, a setup key is the better way, since the login of a machine that someone signed in on can expire, and Bield's machine is then off the network:

```sh
sudo netbird up --setup-key <key>
```

For your own server, add `--management-url https://netbird.example.com`.

Your policies have to let people's devices reach this machine, on TCP port 4700 and on the [ports for VS Code](vscode.md), and this machine reach the others, with ICMP for the round-trip times. NetBird's default policy allows all of it.

Don't run NetBird and Tailscale on one machine. Both use addresses in 100.64.0.0/10, and Tailscale's firewall rules drop the ones that come in through NetBird.

### 2. Make a token that can only read

In NetBird's dashboard, under **Users > Service Users** (**Team > Service Users** in older versions), make a service user with the **Auditor** role, and then an access token for it. An auditor can read the account and change nothing. Don't use a token of your own: it can do whatever you can.

Tokens expire. When this one does, Bield says so on the Overview, and keeps showing the last devices it knew until it gets a new one.

### 3. Start Bield

With the install script:

```sh
curl -fsSL https://raw.githubusercontent.com/manasseh-fikadu/bield/main/install.sh | sudo \
  BIELD_NETWORK=netbird \
  BIELD_NETBIRD_TOKEN=<token> \
  BIELD_ADMINS=alice@example.com \
  bash
```

For your own server, add `BIELD_NETBIRD_URL=https://netbird.example.com`. The script keeps the settings in `/etc/bield/bield.env`, which only root can read.

Or by hand:

```sh
export BIELD_NETBIRD_TOKEN=<token>
bield serve --network netbird --admins alice@example.com
```

`BIELD_ADMINS` takes the email addresses that people sign in to NetBird with. A machine that joined with a setup key belongs to no one, so without it Bield has no admin. [Admins and viewers](tailscale.md#admins-and-viewers) has the rest.

### 4. Let Bield read NetBird's peers

NetBird 0.83.0 and newer show their peers only to root and to the owner of NetBird's profile, and Bield runs as a user of its own. Make that user the owner:

```sh
sudo netbird profile claim default --owner bield
```

`netbird profile list` has the profile's name, if it isn't `default`. Bield waits for this and starts by itself. Until then, its log has the command with the right user in it:

```sh
journalctl -u bield -n 20
```

A profile has one owner, so whoever had it needs `sudo` for `netbird status -d` from then on. The owner can also connect and disconnect NetBird without root, and so could whoever breaks into Bield. What would give them more, such as turning on NetBird's SSH server, still takes root.

If NetBird's service runs with `--allow-group`, the `bield` user has to be in that group too.

Bield is then at `http://<machine>.<your NetBird domain>:4700`, from any device on the network that your policies let through. The log has the address.

## In Docker

The container needs the host's network, and the daemon's socket:

```yaml
services:
  bield:
    image: ghcr.io/manasseh-fikadu/bield:latest
    restart: unless-stopped
    network_mode: host
    pid: host
    environment:
      BIELD_NETWORK: netbird
      BIELD_NETBIRD_TOKEN: ${BIELD_NETBIRD_TOKEN}
      BIELD_NETBIRD_URL: ${BIELD_NETBIRD_URL:-}
      BIELD_ADMINS: ${BIELD_ADMINS:-}
    volumes:
      - bield-data:/data
      - /var/run/netbird.sock:/var/run/netbird.sock
    healthcheck:
      disable: true

volumes:
  bield-data:
```

Put the token in a `.env` file next to it. The container runs as the user `65532`, so claim the profile with `--owner uid:65532`. NetBird makes a new socket each time it starts, and the container keeps the old one, so after NetBird restarts, run `docker compose restart bield`.

## Who can sign in

For each connection, Bield asks the NetBird on its machine which peer has that address, and looks up in the management API which user the peer belongs to. Nobody types a password, and nothing in a request can claim to be someone else.

| The device | What Bield makes of it |
| --- | --- |
| Someone signed in to NetBird on it | That person, by their email address. If NetBird has no email address for them, by their NetBird user ID. |
| It joined with a setup key | Belongs to no one, like a tagged node on a tailnet, so it never has a role. Give a program on it an [API token](cli.md#api-tokens). |
| Its user is blocked, or waits for approval | Nobody |
| Its login expired | Refused |
| Bield's own machine | Nobody, since any program on it could be asking. Open Bield from another device. |

- Bield trusts the email addresses that NetBird reports, and so whoever runs your NetBird and its identity provider. If two people in the account have the same address, which can happen with several identity providers, Bield signs in neither, and its log says so.
- Someone new can sign in within seconds of joining. When you block or delete a user, Bield notices within half a minute.
- While the management API is down, people Bield already knows can still sign in. It can take a few seconds, since NetBird answers Bield more slowly then, and Bield never goes by an old answer to say who someone is.
- [OpenID Connect sign-in](configuration.md#openid-connect) works as well, and is separate from NetBird's own login. In `BIELD_AUTH_MODE`, `tailscale` stands for NetBird here.

## Groups

Bield shows a machine's NetBird groups where it shows tags on a tailnet, and you can filter the devices by them. It leaves out `All`, which every peer is in.

A group says nothing about who a machine belongs to. On a tailnet, a tag takes a machine away from its user. On NetBird, a laptop in the group `servers` is still its user's, and that user can sign in from it.

For [Prometheus](configuration.md#who-can-scrape-bield), `BIELD_METRICS_AUTH=netbird` goes by the peer, and `BIELD_METRICS_AUTH_TAGS` takes the names of groups. A group only counts for a peer that joined with a setup key. For someone's own machine, use `BIELD_METRICS_AUTH_LOGINS`.

## HTTPS

NetBird doesn't issue certificates for its names, so by default Bield serves plain HTTP. WireGuard encrypts it between the two machines, but browsers don't know that, and call the page insecure. They turn off some features there:

- parts of VS Code, such as webviews and the clipboard
- copying from the terminal with Ctrl+Shift+C
- decoding H.264 video, which [KDE desktops on Wayland](desktop.md#wayland) need and GNOME ones look best with

To get them back, [use a certificate of your own](tailscale.md#use-your-own-certificate) for the machine's NetBird name. Set `BIELD_TLS_CERT_FILE` and `BIELD_TLS_KEY_FILE`. Agents that enrolled before that keep sending to the `http://` address and stop reporting, so change `SERVER_URL` in their settings to the `https://` one, or enroll them again.

## What differs from Tailscale

| | Tailscale | NetBird |
| --- | --- | --- |
| How Bield joins | As a machine of its own, or through its machine's Tailscale | Only through its machine's NetBird |
| Path to a device | Direct, a DERP relay or a peer relay | Direct, one of NetBird's relays, or no connection |
| Round-trip time | A Tailscale ping, which policies don't block | An ICMP ping, which a policy has to allow |
| Relays | The nearest DERP region and its latency | How many of NetBird's relay servers answer |
| Peer relays | Bield suggests one | Not on NetBird |
| SSH without a key | Tailscale SSH | Not on NetBird. Use [Bield's key](ssh.md#setting-up-bields-key). |
| Key expiry | Shown, with a warning before | Not shown |
| Tailscale client metrics | Optional | Not on NetBird |

- **No connection** means that NetBird has the device online but doesn't connect Bield's machine to it, mostly because no policy does. Bield still lists the device.
- NetBird connects to a device when there's traffic for it, and starts out through a relay. Bield pings each device every minute, which keeps the connections open.
- If NetBird's own SSH server is on for a machine (`--allow-server-ssh`), it takes over port 22 on the machine's NetBird address, and Bield's key doesn't work there. Turn it off, or have `sshd` listen on another port and set that port in Bield.

## NetBird Cloud and your own server

Bield uses the same management API on both.

| | NetBird Cloud | Your own |
| --- | --- | --- |
| `BIELD_NETBIRD_URL` | Leave it out | The address in `netbird status -d` after `Management:`, without a path |
| Names | `<machine>.netbird.cloud` | `<machine>.netbird.selfhosted`, unless you changed the domain |
| HTTPS to the API | Always | Yours to set up. Over `http://`, the token can be read on the way, and Bield's log warns about it. |

Bield reads the lists of peers and users about twice a minute, however many people have it open. When someone it doesn't know yet opens it, it reads them again at once.

It was tried against NetBird 0.86.0 on a server of its own: with a service user's auditor token, people who signed in, machines that joined with a setup key, direct and relayed paths, an agent, OpenID Connect sign-in over HTTPS, a policy that cuts a machine off, and the server going away and coming back.

It was tried on NetBird Cloud as well, with NetBird 0.85.2 and 0.86.0: with an auditor token, someone who signed in with Google, machines that joined with a setup key, direct and relayed paths, IPv4 and IPv6, a machine that NetBird had put to sleep, a wrong token, and the management API going away and coming back. So were the install script on Debian 13, with an upgrade and a restart of the machine, an agent, and OpenID Connect sign-in.

## When something's wrong

Bield's log and the Overview say which half has the problem.

| Message | What to do |
| --- | --- |
| `NetBird only shows its peers to root and the owner of its profile` | Run the command in the message ([step 4](#4-let-bield-read-netbirds-peers)). |
| `NetBird isn't running on this machine` | Start it with `sudo netbird service start`. In Docker, restart Bield too. |
| `NetBird on this machine has to log in again` | Run `sudo netbird up`. |
| `refused the token in BIELD_NETBIRD_TOKEN` | The token is wrong, expired or deleted. Make a new one, put it in `/etc/bield/bield.env`, and restart Bield. |
| `the token … can't see this machine in NetBird` | The token is from another account than the machine is in. |
| `uses the management server …, but BIELD_NETBIRD_URL is …` | Set `BIELD_NETBIRD_URL` to the server that the machine uses. |
| `NetBird has a connection to it, but it doesn't answer ICMP pings` | On the device's page in the debug info. Allow ICMP from Bield's machine in a policy, or in the device's firewall. |
