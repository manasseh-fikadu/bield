# Sign in with Authelia, authentik and others

Bield works with any OpenID Connect provider that gives it a refresh token and puts people's groups in the ID token. This page has the settings for [Authelia](#authelia) and [authentik](#authentik), and [what to set up in any other](#another-provider). [Tinyauth](tinyauth.md) has a guide of its own.

It was followed with Authelia 4.39.28, authentik 2026.11.1 and Bield 0.14.0-rc.2.

## What you need

- **Your provider over HTTPS**, such as `https://auth.example.org`, at an address that Bield's machine can reach, with a certificate it trusts.
- **An HTTPS address for Bield**, such as `https://bield.example.org`, served by a [reverse proxy](configuration.md#a-reverse-proxy-outside-the-tailnet), or by Bield itself on your tailnet.
- **A group for Bield's admins**, and one for its viewers if you want any. The examples call them `bield-admins` and `bield-viewers`.

The settings for Bield go into its environment. With the install script, that's `/etc/bield/bield.env`. Restart Bield after changing them. To keep Tailscale sign-in as well, use `BIELD_AUTH_MODE=both`, and read in the [configuration reference](configuration.md#openid-connect) which address the proxy must use.

## Authelia

### Add Bield to Authelia

This needs a working [OpenID Connect provider](https://www.authelia.com/configuration/identity-providers/openid-connect/provider/) in Authelia, with its `hmac_secret` and `jwks`. Make a client secret for Bield:

```sh
docker run --rm ghcr.io/authelia/authelia:4.39.28 authelia crypto hash generate pbkdf2 --variant sha512 --random --random.length 72 --random.charset rfc3986
```

Bield gets the "Random Password", and Authelia gets the "Digest". Add the client to Authelia's `configuration.yml`:

```yaml
identity_providers:
  oidc:
    claims_policies:
      bield:
        id_token: [name, email, groups]
    clients:
      - client_id: bield
        client_name: Bield
        client_secret: '<digest>'
        authorization_policy: two_factor
        claims_policy: bield
        redirect_uris:
          - https://bield.example.org/auth/oidc/callback
        scopes: [openid, profile, email, groups, offline_access]
        response_types: [code]
        grant_types: [authorization_code, refresh_token]
```

The claims policy matters. Since version 4.39, Authelia leaves the name, email address and groups out of the ID token, which is where Bield reads them. Then restart Authelia.

`two_factor` asks for a second factor before anyone gets to Bield. Authelia tells people who haven't set one up to register a device first. Use `one_factor` if a password is enough.

### Set up Bield for Authelia

```sh
BIELD_AUTH_MODE=oidc
BIELD_OIDC_PUBLIC_URL=https://bield.example.org
BIELD_OIDC_ISSUER=https://auth.example.org
BIELD_OIDC_CLIENT_ID=bield
BIELD_OIDC_CLIENT_SECRET=<random password>
BIELD_OIDC_TOKEN_ENCRYPTION_KEY=<output of: openssl rand -base64 32>
BIELD_OIDC_OFFLINE_ACCESS_ENABLED=true
BIELD_OIDC_EXTRA_SCOPES='["groups"]'
BIELD_OIDC_ADMIN_GROUPS='["bield-admins"]'
BIELD_OIDC_VIEWER_GROUPS='["bield-viewers"]'
```

Authelia asks people to accept Bield's access each time they sign in to Bield. It always does that for an app that gets a refresh token.

### How long an Authelia session lasts

A session in Bield ends after `BIELD_OIDC_SESSION_TTL`, which is 24 hours unless you change it, or when Authelia's refresh token expires because nobody used Bield for a while. That's 90 minutes unless you change it. To make it longer, add a lifespan under `oidc`, and `lifespan: bield` to the client:

```yaml
    lifespans:
      custom:
        bield: {access_token: 1h, id_token: 1h, refresh_token: 12h}
```

Someone who leaves a group, or who you disable in Authelia, keeps their role until their Bield session ends. Authelia sends the groups from sign-in again each time Bield renews the session. To cut someone off at once, change `BIELD_OIDC_TOKEN_ENCRYPTION_KEY` and restart Bield, which signs everyone out.

## authentik

### Add Bield to authentik

In authentik's admin interface, open **Applications**, then **Applications**, and press **New Application**.

1. Name it `Bield`. authentik makes the slug `bield` from that, which is part of the issuer below.
2. Choose **OAuth2/OpenID Provider**.
3. Choose an **Authorization Flow**. People see a consent page with either of authentik's own two, because Bield asks for it.
4. Copy the **Client ID** and the **Client Secret**.
5. Under **Redirect URIs/Origins**, press **Add entry**, leave it on **Strict** and **Authorization**, and enter `https://bield.example.org/auth/oidc/callback`.
6. Open **Advanced protocol settings** and add `authentik default OAuth Mapping: OpenID 'offline_access'` to **Selected Scopes**. Without it, Bield gets no refresh token.
7. Press **Next** until you can press **Create Application**.

Leave the rest as it is. Bield needs the **Signing Key** and **Include claims in id_token**, which are both set in a new provider, and it needs **Encryption Key** to stay empty.

### Set up Bield for authentik

```sh
BIELD_AUTH_MODE=oidc
BIELD_OIDC_PUBLIC_URL=https://bield.example.org
BIELD_OIDC_ISSUER=https://auth.example.org/application/o/bield/
BIELD_OIDC_CLIENT_ID=<client ID>
BIELD_OIDC_CLIENT_SECRET=<client secret>
BIELD_OIDC_TOKEN_ENCRYPTION_KEY=<output of: openssl rand -base64 32>
BIELD_OIDC_OFFLINE_ACCESS_ENABLED=true
BIELD_OIDC_ADMIN_GROUPS='["bield-admins"]'
BIELD_OIDC_VIEWER_GROUPS='["bield-viewers"]'
```

The issuer has the application's slug in it and ends in a slash. authentik sends groups with the `profile` scope, so Bield doesn't have to ask for another one.

### How long an authentik session lasts

A session in Bield ends after `BIELD_OIDC_SESSION_TTL`, which is 24 hours unless you change it.

Bield renews the session each time authentik's access token has expired, which is after 5 minutes unless you change **Access Token Validity**. Someone who leaves a group loses the role it gave them at the next renewal. If you deactivate someone in authentik, their session ends then.

## Another provider

Register Bield as a confidential client, and set these up:

- **The redirect URI** `https://bield.example.org/auth/oidc/callback`, exactly.
- **The authorization code and refresh token grants.** If the provider only gives a refresh token to apps that ask for `offline_access`, set `BIELD_OIDC_OFFLINE_ACCESS_ENABLED=true`.
- **Groups in the ID token.** Bield doesn't ask the UserInfo endpoint. If the claim isn't called `groups`, set `BIELD_OIDC_GROUPS_CLAIM`, and if it needs a scope of its own, set `BIELD_OIDC_EXTRA_SCOPES`.
- **ID tokens signed with a key pair**, such as RS256, and not encrypted.

The rest is in the [configuration reference](configuration.md#openid-connect).

## Give roles to people instead of groups

Without groups, you can list people by their subject ID, in `BIELD_OIDC_ADMIN_SUBJECTS` and `BIELD_OIDC_VIEWER_SUBJECTS`. Someone who signs in without a role sees theirs below "access denied", and can send it to you.

An Authelia subject ID is in Authelia's database, so people get new ones if you start over with an empty one.

An admin's [API tokens](cli.md#api-tokens) keep working after they lose their role, so revoke those too.

## MCP over HTTP

[MCP over HTTP](mcp.md#streamable-http) works with both, after some more setup in the provider. It's separate from signing in to the dashboard, and it's off unless you set `BIELD_MCP_ENABLED=true`.

`bield mcp`, which runs next to the agent, doesn't use the provider. With `BIELD_AUTH_MODE=oidc`, give it an [API token](cli.md#api-tokens) made in Bield's settings.

### MCP with Authelia

This needs Bield 0.14.0. Add a claims policy, a scope and a public client next to the ones you have in Authelia's `configuration.yml`, with Bield's address as the `audience`:

```yaml
identity_providers:
  oidc:
    claims_policies:
      bield-mcp:
        access_token: [name, groups]
    scopes:
      'bield:read':
        claims: [name, groups]
    clients:
      - client_id: bield-mcp
        client_name: Bield MCP
        public: true
        authorization_policy: two_factor
        claims_policy: bield-mcp
        require_pkce: true
        redirect_uris:
          - http://localhost:8765/callback
        audience:
          - https://bield.example.org/mcp
        scopes: ['bield:read', offline_access]
        response_types: [code]
        grant_types: [authorization_code, refresh_token]
        access_token_signed_response_alg: RS256
        token_endpoint_auth_method: none
```

The redirect URI is your MCP client's callback address. For Claude Code that's `http://localhost:8765/callback`, with any free port. Restart Authelia, then add Bield to the client, which opens the browser to sign in:

```sh
claude mcp add --transport http --client-id bield-mcp --callback-port 8765 bield https://bield.example.org/mcp
claude mcp login bield
```

For the [admin tools](mcp.md#optional-admin-tools), add `'bield:write': {claims: []}` under Authelia's `scopes`, and `'bield:write'` to the client's.

### MCP with authentik

authentik gives every application its own issuer, and Bield only accepts one. So MCP clients have to use Bield's own application, with its client secret. Only put that secret on machines you trust.

1. Open **Customization**, then **Property Mappings**, and press **New Property Mapping**. Choose **Scope Mapping**.
2. Give it a name such as `Bield MCP`, enter `bield:read` as the **Scope name**, and this as the **Expression**, with Bield's address:

   ```python
   return {
       "aud": "https://bield.example.org/mcp",
       "typ": "Bearer",
       "name": request.user.name,
       "groups": [group.name for group in request.user.groups.all()],
   }
   ```

3. Open **Applications**, then **Providers**, and edit Bield's provider. Add your MCP client's callback address to the redirect URIs. For Claude Code that's `http://localhost:8765/callback`, with any free port.
4. Under **Advanced protocol settings**, add the new mapping to **Selected Scopes**.

Then add Bield to the client. Claude Code asks for the client secret, and opens the browser to sign in:

```sh
claude mcp add --transport http --client-id <client ID> --client-secret \
  --callback-port 8765 bield https://bield.example.org/mcp
claude mcp login bield
```

For the [admin tools](mcp.md#optional-admin-tools), add a second scope mapping for `bield:write` with the expression `return {}`.

## When something goes wrong

| What you see | What to do |
| --- | --- |
| "access denied" after signing in | The person has no role. Check that they're in one of the groups in Bield's settings. With Authelia, check that the client has the `claims_policy` |
| "OIDC requires a refresh token and a bearer access token with an expiry" | The provider gave Bield no refresh token. Set `BIELD_OIDC_OFFLINE_ACCESS_ENABLED=true`, and allow `offline_access` in the provider |
| "sign-in temporarily unavailable" | Bield can't reach the provider, doesn't trust its certificate, or has the wrong issuer. Look for `OIDC discovery unavailable` in Bield's log. With authentik, check the slash at the end |
| "Sign-in failed" | The provider refused the request, or Bield can't check its ID token. With Authelia, check that the client's `scopes` has all five. With authentik, check that the provider has a **Signing Key** |
| Bield shows `oidc:` and a long code instead of a name | The ID token has no name. With Authelia, check that the client has the `claims_policy` |
