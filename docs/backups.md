---
title: "Backups"
description: "Save databases and folders, here and on Cloudflare R2."
order: 8
group: server
---

## The first time

Open **Backups** in the menu. Three questions, about two minutes: where the copies go, how to connect, what to save and at what time. The first copy starts right away.

## What is saved

Each environment is saved once a day: its Postgres database and its kept folders. In its **Backups** tab, choose the hour and the number of copies.

While folders are copied, the application is frozen for a moment, so that the files agree with each other. Redis is not saved. Previews are not saved either, unless you ask.

## Send the copies elsewhere

A copy that stays on the server disappears with it. In **Backups**, on the main menu, the owner connects a storage: Cloudflare R2, or any storage that speaks S3.

With Cloudflare R2:

1. In the Cloudflare dashboard, open **R2** and create a bucket. Keep it private.
2. Create an API token with the right to read and write objects in that bucket.
3. In Depozo, copy the address (`https://<account>.r2.cloudflarestorage.com`), the name of the bucket, the access key and its secret. The region is `auto`.
4. *Test and save* writes a small file, then deletes it.

From then on, each copy also goes there, and Depozo sends itself once a day: code, issues, accounts and settings.

> The copy of Depozo contains the key that opens your secrets. Whoever reads it reads everything.

## Restore an environment

In its **Backups** tab, choose a copy, then *Restore*. The data of now is saved first, then replaced. If the copy is no longer on the server, it comes from the remote storage.

## Start again on a new server

Take the newest file in the `_depozo` folder of your storage, and start from an empty volume:

```sh
docker run --rm -i -v depozo:/data ghcr.io/williamloree/depozo restore - < copy.tar.gz
```

Then start Depozo with the [install command](install.html), deploy each environment once, and restore its data from its **Backups** tab.
