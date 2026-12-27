# Upgrading, backups and rolling back

Bield keeps everything it needs in its data directory: the database, the embedded node's identity and Bield's SSH key. That is `/var/lib/bield` for the [install script](install.md), `/data` in [Docker](docker.md), and `~/.config/bield` if you run the binary yourself (`--data-dir` or `BIELD_DATA_DIR` changes it).

## Upgrading

### From Bield

Bield asks GitHub every 6 hours which release is the latest, the first time a minute after it starts. When there's a newer one, admins see a banner at the top of every page, with a link to what changed. `bield status` says so too. **Check for new releases** in [Settings](settings.md#general) turns it off.

To look right away, an admin clicks **Check for updates** under that switch, in Settings, General, next to the version Bield runs. It says which release is the latest and when Bield asked, and the banner shows a newer one at once. Bield asks GitHub at most once a minute, so a click inside that minute shows the last answer. With **Check for new releases** off, or on a build that isn't a release, such as one built from source, it says so and doesn't ask. Save a change to the switch before you click.

On a machine set up with the install script, the banner has an **Install** button, and `bield upgrade --yes` does the same. Bield can't replace itself: it runs as the `bield` user, which can't write to `/usr/local/bin` or restart services. So the install script also sets up `bield-upgrade`, a service that runs as root. When an admin asks, Bield creates an empty file, `upgrade-requested`, in its data directory. `bield-upgrade.path` sees it and starts `bield-upgrade.service`, which deletes it and runs the copy of the install script that came with the installed release, in `/usr/local/lib/bield`. That saves a backup, installs the latest release after checking it against its checksum, and restarts Bield, which takes about a minute. The request carries nothing, so all Bield can ask for is the latest release, the same one the install command would pick.

The page says that it's installing, and reconnects by itself. Some releases change how Bield stores its history, and then the first start converts what you have. That takes seconds for most people, and a few minutes with hundreds of machines and months of history. If it takes more than a few seconds, the page shows each step and how far it is, and so does Bield's address. Agents try again until then, so their machines have a short gap in their history.

If the new version doesn't start, or doesn't answer within five minutes, the install script puts the old one back by itself, with the database it had, and the banner says why. If something else goes wrong, or you don't like the new version, see [Going back](#going-back). The service's log has the details:

```sh
journalctl -u bield-upgrade -n 50
```

The install script sets this up from v0.9.1, so a machine on an older version needs the install command once more. An upgrade runs the script of the version it starts from, so what the page shows, and the way back, are there from the first upgrade after the release that added them. Bield in Docker or from the release archive shows the banner, with the steps below instead of the button.

### By hand

