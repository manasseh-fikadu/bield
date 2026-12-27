# Bield behind Cloudflare Tunnel

[Cloudflare Tunnel](https://developers.cloudflare.com/tunnel/) opens a web app to the internet through a small program, `cloudflared`, that you run next to it. With it you can open Bield from a browser that isn't on your tailnet, without opening a port on Bield's machine. Bield still joins the tailnet, and reaches your machines there.

This guide was followed with cloudflared 2026.12.2 and Bield 0.13.0-rc.2 on Cloudflare's Free plan, with `cloudflared` on Bield's machine.

> [!WARNING]
> This puts Bield's sign-in page on the internet, and an admin of Bield can open a shell on your machines. Everything you do in Bield, terminals and files included, also passes through Cloudflare unencrypted, because that's where HTTPS ends. If you don't want that, stay on the tailnet, or use a proxy you run yourself, such as [Pangolin](pangolin.md).

## What you need

- **A domain on Cloudflare**, with Cloudflare as its DNS. Give Bield a name one level below it, such as `bield.example.org`. Cloudflare's free certificate doesn't cover deeper ones, such as `bield.home.example.org`.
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

`BIELD_HTTP_LISTEN` is the address `cloudflared` connects to. It only takes OpenID Connect sign-ins, whatever the mode. Never point the tunnel at Bield's tailnet address or at port 4700 instead:

- **On the tailnet address**, Tailscale sees the machine `cloudflared` runs on and not the person behind it. With Tailscale sign-in, anyone who comes through could get that machine's access.
- **On port 4700** in embedded mode, there's the setup page, where anyone could add Bield to their own tailnet until it has joined yours.

To keep signing in with Tailscale on the tailnet, use `BIELD_AUTH_MODE=both`. The tunnel's address still only takes OpenID Connect.

## 2. Force HTTPS

In Cloudflare, open your domain, go to **SSL/TLS** > **Edge Certificates** and turn on **Always Use HTTPS**. Cloudflare then redirects `http://` to `https://`. Without it, Cloudflare passes requests to `http://bield.example.org` on to Bield, unencrypted between the browser and Cloudflare.

The setting applies to the whole domain. To turn it on for Bield alone, add a page rule instead, under **Rules** > **Page Rules**, for `http://bield.example.org/*` with the setting **Always Use HTTPS**.

In scripts, always use the `https://` address. The redirect comes after the first request, so an [API token](cli.md#api-tokens) sent to `http://` has already crossed the internet unencrypted.

## 3. Decide on Cloudflare Access

[Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/access-controls/) can ask for a Cloudflare login before anyone reaches Bield. You can use it as a second check, or leave it out and rely on Bield's sign-in.

| | With Access | Without Access |
| --- | --- | --- |
| In a browser | Sign in to Cloudflare, then to Bield | Sign in to Bield |
| Who can reach Bield's sign-in page | People your Access policy allows | Everyone on the internet |
| The [command line](cli.md) at the public address | Blocked by Access | Works |
| [API tokens](cli.md#api-tokens) and [`/v1`](inference.md) at the public address | Only with an Access service token as well | Work |

Use it unless you need the command line from outside the tailnet. On the tailnet they work either way, at Bield's tailnet address.

To add it, do this before you publish Bield, so its sign-in page is never open to everyone:

1. In **Zero Trust**, go to **Access controls** > **Applications** and press **Create new application**.
2. Choose **Self-hosted and private** and continue.
3. Enter the subdomain and domain from `BIELD_OIDC_PUBLIC_URL`, and leave the path empty.
4. Under **Access policies**, press **Create new policy**. Choose **Emails**, enter the addresses of the people who use Bield, give the policy a name, keep the action **Allow** and press **Save policy**.
5. Give the application a name. **Session Duration** is how long people stay signed in to Cloudflare, 24 hours unless you change it.
6. Press **Create**.

For a script, create a service token under **Access controls** > **Service credentials**, and add a policy with the action **Service Auth** for it. The script then sends the token's `CF-Access-Client-Id` and `CF-Access-Client-Secret` headers next to Bield's own `Authorization` header. The `bield` command can't send them.

## 4. Create the tunnel

1. In Cloudflare, go to **Networking** > **Tunnels**, press **Create Tunnel** and give it a name.
2. Choose the operating system of Bield's machine, and run the commands for installing `cloudflared` and for installing it as a service there. On Linux, the second is `sudo cloudflared service install <tunnel token>`, which keeps `cloudflared` running after a restart. You don't need the command below it that runs the tunnel by hand.
3. When the page shows that the tunnel is connected, press **Continue**. Open the tunnel from the list, go to its **Routes** tab, press **Add route** and choose **Published application**.
4. Pick the subdomain and domain from `BIELD_OIDC_PUBLIC_URL`, and enter `http://127.0.0.1:8080` as the **Service URL**.
5. Press **Add route**. Cloudflare adds the DNS record itself.

Leave **HTTP Host Header** empty, under **Additional application settings** > **HTTP**, since Bield only answers to its public name.

If Bield runs in Docker, run `cloudflared` in a container that shares Bield's network, so `127.0.0.1` means the same to both:

```yaml
  cloudflared:
    image: cloudflare/cloudflared
    restart: unless-stopped
    command: tunnel --no-autoupdate run
    network_mode: service:bield
    environment:
      TUNNEL_TOKEN: <tunnel token>
```

When you recreate Bield's container, recreate this one too.

## What works, and what doesn't

These are the same with and without Access.

| | |
| --- | --- |
| Live dashboard, terminals, desktops | Work, and stay connected |
| Uploads | Up to 100 MiB a file on Cloudflare's Free and Pro plans, and more on the [bigger ones](https://developers.cloudflare.com/cache/concepts/default-cache-behavior/). Bield itself takes 10 GiB, so upload bigger files over the tailnet |
| Sign-in limits | Each person has their own. Cloudflare adds the visitor's address to an `X-Forwarded-For` they made up, instead of replacing it. Bield ignores a header with more than one address, so those requests share one limit, and nobody can use up someone else's |
| [Agents](agent.md) | Stay on the tailnet. Bield puts its tailnet address in their install command |
| [VS Code](vscode.md) | Only on the tailnet. Each editor has a port of its own, and a tunnel sends every port of a name to the same place, so `BIELD_EDITOR_PORTS` doesn't help. Use `BIELD_AUTH_MODE=both`, and open Bield at its tailnet address with Tailscale sign-in |

## When something goes wrong

| What you see | What to do |
| --- | --- |
| "The proxy in front of Bield doesn't take files this big", or "The upload stopped partway" after about a minute | The file is over 100 MiB, and Cloudflare refused it. Upload it over the tailnet. Chrome and Edge may send the whole file before they say so. Older versions of Bield stop at about 2 MB and show no error |
| "a proxy in front of Bield refused this because it's too large" from `bield`, or "413 Payload Too Large" in a script | The same |
| An upload under 100 MiB fails partway | Bield's machine took it in too slowly, and Cloudflare gave up. Try again, or upload it over the tailnet |
| "a web page answered instead of Bield" from `bield`, or a script gets a redirect to `cloudflareaccess.com` | Access is on. Use the tailnet address, or a service token in a script. Older versions of `bield` say "invalid character '<'" |
| "Something went wrong" in Bield after it worked for a while | Your Access session ended. Reload the page and sign in again |
| "Use Bield's configured public URL" | The address isn't exactly `BIELD_OIDC_PUBLIC_URL`. Check the route's name, and that **HTTP Host Header** is empty |
