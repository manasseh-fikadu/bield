# The agent

Tailscale tells Bield which machines exist, whether they're online, and how traffic reaches them. It says nothing about what a machine is doing. For that, a machine either runs Bield, or runs the agent.

The agent is one bash script, [`agent/agent.sh`](../agent/agent.sh), that sends a heartbeat to Bield every 15 seconds. It needs only `curl` and the tools every Linux or macOS system has, and it runs on macOS's bash 3.2. It's licensed under the [MIT License](../agent/LICENSE), so you can reuse it.

![The Agents page, with a reporting agent on most machines](images/agents.png)

## What you get

With an agent, a machine's page shows its CPU, memory, swap, disks, disk I/O, network traffic, temperatures, fans, GPUs, RAID arrays, ZFS pools, battery, load, uptime and process count, with history charts of CPU, memory, each disk, disk I/O, network, load, temperatures, fans, GPUs and battery from the last hour to 90 days, and a list of what uses the CPU and memory. Bield can raise [alerts](settings.md#alerts) about disks, RAID arrays and ZFS pools, [failing drives](#drive-health), memory, CPU and a stopped agent. Without one, a machine only shows what Tailscale knows, unless it runs [node_exporter](node-exporter.md), which has the basics.

Bield doesn't need an agent for the machine it runs on. On Linux it measures that machine itself, and the Agents page lists it as **Built in**. If Bield runs on a Mac, it can't measure that machine, so install the agent on it like any other.

### Which disks

The main disk is the one that holds `/`, or the Windows system drive. From 1.9.0 the agent reports the machine's other disks too, up to 32, each by where it's mounted, such as `/data`, `/Volumes/Photos` or `D:`. A disk that's mounted in several places counts once, and so does a ZFS pool, whatever datasets it has. The agent leaves out:

- Network shares, such as NFS and SMB, and FUSE mounts such as `sshfs` and `mergerfs`. The disks under a `mergerfs` pool do count.
- Read-only disks, such as a DVD or a snap, since they're always full.
- The EFI partition, the mounts of Docker, Podman and Kubernetes, and what isn't on a disk, such as `tmpfs`.
- On a Mac, Time Machine's disks, which fill up on purpose. On Windows, a removable drive, a drive with no letter, and one that BitLocker has locked.

Bield picks the disks of its own machine the same way. Its systemd service can't see into home directories, so a separate disk for `/home` doesn't show there.

### Disk I/O

From 1.9.0 the agent also reports what the machine reads from and writes to each of its physical drives, up to 32. They go by the system's name for the drive, such as `sda` or `nvme0n1`, `disk0` on a Mac, and the drive's letters on Windows, such as `C: D:`. That's by drive and not by mount point, so it counts everything the machine does with the drive, swap and the parts of a RAID, LVM or ZFS pool included. A write to a mirror of two drives shows on both.

RAID, LVM, loop and zram devices don't show themselves, since what they do shows on the drives under them. Neither do optical drives, or disk images on a Mac. In a virtual machine, the drives are the virtual ones.

### RAID and ZFS

On Linux, from 1.9.0, the agent reports how the machine's software RAID arrays (`md`) and ZFS pools are, up to 32. They're on the machine's page under **RAID and ZFS**, and Bield raises an [alert](settings.md#alerts) when one loses a drive or stops working. It reads files that the kernel keeps, `/proc/mdstat` and `/proc/spl/kstat/zfs`, so it needs neither root nor the `mdadm` and `zpool` commands.

| | What it means | Alert |
| --- | --- | --- |
| Healthy | It has all its drives. | |
| Degraded | It works, but a drive is missing or failing. Another failure can lose the data. | Warning |
| Failed drive | A spare took over from a drive that failed, and the failed one is still in the RAID array. | Warning |
| Failed | It lost more drives than it can, or ZFS can't use the pool. | Critical |
| Not running | The RAID array has drives, but didn't start. | Critical |