- **Install script:** run the install command again. It saves a backup before it changes anything, replaces the binary, restarts the service and waits until Bield has started. If it doesn't, the old version comes back. The script stops before it changes anything if the disk is too full: an upgrade that changes the database needs three times its size for a while. `BIELD_VERSION=v0.2.0` picks a release, and the latest is the default. If that version is already running, it does nothing.
- **Docker:** `docker compose pull && docker compose up -d`, after you [save a backup](#backing-up).
- **Release archive:** stop Bield, replace the binary with the new one, and start it.

When the new version starts, it applies the database changes it brings, which are numbered files that run in a single transaction, so a failed upgrade leaves the database as it was. Its address shows how far it is, in Docker too. Before it does, it copies the database to `bield.db.bak` in the data directory. Each upgrade that changes the database replaces that copy, and one that doesn't leaves it alone, so for a backup you can count on, use `bield backup`.

Bield used to keep every sample of a device's metrics and pings for as long as the history setting said, a week by default. Now it keeps the samples of the last 48 hours, and averages of 5 minutes and of an hour for the rest, up to 90 days. The first start of a version that does this folds the old samples into averages, which takes seconds, and deletes the ones older than 48 hours. Charts of a day or more are made of the averages from then on.

A Bield that finds a database written by a newer version refuses to start and says so: `the database was written by a newer version of Bield`. It never tries to use it, since it doesn't know what changed. See [Rolling back](#rolling-back).

## Backing up

```sh
bield backup                          # bield-backup-<date>.tar.gz, in the current directory
bield backup /backups/bield.tar.gz    # a file you choose, which must not exist yet
bield backup - > bield-backup.tar.gz  # to standard output
```

It works while Bield is running, and takes a consistent copy of the database through SQLite, not by copying files that are changing. The archive holds:

- `bield.db`, the database. It includes the settings, the notification channels' secrets, the history and the activity log.
- `tailscale/`, the embedded node's identity. Without it, a restored Bield joins the tailnet as a new machine and has to be logged in again.
- `ssh/`, Bield's SSH key. Without it, Bield can't log in to the machines that trust it.

It leaves out `bield.db.bak` and the `backups` directory. The file is readable only by its owner, but it holds keys and secrets, so keep it somewhere private.

Where the data directory is depends on how you run Bield:

```sh
sudo -u bield env BIELD_DATA_DIR=/var/lib/bield bield backup /var/lib/bield/backups/bield-$(date +%F).tar.gz   # install script
docker compose exec bield bield backup - > bield-backup.tar.gz                                                # Docker
```

To back up on a schedule, put the first command in a cron job or a systemd timer, and delete old files yourself. The install script saves one before every upgrade in `/var/lib/bield/backups`, and keeps the newest five, and the one that [going back](#going-back) needs.

## Restoring

To get a backup back, stop Bield, clear the old database from the data directory, extract the backup into it, and start Bield. This also moves Bield to another machine, where the directory is new and there is nothing to clear.

```sh
sudo systemctl stop bield
sudo -u bield rm -f /var/lib/bield/bield.db /var/lib/bield/bield.db-wal /var/lib/bield/bield.db-shm
sudo -u bield tar -xzf bield-backup.tar.gz -C /var/lib/bield
sudo systemctl start bield
```

The `-wal` and `-shm` files belong to the database you are replacing, and SQLite would apply them to the restored one, so they have to go. Extract as the user Bield runs as, so it owns the files, since a backup carries no owners. In Docker, a throwaway container does the same to the volume:

```sh
docker compose down
docker run --rm -v bield_bield-data:/data -v "$PWD":/backup:ro busybox sh -c \
  'rm -f /data/bield.db /data/bield.db-wal /data/bield.db-shm && tar -xzf /backup/bield-backup.tar.gz -C /data && chown -R 65532:65532 /data'
docker compose up -d
```

The volume is called `<project>_bield-data`; `docker volume ls` shows it.

## Trying a release candidate

Before a release with new features, there's a release candidate, such as `v0.13.0-rc.1`, on the [releases page](https://github.com/manasseh-fikadu/bield/releases). Bield never offers one as an update, so you pick it yourself:

```sh
curl -fsSL https://raw.githubusercontent.com/manasseh-fikadu/bield/main/install.sh | sudo BIELD_VERSION=v0.13.0-rc.1 bash
```

In Docker, [save a backup](#backing-up), and then set the image to `ghcr.io/manasseh-fikadu/bield:0.13.0-rc.1`. `latest` stays on the last full release.

Bield offers the full release as an update once it's out. To go back to the version you had, see [Rolling back](#rolling-back). [Tell us](https://github.com/manasseh-fikadu/bield/issues/new/choose) if something doesn't work.

## Going back

On a machine set up with the install script, the version from before the last upgrade stays there, so you can go back to it. **Go back to** that version is in [Settings](settings.md#general), General, until the next upgrade. After an upgrade that changed the database, it's in the banner too. `bield rollback --yes` does the same, and so does this on Bield's machine, if its page doesn't open:

```sh
sudo bash /usr/local/lib/bield/install.sh --rollback
```

- If the upgrade didn't change the database, you lose nothing.
- If it did, the old version can't read it, so the database from before the upgrade comes back too. What Bield recorded and what you changed since then is gone from the dashboard: history, alerts, settings, checks, access and tokens. The dialog says so before you confirm. The newer database moves to `/var/lib/bield/backups/undone-<time>`, and stays there until the next time you go back.

You can go back one version, once. Bield offers the newer release again after that. Like the **Install** button, the request carries nothing: a service that runs as root, `bield-rollback`, puts back the binary that the install script kept in `/var/lib/bield-upgrade`, where Bield can't write. Its log is in `journalctl -u bield-rollback`.

To go back further, or in Docker, do it by hand, as follows.

## Rolling back

Going back to an older version by hand takes two things, since the older Bield can't read a database that a newer one has changed: the older binary, and a copy of the database from before the upgrade. Anything Bield recorded after the upgrade is lost with it: the history, the alerts and any changes in the activity log.

The install script saves a copy before each upgrade, in `/var/lib/bield/backups/bield-before-<new version>-<time>.tar.gz`. Put its database back, and install the old version:

```sh
sudo systemctl stop bield
cd /var/lib/bield/backups && ls -t     # find the backup from before the upgrade
sudo -u bield rm -f /var/lib/bield/bield.db-wal /var/lib/bield/bield.db-shm
sudo -u bield tar -xzf bield-before-v0.2.0-20261101-094749.tar.gz -C /var/lib/bield bield.db
curl -fsSL https://raw.githubusercontent.com/manasseh-fikadu/bield/main/install.sh | sudo BIELD_VERSION=v0.1.0 bash
```

Remove the `-wal` and `-shm` files first, for the reason given under [Restoring](#restoring). Extracting only `bield.db` leaves the node and the key as they are.

In Docker, pin the older tag in the compose file (`image: ghcr.io/manasseh-fikadu/bield:0.1.0`), and restore just the database from the backup you saved before the upgrade:

```sh
docker compose down
docker run --rm -v bield_bield-data:/data -v "$PWD":/backup:ro busybox sh -c \
  'rm -f /data/bield.db-wal /data/bield.db-shm && tar -xzf /backup/bield-backup.tar.gz -C /data bield.db && chown 65532:65532 /data/bield.db'
docker compose up -d
```

If you have no backup from before the upgrade, `bield.db.bak` in the data directory is the database as it was before the last upgrade that changed it. Use it only if it is from the upgrade you are undoing, which its date and the log line `backed up the database before migrating` tell you. Move it over `bield.db`, and remove the `-wal` and `-shm` files as above.
