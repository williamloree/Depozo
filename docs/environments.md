---
title: "Environments"
description: "Production, staging, dev and previews."
order: 3
group: apps
---

An environment is one copy of the application that runs, with its own address, variables, databases and folders. Use as many as you like: `prod`, `staging`, `dev`.

## Where the application comes from

| Source | What it does |
|---|---|
| **Dockerfile** | Depozo builds the image from the repository. |
| **Compose file** | Several containers, described in the repository. |
| **Ready-made image** | A public image. |
| **Pasted compose file** | Several public images, without a repository. |

In a compose file, Depozo refuses what could touch the server: folders of the machine, privileged mode, the network of the host. Named volumes are kept. Ports are not opened: visitors come through the address.

## A deployment

The new version starts next to the old one, and takes its place only when it answers. If it fails, the old one stays online.

With folders to keep, the old version has to stop first, so there is a short cut.

The last 5 versions that worked stay ready: in **Deployments**, *Go back to it* brings one back in a few seconds. Your data does not go back: use a [backup](backups.html) for that.

## Copies

Several copies of the same application share the visitors. Copies are not possible with folders to keep, because two copies would write to the same files.

## Databases

Tick Postgres or Redis when you create the environment. The application finds the address in `DATABASE_URL` or `REDIS_URL`. A database can only be reached from its own environment.

Redis is not saved: use it as a cache.

## Folders to keep

Each version starts with fresh files. Write in *Folders to keep between versions* what must stay, like `/app/uploads`.

## Previews

In the settings of the project, turn on previews: each open pull request gets its own address, and disappears with it. Previews have their own variables, and never receive those of `prod`.
