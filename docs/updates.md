---
title: "Updates"
description: "Update Depozo from its page, or by hand."
order: 10
group: server
---

Once a day, Depozo asks GitHub if there is a new version. The request says nothing about your server, and you can turn it off on the **Server** page.

## From the page

When a version is out, the owner sees **New version** at the bottom of the menu. On the **Server** page, read what changes, then click **Update**:

1. Depozo downloads the new version and copies its database.
2. It restarts. This takes about a minute; your applications stay online.
3. If the new version does not answer, the old one comes back with its database, and the page says why.

If you wrote a precise version in a `compose.yml`, write the new one there too. Otherwise the next `docker compose up` would go back to the old one, which refuses a newer database.

## By hand

The button is not offered when Depozo has no access to Docker, or when Dokploy or another tool manages its container. In that case:

```sh
docker compose pull
docker compose up -d
```

Or without compose: `docker pull ghcr.io/williamloree/depozo`, then `docker rm -f depozo`, and run the [install command](install.html) again. The data stays in the volume.
