# Metrics from node_exporter

If a machine already runs [Prometheus's node_exporter](https://github.com/prometheus/node_exporter), Bield can read its CPU, memory, disks, network, load and uptime from there, without [the agent](agent.md). It's off until an admin sets a port for the machine. You don't need Prometheus: Bield asks each node_exporter itself, and keeps the history in its own database.

## Turn it on

Open the machine's page, choose **Edit**, and put the port in **node_exporter port**. It's 9100 unless you changed it. Or, from the command line:

```sh
bield devices set web-1 --exporter-port 9100
```

`--exporter-port none`, or an empty field, turns it off. The metrics show within a few seconds, and Bield asks again every 15 seconds.

It works on Linux and macOS machines other than the one Bield runs on. `windows_exporter` has other metrics, which Bield doesn't read.

## What it needs

Bield connects to `http://<the machine's tailnet IP>:<port>/metrics`, so:

- node_exporter has to listen on the tailnet address, or on all addresses, as it does by default. One that listens on `127.0.0.1` only can't be reached.
- Your tailnet policy has to let Bield reach the port. If you [gave Bield's node a tag](tailscale.md#tailnet-policy), add `tcp:9100` to its grant.
- It has to answer over plain HTTP, without a password. Bield can't read one that has TLS or basic authentication set up. Over Tailscale and NetBird, the traffic is encrypted anyway.

> [!NOTE]
> node_exporter shows its metrics to everything that can reach its port. To keep it to the tailnet, start it with `--web.listen-address=<tailnet IP>:9100`.

In Docker, node_exporter needs the machine's `/` to see its disks, as [its README](https://github.com/prometheus/node_exporter#docker) says: `--net=host --pid=host -v /:/host:ro,rslave` and `--path.rootfs=/host`.

## What you get

| | node_exporter | The agent |
| --- | --- | --- |
| CPU, memory, swap, load, uptime | Yes | Yes |
| Disks and how full they are | Yes | Yes |
| Network | All physical interfaces added up | The interface of the default route |
| System details, such as the OS and kernel | Yes | Yes |
| What uses the CPU and memory | No | Yes |
| Disk I/O, temperatures, fans, GPUs, battery | No | Yes |
| RAID, ZFS and drive health | No | Yes |
| AI usage, threads and model runners | No | Yes |

The history, the charts and the [alerts](settings.md#alerts) about disks, memory and CPU work as they do with an agent. Bield picks the disks [as the agent does](agent.md#which-disks), except that it can't tell a Mac's Time Machine disk from another. The network leaves out loopback, tunnels, bridges, bonds, VLANs and the interfaces of containers and virtual machines, whose traffic goes through a physical one or stays on the machine.

A machine can have both. While its agent reports, its metrics come from the agent. If the agent stops, they come from node_exporter until it's back. Alerts about what node_exporter doesn't report, such as a failed RAID array, stay open until the agent reports again or you remove it.

## If it doesn't work

When a machine is online and its node_exporter hasn't answered for 90 seconds, the machine needs attention and the **Agent stopped** rule opens an alert. For admins, the machine's **Edit** dialog and `bield devices show` say why the latest try failed:

| It says | What to check |
| --- | --- |
| nothing listens on port 9100 at its tailnet address | Whether node_exporter runs, and whether it listens on `127.0.0.1` only |
| port 9100 didn't answer within 10s | The machine's firewall and your tailnet policy |
| it wants a password | Its `--web.config.file`, which has basic authentication |
| it answered HTTP 400 | Its `--web.config.file`, which has TLS |
| what answers there isn't node_exporter | The port |