- For a RAID array, Bield says how many of its drives work, which one failed, and how far a rebuild or a check is. For a ZFS pool the kernel only says its state, so run `zpool status` on the machine to see which drive it is.
- The alert of a RAID array resolves when it's whole again and the failed drive is out of it, such as after `mdadm /dev/md0 --remove /dev/sdb1`.
- Bield goes by the state that ZFS gives a pool. ZFS can call a pool online though drives have errors, and even though files are damaged, such as when the only drive of a pool has just gone. Only `zpool status` shows those, so keep ZFS's own scrubs and mails on.
- Some NAS systems, such as Synology's, keep their own system on a RAID array with room for more drives than are in it, which looks degraded all the time. **Acknowledge** that alert, and it stays quiet.
- An array that didn't assemble at all, or a pool that isn't imported, isn't in what the kernel lists. So one that was there before leaves the page, and its alert resolves.
- RAID that a hardware controller, LVM or Btrfs does itself doesn't show. RAID of the motherboard shows if Linux runs it, as with Intel's.
- The agents for macOS and Windows don't report any.

Bield reads those of its own machine the same way.

### Drive health

A drive keeps count of its own problems, which is called S.M.A.R.T.: the sectors it couldn't read, how worn an SSD is, and whether it expects to fail. Only root can ask for it, and the agent isn't root. So on Linux you can have root ask once an hour and leave the answers in a file, which the agent sends along from 1.9.0. Install smartmontools 7.0 or newer, such as with `sudo apt install smartmontools`, and then run this on the machine:

```sh
curl -fsSL https://bield.example.ts.net/api/agent/smart.sh | sudo bash
```

