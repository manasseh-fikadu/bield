# Bield documentation

Start with the [README](../README.md) for what Bield is and a two-minute quickstart. These pages go deeper. The [website](https://manasseh-fikadu.github.io/bield/) has a demo you can click through without installing anything.

## Set up

| Page | What's in it |
| --- | --- |
| [Installing Bield](install.md) | The install script, release archives, and the options for each |
| [Bield in Docker](docker.md) | Compose files, data, the Docker socket, measuring the host |
| [Bield and Tailscale](tailscale.md) | Embedded and host mode, HTTPS, the tailnet policy, signing in, admins and viewers |
| [Bield and Headscale](headscale.md) | Running Bield against a Headscale server |
| [Bield and NetBird](netbird.md) | Running Bield on a NetBird network, in NetBird Cloud or on your own server |
| [Bield behind Pangolin](pangolin.md) | Opening Bield from outside the tailnet through your own Pangolin server |
| [Bield behind Cloudflare Tunnel](cloudflare-tunnel.md) | Opening Bield from outside the tailnet through Cloudflare, with or without Cloudflare Access |
| [Demo mode](demo.md) | A made-up tailnet to try Bield without one |

## Sign in

By default, people sign in with their Tailscale or NetBird identity. To use a login server of your own instead:

| Page | What's in it |
| --- | --- |
| [Sign in with Tinyauth](tinyauth.md) | A small login server you run yourself: the client, roles, groups, sessions |
| [Authelia, authentik and others](openid-providers.md) | The same for Authelia and authentik, and what to set up in any other OpenID Connect provider |

## Use it

| Page | What's in it |
| --- | --- |
| [A tour of Bield](pages.md) | What each page does |
| [The agent](agent.md) | Per-machine metrics: what it sends, how to install, update, revoke and remove it |
| [Metrics from node_exporter](node-exporter.md) | CPU, memory, disks and network from a node_exporter that already runs on a machine, without the agent |
| [AI usage](coding.md) | Tokens, estimated cost and limits of Claude Code, Codex, OpenCode, Pi and other AI tools, per machine |
| [Threads](threads.md) | The live sessions of those tools, which ones wait on you, opening and stopping them |
| [Local inference](inference.md) | The model runners on your machines, such as Ollama and vLLM, and using their models through Bield's OpenAI-compatible `/v1` |
| [SSH access, terminals and files](ssh.md) | Setting up Bield's key or Tailscale SSH, the terminal, the file manager |
| [VS Code in the browser](vscode.md) | code-server on a machine, opened from Bield: installing, opening, ports, extensions, who can use it |
| [Desktops in the browser](desktop.md) | A Linux machine's X11 screen as video, or through x11vnc over SSH: installing it, turning it on, limits, what listens where |
| [The command line](cli.md) | `bield devices`, `bield alerts ack` and the rest, for people, scripts and AI agents |
| [MCP server](mcp.md) | `bield mcp`: typed tools for Claude Code, Codex and Cursor, read-only by default |
| [Notifications](notifications.md) | ntfy, Pushover, Telegram, email, Discord, Slack and webhooks, and when they fire |
| [Bield Cloud](cloud.md) | The optional add-on that tells you when Bield itself goes down: linking, unlinking and exactly what is sent |
| [Settings](settings.md) | Every setting on the Settings page, with defaults and limits |

## Run it

| Page | What's in it |
| --- | --- |
| [Configuration reference](configuration.md) | Every flag and environment variable, the data directory |
| [Upgrading, backups and rolling back](upgrading.md) | Upgrading, `bield backup`, restoring, going back a version |
| [Uninstalling](uninstalling.md) | Removing Bield, its node, its key and the agents |
| [FAQ](faq.md) | Common questions and what to check when something doesn't work |
| [Benchmarks](benchmark.md) | What Bield costs with 200 devices and 90 days of history, and how to track it with `make perf` |

What changed in each release is in the [changelog](../CHANGELOG.md). The threat model and how to report a vulnerability are in [SECURITY.md](../SECURITY.md). To work on Bield, see [CONTRIBUTING.md](../CONTRIBUTING.md).
