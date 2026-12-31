# Bield Cloud

Bield Cloud is an optional add-on that tells you when Bield itself goes down. A Bield on your own machine can't do that: when the machine loses power or its connection, so does Bield.

Bield is free and open source, and stays that way. Nothing in it needs Bield Cloud. The plans are on [the pricing page](https://bield.tinkerloft.app/pricing/): Cloud Free emails you about one Bield, and Watch, which tells you sooner and checks your sites from outside, is free to try for 30 days without a card.

Linking needs Bield 0.14.2 or newer.

## Link Bield

1. Make an account in [Bield Cloud](https://bield-cloud.tinkerloft.app), choose **Link a hub** and give this Bield a name. You get a code that works once, for 10 minutes.
2. In Bield, open **Settings**, **General**, and put the code in the **Bield Cloud** card. Or run this, from any machine where [the command line](cli.md) works:

   ```sh
   bield cloud link ABCDE-FGHJK
   ```

Only admins can link or unlink Bield, and both are in the [activity log](pages.md#activity). `bield cloud status` and the card show when the last heartbeat got there, or why it didn't.

## What is sent

To link, Bield sends the code and its version. After that, it sends a heartbeat every 2 minutes, which is all of this:

```json
{"version": "v0.14.2", "sent_at": "2027-01-05T09:00:00Z"}
```

Each request also carries the token that Bield got when it was linked, which says which Bield it is. As with any request, Bield Cloud sees the public IP address it comes from.

Nothing about your tailnet is sent: no machines, names, metrics, alerts, logs, files or logins. Bield only connects out, so you open no port, and Bield Cloud can't reach your tailnet or change anything in Bield.

If Bield Cloud can't be reached, Bield keeps trying and everything else works as before.

## Unlink it

Choose **Unlink** in the card, or run `bield cloud unlink --yes`. Bield deletes its token, stops the heartbeats and tells Bield Cloud, which forgets it. If Bield Cloud can't be reached then, Bield says so, and you have to unlink it there too, or you'll be told that this Bield went quiet.

You can also unlink it in Bield Cloud. Bield stops at its next heartbeat and deletes its token.

## Good to know

- The token is in Bield's database, which only Bield's user can read, and in [backups](upgrading.md). If you restore a backup on a second machine and run both, they send heartbeats as the same Bield, and unlinking one unlinks the other. Link each with a code of its own instead.
- Bield needs to reach `bield-cloud.tinkerloft.app` over HTTPS, and the address for heartbeats that Bield Cloud gives it when you link.
