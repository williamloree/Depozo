---
title: "Installer"
description: "Installer Depozo avec une seule commande Docker."
order: 1
group: begin
---

## Ce qu'il te faut

- Un serveur Linux avec [Docker](https://docs.docker.com/engine/install/). 1 Go de mémoire suffit à Depozo ; tes applications en demandent plus.
- Un nom de domaine, comme `exemple.fr`.
- Les ports 80 et 443 libres : aucun autre serveur web sur la machine.

## 1. Faire pointer le domaine vers le serveur

Là où tu as acheté le domaine, crée deux enregistrements de type A avec l'adresse IP du serveur :

| Nom | Pour |
|---|---|
| `code.exemple.fr` | Depozo lui-même |
| `*.apps.exemple.fr` | les applications |

## 2. Démarrer Depozo

```sh
docker run -d --name depozo --restart unless-stopped -v depozo:/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e DEPOZO_URL=https://code.exemple.fr \
  -e DEPOZO_APPS=https://apps.exemple.fr \
  -e TZ=Europe/Paris \
  ghcr.io/williamloree/depozo
```

Depozo lance [Traefik](https://traefik.io) tout seul. C'est lui qui reçoit les visiteurs et obtient les certificats HTTPS.

> La ligne `docker.sock` donne à Depozo le contrôle de Docker, donc de la machine. Les applications n'ont jamais cet accès.

## 3. Créer ton compte

```sh
docker logs depozo
```

Ouvre le lien affiché. Il crée le compte propriétaire et ne sert qu'une fois.

## Seulement le code, sans applications

Retire `DEPOZO_APPS` et laisse Depozo gérer le HTTPS :

```sh
docker run -d --name depozo --restart unless-stopped -p 80:80 -p 443:443 -v depozo:/data \
  -e DEPOZO_TLS=auto -e DEPOZO_URL=https://code.exemple.fr \
  ghcr.io/williamloree/depozo
```

## Derrière un autre proxy

Avec Caddy, Nginx ou Dokploy devant, retire `DEPOZO_TLS` et `DEPOZO_APPS`, et envoie le trafic sur le port 8080. N'ouvre pas ce port sur Internet : Depozo y fait confiance à l'en-tête `X-Forwarded-For`.

## Réglages

| Variable | Rôle |
|---|---|
| `DEPOZO_URL` | L'adresse publique. Obligatoire. |
| `DEPOZO_APPS` | L'adresse sous laquelle vivent les applications. Sans elle, les environnements sont éteints. |
| `DEPOZO_TLS=auto` | Depozo obtient lui-même ses certificats. Inutile avec `DEPOZO_APPS`. |
| `DEPOZO_PAGES_DOMAIN` | Le domaine des sites publiés. Sans lui, les sites sont éteints. |
| `TZ` | Le fuseau horaire des tâches et des sauvegardes, comme `Europe/Paris`. Sans lui, les heures sont en UTC. |