The Agents page has the command with your Bield's address, under **How it works**. The machine's page then shows **Drive health**, and Bield raises an [alert](settings.md#alerts) when a drive needs a look.

| | What it means | Alert |
| --- | --- | --- |
| Healthy | The drive passes its own check and can read what's on it. | |
| Failing | The drive says it's about to fail, or an NVMe drive runs out of spare space or can't be relied on. Copy what's on it now. | Critical |
| Unreadable sectors | It couldn't read some of what's on it. | Warning |
| Worn out | An SSD has had all the writes it's made for. It can go on for long, but plan to replace it. | Warning |
| Too hot or cold | An NVMe drive is outside the temperatures it's made for. | Warning |
| Unknown or Asleep | It hasn't said yet. | |

- Bad sectors that the drive replaced with spare ones show as replaced sectors, and don't raise an alert. Watch whether the number grows.
- Bield doesn't wake a drive that sleeps. It keeps the drive's last answer, and says how old that is.
- The command installs `/usr/local/lib/bield-smart/smart.sh` and a systemd timer and service named `bield-smart`. The service has no network, can't see home folders, takes nothing from the agent or from Bield, and changes nothing on the drives. It leaves out their serial numbers.
- A new Bield can bring a new version of the script. Run the command again to update it.
- To undo it, which also takes the card and its alerts away, run the same command with `sudo bash -s -- --remove` at the end in place of `sudo bash`.
- A virtual machine's drives don't have it, and neither do many USB adapters. Drives behind a hardware RAID controller don't show. It needs systemd, so it doesn't work on systems without it, such as Alpine and Unraid.
- If the timer stops, the machine's page keeps the last answers and says how old they are, and open alerts stay open. `systemctl status bield-smart.timer` on the machine says whether it runs.
- The agents for macOS and Windows don't report it.

For the machine Bield runs on, run the command there too. Bield reads the file itself.

### Temperatures and fans

On Linux, from 1.9.0, the agent reports the machine's temperature sensors, up to 32, and its fans, up to 16, from `/sys/class/hwmon`, without root. They're on the machine's page under **Sensors**, and each has its history. A sensor of the CPU is called `CPU`, and one in a drive goes by the drive, such as `nvme0` or `sda`. The others go by their chip's driver, such as `nct6798` for a motherboard's. After that comes the sensor's own label, if it has one.

The **Temperature** tile is the CPU's. If no sensor says how hot the CPU is, it's one of the kernel's thermal zones, as in older agents.

- Bield shows what the kernel has a driver for. SATA disks need the `drivetemp` module, and many motherboards need the one that `sensors-detect` from lm-sensors finds. Reading the temperature of some SATA disks keeps them from spinning down when idle.
- On Intel, the cores don't show one by one, since the sensor of the whole CPU is as hot as the hottest of them.
- A sensor that reads 0, under -40°C, or 125°C and more is left out, which is how one with nothing connected reads.
- A fan shows once it has turned since the agent started, and stays when it stops, since a connector with no fan on it reads 0 too.
- Virtual machines usually have none.

### GPUs

On Linux, from 1.9.0, the agent reports what the machine's Nvidia, AMD and Intel GPUs are doing, up to 16. They're on the machine's page, each with its history, and next to the machine's name on the [Inference page](inference.md). It doesn't need root, but what a GPU says depends on its driver:

| | Usage | Memory | Power | Temperature |
| --- | --- | --- | --- | --- |
| Nvidia, with Nvidia's driver | Yes | Yes | Most | Yes |
| Nvidia, with `nouveau` | No | No | Some | Yes |
| AMD, with `amdgpu` | Yes | Yes | Yes | Yes |
| Intel, with `i915` or `xe` | See below | No | Some separate cards | Some separate cards |

- For Nvidia's driver, the agent runs `nvidia-smi`, which comes with it.
- Intel's drivers count how busy a GPU is for each program, in files that only the program's user and root can read. So an agent that isn't root adds up its own user's programs, and misses what others do, such as a media server that runs as root. If it sees no program on the GPU, it only says when the GPU was idle.
- The first report after the agent starts has no usage or power for an Intel GPU, since both come from what changed since the one before.
- The memory is the GPU's own. An AMD GPU built into a CPU uses the machine's memory too, so its figures add what it may use of that. Other programs can be using some of it already, so less can be free than it says. Intel's built-in GPUs don't say how much they use.
- When reading from a GPU's driver hangs and then fails, the agent leaves that file alone for 30 seconds, and longer every time it happens again, up to 10 minutes.
- Many laptops turn a GPU off when nothing uses it. Bield shows it as asleep and doesn't ask it more, since that would wake it. While one that can go to sleep is idle, the agent reads it once a minute at most, so its usage can show up a minute late, and leaves it out of **Sensors**. If a machine has several GPUs with Nvidia's driver and one is asleep, the others have no numbers until it wakes, since `nvidia-smi` wakes them all. For the same reason, while one that can go to sleep is idle, the others are read once a minute too.
- The agents for macOS and Windows don't report GPUs.

Bield reads the GPUs of its own machine the same way. If the install script set it up, its service can't use Nvidia's driver unless you [let it](install.md#nvidia-gpus-on-the-same-machine), so Nvidia's GPUs have no numbers there.

## What it sends

A heartbeat holds the agent's version, the machine's host name, OS, OS version, kernel, model and architecture, the figures above, and the processes that use the most CPU and memory, grouped by program, with a shortened command line (on macOS, only the program's path). Viewers don't see the command lines. Bield caps a heartbeat at 256 KiB.

To see exactly what a machine would send, run the script with `--print`. It writes the heartbeat to the terminal and sends nothing:

```sh
SERVER_URL=http://127.0.0.1 SECRET=x bash agent.sh --print
```

The agent doesn't read file contents or the environment of the processes it lists. The one exception is [AI usage](coding.md), which an admin turns on for each machine, and which makes the agent read the session files of AI tools such as Claude Code and Codex and send counts from them. It runs nothing that Bield sends back, since all it looks at in Bield's answer is whether the heartbeat was accepted, the error text if it wasn't, and whether to read coding sessions.

## Installing it

Open **Devices**, then **Agents**, and press **Add agent**. Or open the machine's own page and press **Install the agent**. Either way, Bield makes an install command like this:

```sh
curl -fsSL https://bield.example.ts.net/api/agent/install/<code> | bash
```

Run it on the machine, as the user that should run the agent. It needs no root and no `sudo`. The code in it works on one machine, for an hour. The dialog waits and tells you when the machine reports. For a Windows machine, the dialog shows a PowerShell command instead (see [Windows](#windows)), and **Add agent** on the Agents page shows both.

If Bield has [SSH access](ssh.md) to the machine, the dialog you open from the machine's page, or from its row on the Agents page, also offers **Install over SSH**, which runs the same install there for you.

Bield uses the **Public URL** in the install command if you've set one. If you leave it empty or enable the [extra HTTP listener](configuration.md#a-reverse-proxy-outside-the-tailnet), Bield uses its own address on the tailnet instead. The machine has to be able to reach that address, so it has to be on your tailnet and allowed to reach Bield. With a [tailnet policy](tailscale.md#tailnet-policy) that restricts traffic, allow it from the machines that run agents.

### What the installer does

1. Trades the code for a secret of the agent's own, by asking Bield, which also checks that the request comes from the machine the code is for.
2. Saves the script and the secret, with these paths on Linux and macOS:

   | | Linux | macOS |
   | --- | --- | --- |
   | The script | `~/.local/share/bield-agent/agent.sh` | `~/Library/Application Support/bield-agent/agent.sh` |
   | Its settings and secret | `~/.config/bield-agent/env`, readable only by you | the same |
   | How it runs | The systemd user service `bield-agent`, or the system service of that name if you install it as root | The LaunchAgent `dev.bield.agent` |
   | Its log | `journalctl --user -u bield-agent`, or `journalctl -u bield-agent` as root | `~/Library/Logs/bield-agent.log` |
   | What it has read of [coding sessions](coding.md) | `~/.local/state/bield-agent` | the same |

3. Sends a first heartbeat, and stops if that fails, with the reason.
4. Starts the service, which restarts the agent if it stops.

On Linux, a user service stops when the user logs out, unless lingering is on. The installer reminds you: `sudo loginctl enable-linger $USER`. A system service keeps running.

A user service also needs a systemd session, which some logins don't start, such as Dropbear's on DietPi. Without one the installer stops before it changes anything, and says so. Turn lingering on and run the command again, or run it as root, with `sudo bash` in place of `bash`.

The agent reads `SERVER_URL`, `SECRET` and `INTERVAL` from its settings file. [The configuration reference](configuration.md#the-agent) lists them.

## Windows

On Windows the agent is a PowerShell script, [`agent/agent.ps1`](../agent/agent.ps1), that sends the same heartbeat as `agent.sh` every 15 seconds. It runs on Windows PowerShell 5.1, which comes with Windows 10, Windows 11 and Windows Server 2016 and later, and needs nothing installed. It reads the figures from CIM and the performance counters. Windows has no load average, so it sends none. From 1.7.0 it can read [AI usage](coding.md) and [live threads](threads.md) for Claude Code and Codex. It does find model runners, as `agent.sh` does ([what it sends](coding.md#what-it-sends)).

In the loop the agent looks up the users of the busiest processes in the background. A single run with `-Print` or `-Once` waits for the lookups to finish. A new process can have a blank user until a later heartbeat. Windows can also deny the lookup, in which case the agent leaves the user blank and tries again.

### Choosing whose sessions to read

The scheduled task runs as SYSTEM. To watch Claude Code and Codex, open `C:\Program Files\bield-agent\env` as administrator and add a line naming the Windows profiles you want to watch. For example, to watch just Alice, add `BIELD_SESSION_HOMES=C:\Users\Alice`. Separate profiles with a semicolon. Spaces in a profile name are fine. Leave the other lines alone, especially the secret.

Restart the **bield-agent** task in Task Scheduler and turn on **Watch** on the machine's **AI usage** card. With no profiles set, the task only looks in SYSTEM's own home. Running the script yourself looks in your own home by default. The agent skips junctions and symbolic links. Use the full physical path to each profile. If the path Windows returns after opening a file differs, the agent skips it and logs a hint. Check for drive aliases and short (8.3) names. The installer keeps your choice on update.

If you see no sessions, check `BIELD_SESSION_HOMES` and run `-SessionsPrint` and `-ThreadsPrint` with the [same settings](coding.md#what-it-sends).

When it first finds a session directory, the agent uses PowerShell's `Add-Type` to compile a small C# helper once per process. It checks the path of the open file before reading it, even if a directory changed since the scan began. It also asks Windows which process has each Codex writer lock file open. If policy blocks compilation, the agent logs the failure once and skips files it can't verify. Heartbeats still run.

### Installing it on Windows

**Add agent** shows a second command, for Windows, with the same code in it:

```powershell
powershell -NoProfile -Command "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm -UseBasicParsing 'https://bield.example.ts.net/api/agent/windows/install/<code>' | iex"
```

Run it in PowerShell as administrator (right-click **Windows PowerShell** and choose **Run as administrator**), or in a Command Prompt opened the same way. It needs an administrator because the agent runs from boot as a scheduled task, whoever is logged in, which only an administrator can set up. Without one, it stops before it changes anything, and says so. The machine's page shows only this command for a Windows machine, and **Install over SSH** runs it there if Bield logs in as an administrator.

The installer:

1. Trades the code for a secret, as on Linux and macOS.
2. Saves `agent.ps1` and its settings and secret, `env`, in `C:\Program Files\bield-agent`. Only SYSTEM and administrators can read that folder.
3. Sends a first heartbeat, and stops if that fails, with the reason.
4. Sets up the scheduled task `bield-agent`, which runs the agent as SYSTEM at startup, with no time limit, and tries again every minute if the task fails, and starts it.

There's no log file. To see how the agent is doing, in PowerShell as administrator:

```powershell
Get-ScheduledTask bield-agent
Get-ScheduledTaskInfo bield-agent
```

The first says whether the task is running, and the second when it last ran and how it ended. To send one heartbeat and see what Bield answers:

```powershell
$env:BIELD_AGENT_CONF = "$env:ProgramFiles\bield-agent\env"
powershell -NoProfile -ExecutionPolicy Bypass -File "$env:ProgramFiles\bield-agent\agent.ps1" -Once
```

The installer and the uninstaller have run on Windows Server 2022 and 2025 in Bield's CI, but not yet on a real Windows 10 or 11 machine. If they fail on one, [open an issue](https://github.com/manasseh-fikadu/bield/issues) with what they printed.

To try the agent without installing it, copy `agent/agent.ps1` from the Bield repository to the machine, and run this in PowerShell, in the folder you put it in:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File agent.ps1 -Print
```

`-Print`, or `--print`, writes the heartbeat to the terminal and sends nothing, so it needs no address or secret, and `-InferencePrint` does the same with the report of the model runners. `-Once` sends one heartbeat and prints the result, and with neither, the script sends one every 15 seconds. Those two read `SERVER_URL`, `SECRET`, `INTERVAL` and `INFERENCE_INTERVAL` from the environment, or from a settings file, with one `NAME=value` a line, which wins: the file `BIELD_AGENT_CONF` names, which the scheduled task sets to the one in `C:\Program Files\bield-agent`, or else `%LOCALAPPDATA%\bield-agent\env`.

## The Agents page

| State | What it means |
| --- | --- |
| Built in | Bield runs here and measures the machine itself. |
| Not installed | The machine can run an agent, and has none. |
| Not supported | Bield has no agent for this operating system. Agents run on Linux, macOS and Windows, so phones and tablets show this. |
| Waiting for a heartbeat | The code was used, and nothing has arrived yet. |
| No agent | Bield measures the machine through its [node_exporter](node-exporter.md). |
| Reporting | Heartbeats arrive. |
| Stopped reporting | The machine is online, and no heartbeat has come for 90 seconds. The Agent stopped rule opens an alert. |
| Offline | The machine is off the tailnet. |
| Update available | The agent is an older version than the one Bield has. The page still says when it last reported. |
| Not enrolled | An agent from before enrollment existed. Bield no longer takes its heartbeats, so install it again. |

When agents are older than the one Bield has, **Update all** updates them together, and **Roll back agents** in the **…** menu takes them back. See [Updating many agents](#updating-many-agents).

Each machine has these actions, with those you need less often in its **…** menu:

- **Update**, or **Re-enroll** in the menu, makes a new install command for it. Run that command on the machine, which replaces the script and the secret. This is also how you update an agent, since a new Bield carries a new script.
- **Roll back to** the version before puts back the agent from before its last update, on a machine Bield has [SSH access](ssh.md) to.
- **Uninstall** runs the uninstall for you over SSH on a machine Bield has [SSH access](ssh.md) to. For any other machine, the page shows the command to run there.
- **Revoke** makes Bield forget the machine's agent, and its secret stops working at once. Do this for a machine you've lost, or when its secret leaked. Bield burns the codes the machine used, so the old install command doesn't work again.

### Updating many agents

An admin picks the machines, and Bield does the rest over SSH, so you can close the page. It needs [SSH access](ssh.md) to a machine to do that, and the page lists the ones to update by hand.

- One machine goes first. The others follow, four at a time, once its new agent has reported. If the first one fails, Bield leaves the others as they are, and starts with another machine next time.
- If a new agent can't send its first heartbeat, the installer puts the old one back, and the page shows what it said.
- A machine that's offline is done when it's back, for up to a week. **Stop waiting** leaves it out. If its agent was changed before a rollback got to it, Bield leaves it alone.
- If Bield restarts meanwhile, it goes on where it was.

From the update to 1.9.1 on, an agent keeps the version it replaces, so you can go back to it: **Roll back** after an update, **Roll back agents** in the **…** menu for the machines you pick, or a machine's own menu. You can go back one version, once. The agent keeps its secret, and Bield keeps what it reported. Bield then says that an update is available again.

From the command line, with `--all` or the names of machines:

```sh
bield agents update --all --yes
bield agents rollback nas pi --yes
```

To take one back on the machine itself, as the user the agent runs as:

```sh
curl -fsSL https://bield.example.ts.net/api/agent/rollback.sh | bash
```

On Windows, in PowerShell as administrator:

```powershell
powershell -NoProfile -Command "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm -UseBasicParsing 'https://bield.example.ts.net/api/agent/windows/rollback' | iex"
```

### Uninstalling

On the machine:

```sh
curl -fsSL https://bield.example.ts.net/api/agent/uninstall.sh | bash
```

It stops the service, tells Bield to forget the agent, and removes the script and its settings. If you set up [drive health](#drive-health), remove that on its own. If Bield can't be reached, it says so, and you revoke the agent on the Agents page.

On Windows, in PowerShell as administrator:

```powershell
powershell -NoProfile -Command "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm -UseBasicParsing 'https://bield.example.ts.net/api/agent/windows/uninstall' | iex"
```

It removes the scheduled task and `C:\Program Files\bield-agent`, and tells Bield to forget the agent. The Agents page shows both commands.

## How Bield knows who is talking

An agent's heartbeat carries its secret, and Bield checks two things: the secret, and the machine it comes from. Bield asks Tailscale which machine each connection is from. It never believes an IP address or host name in the heartbeat. A secret copied to another machine is refused. Bield keeps only a hash of codes and secrets, so a copy of the database doesn't give anyone a secret.

An agent that gets a 401, 403 or 409 waits 5 minutes before it tries again, because Bield isn't going to change its mind soon. A machine that has only just joined the tailnet may get a 404 for up to ten seconds, until Bield's next look at the tailnet. The agent keeps trying.

Bield refuses an agent on a machine it measures itself, with a 409. If you run Bield on a Linux machine, don't install an agent there. Such a machine can use an agent for two things that Bield can't do itself: [AI usage](coding.md), and finding model runners such as Ollama. While an admin has AI usage on for that machine, or **Find local model runners** on in Settings, Bield lets an agent enroll there. It answers that agent's heartbeats without keeping their metrics. The Agents page still lists the machine as **Built in**, with the agent's version, and an admin can update or revoke it there.

## When a machine doesn't report

- Run the installer again, and read what it prints. It says why a code fails: expired, used by another machine, or revoked.
- Check the machine can reach Bield: `curl -I https://bield.example.ts.net` from it.
- Read the log (see the table above).
- Run `bash ~/.local/share/bield-agent/agent.sh --once` on Linux. It sends one heartbeat and prints the result, which includes Bield's error message. On Windows, run `agent.ps1 -Once` as in [Installing it on Windows](#installing-it-on-windows).
- Look at the [FAQ](faq.md).
