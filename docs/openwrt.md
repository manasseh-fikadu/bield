# OpenWrt routers

Report CPU, memory, storage, uptime and traffic to Bield. For SSH, install **bield-agent** alone. For web configuration and live status, add **luci-app-bield**. Both paths use the same service.

The packages work on OpenWrt with `opkg`, including GL.iNet firmware that uses it. Routers using `apk` need a different package format. The router runs a BusyBox shell script under procd. It reports system metrics only. Process details, coding sessions and local model discovery are unavailable.

## Before you start

- Connect the router itself to Tailscale. Check that it appears in Bield and can reach the hub over `tailscale0`.
- In **Bield → Agents → Add agent**, copy the Linux install command. Use a fresh command for each router. Paste it only into the enrollment prompt or form. The agent reads the URL and one-time code without running the command. Keep the command private.
- Use the router's package sources. Stop if space is low or dependencies are missing. Avoid forcing installation.

## Download the packages

From the [Bield release](https://github.com/manasseh-fikadu/bield/releases) you want, download `bield-agent.ipk` and, for the web interface, `luci-app-bield.ipk`. They work across CPU architectures. To [verify where the files came from](install.md#checking-where-a-release-came-from), run these commands on your computer for the files you downloaded.

```sh
gh attestation verify bield-agent.ipk --repo manasseh-fikadu/bield
gh attestation verify luci-app-bield.ipk --repo manasseh-fikadu/bield
```

Check the release workflow and tag match the version you chose. The IPKs and their separate `openwrt-checksums.txt` appear after the main downloads. Install only verified packages. No new package feed or signing key is needed.

## Install with LuCI

1. Open LuCI. On GL.iNet, go to [System → Advanced Settings → Go To LuCI](https://docs.gl-inet.com/router/en/4/interface_guide/advanced_settings/). Sign in as an administrator.
2. Under **System → Software**, select **Update lists**, then **Upload Package**. Install `bield-agent.ipk` first, then `luci-app-bield.ipk`. If your firmware lacks the upload control, use the SSH steps below to install both.
3. Refresh LuCI and open **Services → Bield**. Under **Connect this router**, paste the full command into **Install command**.
4. Review the **Hub URL** and masked **Enrollment code**. Edit either field if needed, choose **Enroll and start**, then confirm the trusted hub address. You can change reporting settings after enrollment.
5. Look for **Running**, **Accepted** and an advancing **Last accepted heartbeat**. The page refreshes every five seconds. Confirm the correct router is reporting in Bield.

## Install over SSH

On your computer, open a terminal in the IPK folder. Replace `router` with the router's address and check its SSH host key.

```sh
scp -O bield-agent.ipk root@router:/tmp/
ssh root@router
```

For optional web management, also copy the LuCI IPK before connecting. On the router, run

```sh
opkg update
opkg install /tmp/bield-agent.ipk
bield-agent enroll
```

At the hidden prompt, paste the full Linux command and press Enter. Check the displayed hub address and type `y` to enroll. Pressing Enter at confirmation cancels without sending the code.

Wait a few seconds, then run `bield-agent status`. Look for `"result": "Accepted"` and check the router on Bield's Agents page. Reporting resumes automatically after reboot.

To add the web interface from SSH, run `opkg install /tmp/luci-app-bield.ipk`. Open **Services → Bield**. The page uses the same settings and enrollment.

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

Updates are manual. Download and verify the newer IPKs and install them over the existing packages, agent first, then LuCI if installed. Use **System → Software → Upload Package** or copy the files to `/tmp` and repeat the `opkg install` commands. Leave the router enrolled. Its settings and credential survive the update.

Run `opkg list-installed | grep bield` to check the package versions and `bield-agent status` to check that heartbeats resume. The package version follows the Bield release tag. The agent version shown in Bield can stay the same. Use the IPKs for updates even if Bield offers a Linux install command.

To remove the agent, choose **Unenroll** in LuCI or run `bield-agent unenroll`. Remove `luci-app-bield` first if installed, then `bield-agent`, using **System → Software** or `opkg remove PACKAGE`. If the hub is unreachable, revoke the router's agent in Bield before removing the package.
