# Sign in to Bield with Tinyauth

[Tinyauth](https://github.com/tinyauthapp/tinyauth) is a small login server that you run yourself. It works as an OpenID Connect provider, so people can sign in to Bield with their Tinyauth username and password instead of their Tailscale identity. Bield still joins your tailnet as before.

This guide was written for Tinyauth 5.2.0 and needs Bield 0.14.0 or newer.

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

## 2. Set up Bield

Add these to Bield's environment. With the install script, that's `/etc/bield/bield.env`.

```sh
BIELD_AUTH_MODE=oidc
BIELD_OIDC_PUBLIC_URL=https://bield.example.org
BIELD_OIDC_ISSUER=https://auth.example.org
BIELD_OIDC_CLIENT_ID=<client ID>
BIELD_OIDC_CLIENT_SECRET=<client secret>
BIELD_OIDC_TOKEN_ENCRYPTION_KEY=<output of: openssl rand -base64 32>
```

The other settings are in the [configuration reference](configuration.md#openid-connect). To keep Tailscale sign-in as well, use `BIELD_AUTH_MODE=both`, and read there which address the proxy must use.

## 3. Choose who gets in

Restart Bield and have each person open `https://bield.example.org` and sign in. Tinyauth asks for the username and password, and then whether to continue to Bield. They see "access denied", because nobody has a role yet, with their subject ID below it. That's the `sub` in Tinyauth's tokens, and Bield gives roles by it.

Start with yourself, and add the IDs that people send you to Bield's environment:

```sh
BIELD_OIDC_ADMIN_SUBJECTS='["<alice's subject ID>"]'
BIELD_OIDC_VIEWER_SUBJECTS='["<bob's subject ID>"]'
```

Restart Bield again, and they can sign in.

> [!NOTE]
> A new username or a new client ID gives a person a new subject ID, and they lose their role in Bield until you add the new one.

## Use groups

Tinyauth only sends a person's groups to an app that asks for the `groups` scope. To give roles by group instead of by subject ID, have Bield ask for it:

```sh
BIELD_OIDC_EXTRA_SCOPES='["groups"]'
BIELD_OIDC_ADMIN_GROUPS='["<admin group>"]'
BIELD_OIDC_VIEWER_GROUPS='["<viewer group>"]'
```

Groups come from LDAP or from the OAuth provider that people sign in to Tinyauth with. People in `TINYAUTH_AUTH_USERS` have no groups, so keep their subject IDs in Bield's settings, or they lose their role. Take everyone else's out. Subject IDs keep working next to groups, so someone listed there keeps their role after they leave the group.

Someone who leaves a group keeps their role until their Bield session ends, because Tinyauth sends the groups from sign-in again each time Bield renews the session. With an OAuth provider, they keep it until they sign in to Tinyauth again too.

## How long a session lasts

Bield renews the session with Tinyauth in the background. A session ends when the first of these happens:

- `BIELD_OIDC_SESSION_TTL` has passed since sign-in. That's 24 hours unless you change it.
- Tinyauth's refresh token has expired because nobody used Bield for a while. The token lasts twice as long as `TINYAUTH_AUTH_SESSIONEXPIRY`, so 48 hours unless you change it.

Removing someone from Tinyauth stops new sign-ins, but it doesn't end the Bield session they have. To cut someone off at once, take their subject ID out of Bield's settings and restart Bield. If their role comes from a group, change `BIELD_OIDC_TOKEN_ENCRYPTION_KEY` and restart Bield instead, which signs everyone out. An admin's [API tokens](cli.md#api-tokens) keep working after that, so revoke those too.

## When something goes wrong

| What you see | What to do |
| --- | --- |
| "access denied" after signing in | The person has no role. Check that the subject ID on the page, or one of their groups, is in Bield's settings |
| "sign-in temporarily unavailable" | Bield can't reach Tinyauth, or doesn't trust its certificate. Look for `OIDC discovery unavailable` in Bield's log |
| "The provided redirect URI is not trusted" | The callback address in Tinyauth has to be exactly `BIELD_OIDC_PUBLIC_URL` with `/auth/oidc/callback` after it |
