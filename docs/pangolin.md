# Bield behind Pangolin

[Pangolin](https://github.com/fosrl/pangolin) is a reverse proxy with a tunnel that you run on a server of your own. With it you can open Bield from a browser that isn't on your tailnet, without opening a port on Bield's machine. Bield still joins the tailnet, and reaches your machines there.

This guide was followed with Pangolin 1.28.3 and Bield 0.13.0-rc.2, with Pangolin's site connector on Bield's machine.

> [!WARNING]
> This puts Bield's sign-in page on the internet, and an admin of Bield can open a shell on your machines. Everything you do in Bield, terminals and files included, also passes through your Pangolin server unencrypted, because that's where HTTPS ends. Only use a server you trust as much as Bield's own.

## What you need

- **A Pangolin server** with a domain, set up with [its own guide](https://docs.pangolin.net/self-host/quick-install).
- **An OpenID Connect provider** for signing in to Bield, such as [Tinyauth](tinyauth.md), or [Authelia, authentik or another](openid-providers.md).

## 1. Set up Bield

Register `https://bield.example.org/auth/oidc/callback` with your provider, and add these to Bield's environment. With the install script, that's `/etc/bield/bield.env`.

```sh
BIELD_HTTP_LISTEN=127.0.0.1:8080
BIELD_AUTH_MODE=oidc
BIELD_OIDC_PUBLIC_URL=https://bield.example.org
BIELD_OIDC_TRUSTED_PROXIES='["127.0.0.1"]'
```

Add your provider's settings and who gets which role, as in [OpenID Connect](configuration.md#openid-connect), then restart Bield.

`BIELD_HTTP_LISTEN` is the address Pangolin connects to. It only takes OpenID Connect sign-ins, whatever the mode. Never point Pangolin at Bield's tailnet address or at port 4700 instead:

- **On the tailnet address**, Tailscale sees Pangolin's connector and not the person behind it. With Tailscale sign-in, anyone who comes through could get that machine's access.
- **On port 4700** in embedded mode, there's the setup page, where anyone could add Bield to their own tailnet until it has joined yours.

To keep signing in with Tailscale on the tailnet, use `BIELD_AUTH_MODE=both`. Pangolin's address still only takes OpenID Connect.

## 2. Connect Bield's machine

In Pangolin, open **Sites** and press **Create Site**.

1. Choose **Pangolin Site** and give it a name.
2. Turn off **Accept Client Connections** and **Allow Pangolin SSH**. Bield needs neither, and they let people reach more of the machine than Bield.
3. Copy the command for your system. **Systemd Service** keeps the connector running after a restart.
4. Press **Create Site**, and run the command on Bield's machine.

If Bield runs in Docker, run the connector in a container that shares Bield's network, so `127.0.0.1` means the same to both:

```yaml
  pangolin-site:
    image: fosrl/pangolin-cli
    restart: unless-stopped
    command: up site --disable-clients --disable-ssh
    network_mode: service:bield
    environment:
      PANGOLIN_ENDPOINT: https://pangolin.example.org
      SITE_ID: <site ID>
      SITE_SECRET: <site secret>
```

When you recreate Bield's container, recreate this one too.

## 3. Publish Bield

Open **Public Resources** and create a resource.

1. Choose **HTTP(S)**, and the subdomain and domain from `BIELD_OIDC_PUBLIC_URL`.
2. Press **Add Target**, pick the site, and enter `http`, `127.0.0.1` and `8080`.
3. Press **Create Resource**.

Leave **Custom Host Header** empty, since Bield only answers to its public name.

## 4. Choose whether to keep Pangolin's login

A new resource asks for a Pangolin login first (**Platform SSO**, on the resource's **Authentication** tab). You can keep it on as a second check, or turn it off and rely on Bield's sign-in.

| | Pangolin's login on | Pangolin's login off |
| --- | --- | --- |
| In a browser | Sign in to Pangolin, then to Bield | Sign in to Bield |
| Who can reach Bield's sign-in page | People with access in Pangolin | Everyone on the internet |
| The [command line](cli.md), [API tokens](cli.md#api-tokens) and [`/v1`](inference.md) at the public address | Blocked by Pangolin | Work |

Keep it on unless you need those from outside the tailnet. On the tailnet they work either way, at Bield's tailnet address.

## What works, and what doesn't

| | |
| --- | --- |
| Live dashboard, terminals, desktops | Work, and stay connected |
| Uploads | A 2 GB file went through. An upload has to finish within 30 minutes, the `readTimeout` in the `traefik_config.yml` that Pangolin's guide gives you. For Bield's limit of 10 GiB, that takes about 50 Mbit/s |
| Sign-in limits | Each person has their own. Pangolin replaces `X-Forwarded-For`, so `BIELD_OIDC_TRUSTED_PROXIES` is safe to set here |
| [Agents](agent.md) | Stay on the tailnet. Bield puts its tailnet address in their install command |
| [VS Code](vscode.md) | Only on the tailnet. Each editor has a port of its own, from 4710 up, and this setup only publishes port 443. Use `BIELD_AUTH_MODE=both`, and open Bield at its tailnet address with Tailscale sign-in |

## When something goes wrong

| What you see | What to do |
| --- | --- |
| "Unauthorized" from a script, or `bield` can't read the answer | Pangolin's login is on. Use the tailnet address, or turn it off for this resource |
| "Bad Gateway" in the middle of an upload | It took longer than `readTimeout`. Raise it in `traefik_config.yml` and restart Traefik, or upload over the tailnet |
