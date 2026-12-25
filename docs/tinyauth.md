# Sign in to Bield with Tinyauth

[Tinyauth](https://github.com/tinyauthapp/tinyauth) is a small login server that you run yourself. It works as an OpenID Connect provider, so people can sign in to Bield with their Tinyauth username and password instead of their Tailscale identity. Bield still joins your tailnet as before.

This guide was followed with Tinyauth 5.2.0 and Bield 0.13.0-rc.2.

## What you need

- **Tinyauth over HTTPS**, such as `https://auth.example.org`. It has to be on HTTPS to work as an OpenID Connect provider.
- **An HTTPS address for Bield**, such as `https://bield.example.org`, served by a [reverse proxy](configuration.md#a-reverse-proxy-outside-the-tailnet), or by Bield itself on your tailnet.
- **A connection from Bield to Tinyauth's address**, with a certificate that Bield's machine trusts.

## 1. Add Bield to Tinyauth

Make a client ID and secret for Bield:

```sh
docker run --rm ghcr.io/tinyauthapp/tinyauth:v5 oidc create bield
```

Add them to Tinyauth's environment, with Bield's callback address:

```sh
TINYAUTH_APPURL=https://auth.example.org
TINYAUTH_OIDC_PRIVATEKEYPATH=/data/oidc_key.pem
TINYAUTH_OIDC_PUBLICKEYPATH=/data/oidc_key.pub
TINYAUTH_OIDC_CLIENTS_BIELD_CLIENTID=<client ID>
TINYAUTH_OIDC_CLIENTS_BIELD_CLIENTSECRET=<client secret>
TINYAUTH_OIDC_CLIENTS_BIELD_TRUSTEDREDIRECTURIS=https://bield.example.org/auth/oidc/callback
TINYAUTH_OIDC_CLIENTS_BIELD_NAME=Bield
```

Keep Tinyauth's `/data` on a volume, since its signing key and its sessions are in there. Then restart Tinyauth.

## 2. Work out who gets in

Bield gives roles by a person's subject ID, the `sub` in Tinyauth's tokens. Tinyauth doesn't show it, but it makes it from the username and the client ID, so you can work it out. For the user `alice` in `TINYAUTH_AUTH_USERS`:

```sh
python3 -c 'import sys, uuid; print(uuid.uuid5(uuid.NAMESPACE_URL, ":".join(sys.argv[1:])))' alice <client ID>
```

Do this for each person. Someone with no role sees "access denied" after they sign in.

> [!NOTE]
> A new username or a new client ID gives a person a new subject ID, and they lose their role in Bield until you add the new one.

## 3. Set up Bield

Add these to Bield's environment. With the install script, that's `/etc/bield/bield.env`.

```sh
BIELD_AUTH_MODE=oidc
BIELD_OIDC_PUBLIC_URL=https://bield.example.org
BIELD_OIDC_ISSUER=https://auth.example.org
BIELD_OIDC_CLIENT_ID=<client ID>
BIELD_OIDC_CLIENT_SECRET=<client secret>
BIELD_OIDC_TOKEN_ENCRYPTION_KEY=<output of: openssl rand -base64 32>
BIELD_OIDC_ADMIN_SUBJECTS='["<alice's subject ID>"]'
BIELD_OIDC_VIEWER_SUBJECTS='["<bob's subject ID>"]'
```

Restart Bield and open `https://bield.example.org`. Tinyauth asks for the username and password, and then whether to continue to Bield.

The other settings are in the [configuration reference](configuration.md#openid-connect). To keep Tailscale sign-in as well, use `BIELD_AUTH_MODE=both`, and read there which address the proxy must use.

## Groups don't work yet

Leave `BIELD_OIDC_ADMIN_GROUPS` and `BIELD_OIDC_VIEWER_GROUPS` unset. Tinyauth only sends a person's groups to an app that asks for the `groups` scope, and Bield doesn't ask for it ([#329](https://github.com/manasseh-fikadu/bield/issues/329)), so a group matches nobody. Use subject IDs.

## How long a session lasts

Bield renews the session with Tinyauth in the background. A session ends when the first of these happens:

- `BIELD_OIDC_SESSION_TTL` has passed since sign-in. That's 24 hours unless you change it.
- Tinyauth's refresh token has expired because nobody used Bield for a while. The token lasts twice as long as `TINYAUTH_AUTH_SESSIONEXPIRY`, so 48 hours unless you change it.

Removing someone from Tinyauth stops new sign-ins, but it doesn't end the Bield session they have. To cut someone off at once, take their subject ID out of Bield's settings and restart Bield. An admin's [API tokens](cli.md#api-tokens) keep working after that, so revoke those too.

## When something goes wrong

| What you see | What to do |
| --- | --- |
| "access denied" after signing in | The person has no role. Check their subject ID, and that it's made from the client ID that Bield uses |
| "sign-in temporarily unavailable" | Bield can't reach Tinyauth, or doesn't trust its certificate. Look for `OIDC discovery unavailable` in Bield's log |
| "The provided redirect URI is not trusted" | The callback address in Tinyauth has to be exactly `BIELD_OIDC_PUBLIC_URL` with `/auth/oidc/callback` after it |
