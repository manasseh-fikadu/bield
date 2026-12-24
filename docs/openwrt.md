# OpenWrt routers

Report CPU, memory, storage, uptime and traffic to Bield. For SSH, install **bield-agent** alone. For web configuration and live status, add **luci-app-bield**. Both paths use the same service.

The router runs a BusyBox shell script under procd. It reports system metrics only. Process details, coding sessions and local model discovery are unavailable.

## Before you start

- Connect the router itself to Tailscale. Check that it appears in Bield and can reach the hub over `tailscale0`.
- In **Bield → Agents → Add agent**, copy the Linux install command. Use a fresh command for each router. Paste it only into the enrollment prompt or form. The agent reads the URL and one-time code without running the command. Keep the command private.
- Use the router's package sources. Stop if space is low or dependencies are missing. Avoid forcing installation.

## Download the packages

Use the package manager on the router to choose the files, especially on GL.iNet and other vendor firmware. Over SSH, run `command -v apk || command -v opkg`. Both formats work across CPU architectures.

| Package manager | Stock OpenWrt | Required | Optional web interface |
| --- | --- | --- | --- |
| `opkg` | Through 24.10 | `bield-agent.ipk` | `luci-app-bield.ipk` |
| `apk` | 25.12 and later | `bield-agent.apk` | `luci-app-bield.apk` |

Download the matching files from the same [Bield release](https://github.com/manasseh-fikadu/bield/releases). The four packages and `openwrt-checksums.txt` appear after the main downloads. On your computer, [verify the build attestation](install.md#checking-where-a-release-came-from) for each file you plan to install. For example, for an APK, run

```sh
gh attestation verify bield-agent.apk --repo manasseh-fikadu/bield
```

Check that the release workflow and tag match the version you chose. Stop if verification fails. The GitHub attestation is separate from OpenWrt's package signatures.

## Install the packages

**LuCI with opkg.** On GL.iNet, open [System → Advanced Settings → Go To LuCI](https://docs.gl-inet.com/router/en/4/interface_guide/advanced_settings/). Sign in as an administrator over a trusted HTTPS connection. Under **System → Software**, select **Update lists**, then **Upload Package**. Install `bield-agent.ipk` first, then `luci-app-bield.ipk`. Continue with [enrollment](#enroll-the-router).

**SSH with either package manager.** Use this for APK files, for a command-line installation or if LuCI lacks the upload control. On your computer, open a terminal in the download folder. Replace `router` with the router's address and check its SSH host key. For opkg, change `.apk` to `.ipk`. Skip the second line if you don't need LuCI.

```sh
scp -O bield-agent.apk root@router:/tmp/
scp -O luci-app-bield.apk root@router:/tmp/
ssh root@router
```

On the router, use the commands for **one** package manager. Skip the last command in either block for the agent alone.

With **opkg**, run

```sh
opkg update
opkg install /tmp/bield-agent.ipk
opkg install /tmp/luci-app-bield.ipk
```

With **apk**, install dependencies from the router's signed repositories first. For web management, make sure LuCI and rpcd are already installed. Only use `--allow-untrusted` with the local files you verified above. Keep `--no-network` so these commands cannot download additional packages.

```sh
apk update
apk add curl ca-bundle jsonfilter jshn uci ubus
apk --no-network add --allow-untrusted /tmp/bield-agent.apk
apk --no-network add --allow-untrusted /tmp/luci-app-bield.apk
```

## Enroll the router

Choose one method. Both use the same settings and enrollment.

**LuCI.** Refresh LuCI and open **Services → Bield** over HTTPS. Under **Connect this router**, paste the Linux command into **Install command**. Review the **Hub URL** and masked **Enrollment code**, edit either if needed, then choose **Enroll and start** and confirm the trusted hub address. Look for **Running**, **Accepted** and an advancing **Last accepted heartbeat**.

**SSH.** Run `bield-agent enroll`. At the hidden prompt, paste the full Linux command and press Enter. Check the displayed hub address and type `y` to enroll. Pressing Enter at confirmation cancels without sending the code. Wait a few seconds, then run `bield-agent status` and look for `"result": "Accepted"`.

Confirm the correct router is reporting in Bield. Reporting resumes automatically after reboot.

## If you only have a code

Choose **Enter details manually** in LuCI, or run `bield-agent configure http://bield:4700` with your own URL before `bield-agent enroll`. For automation, configure the trusted hub first and send the code on standard input over SSH without a terminal. Keep codes out of command arguments and shell history.

## Settings and troubleshooting

| Setting | What to enter |
| --- | --- |
| Hub URL | A trusted HTTP or HTTPS origin with no path. Unenroll before changing it. |
| Interval | 10–60 seconds, default 15. |
| Traffic device | Leave blank for the first IPv4 default route. For VPN or multi-WAN setups, choose a Linux device from `ip link` to measure its traffic. This setting does not change routing. |
| Enable reporting | Clear to pause. Re-enable to resume with the same enrollment. |

Over SSH, `bield-agent configure HUB [SECONDS [DEVICE [1|0]]]` replaces the settings. Omitted options use their defaults. For a 30-second interval on the default traffic device, run `bield-agent configure http://bield:4700 30 '' 1`. Use `0` at the end to pause.

- **Waiting for Tailscale** — Start Tailscale on the router and check for `tailscale0`.
- **Cannot reach hub** — Check the hub address, port, DNS, Tailscale access rules and firewall. For HTTPS, also check the router's clock and certificate trust.
- **Refused** — Check enrollment in Bield. The agent waits five minutes after a refusal. After correcting access, use `bield-agent --once` to retry immediately.
- **Check the data** — Run `bield-agent --print` to preview the payload locally without sending it. Only system metrics and device details are sent.

## Update or remove the agent

Updates are manual. Download and verify newer packages in the same format and repeat the installation steps, agent first, then LuCI if installed. Leave the router enrolled. Settings and credentials survive a package upgrade. A firmware upgrade that changes package managers is a separate operation.

Check versions with `opkg list-installed | grep bield` or `apk list --installed | grep bield`. The package version follows the release tag. The agent version in Bield can stay the same. Run `bield-agent status` to check that heartbeats resume.

To remove the agent, choose **Unenroll** in LuCI or run `bield-agent unenroll`. If the hub is unreachable, revoke the router's agent in Bield. Remove `luci-app-bield` first if installed, then `bield-agent`, using LuCI, `opkg remove PACKAGE` or `apk del PACKAGE`.
