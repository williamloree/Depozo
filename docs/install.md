---
title: "Install"
description: "Install Depozo with one Docker command."
order: 1
group: begin
---

## What you need

- A Linux server with [Docker](https://docs.docker.com/engine/install/). 1 GB of memory is enough for Depozo; your applications need more.
- A domain name, like `example.com`.
- Ports 80 and 443 free: no other web server on the machine.

## 1. Point the domain to the server

Where you bought the domain, create two records of type A with the IP address of the server:

| Name | For |
|---|---|
| `code.example.com` | Depozo itself |
| `*.apps.example.com` | the applications |

## 2. Start Depozo

```sh
docker run -d --name depozo --restart unless-stopped -v depozo:/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e DEPOZO_URL=https://code.example.com \
  -e DEPOZO_APPS=https://apps.example.com \
  ghcr.io/williamloree/depozo
```

Depozo starts [Traefik](https://traefik.io) by itself. Traefik receives the visitors and gets the HTTPS certificates.

> The `docker.sock` line lets Depozo control Docker, and so the machine. The applications never get this access.

## 3. Create your account

```sh
docker logs depozo
```

Open the link that is shown. It creates the owner account and works only once.

## Only the code, without applications

Leave out `DEPOZO_APPS`, and let Depozo handle HTTPS:

```sh
docker run -d --name depozo --restart unless-stopped -p 80:80 -p 443:443 -v depozo:/data \
  -e DEPOZO_TLS=auto -e DEPOZO_URL=https://code.example.com \
  ghcr.io/williamloree/depozo
```

## Behind another proxy

With Caddy, Nginx or Dokploy in front, leave out `DEPOZO_TLS` and `DEPOZO_APPS`, and send the traffic to port 8080. Do not open that port to the Internet: Depozo trusts the `X-Forwarded-For` header there.

## Settings

| Variable | Role |
|---|---|
| `DEPOZO_URL` | The public address. Required. |
| `DEPOZO_APPS` | The address under which applications live. Without it, environments are off. |
| `DEPOZO_TLS=auto` | Depozo gets its own certificates. Not needed with `DEPOZO_APPS`. |
| `DEPOZO_PAGES_DOMAIN` | The domain of published sites. Without it, sites are off. |
| `TZ` | The time zone of tasks and backups, like `Europe/Paris`. Without it, times are in UTC. |
