---
title: "Mises à jour"
description: "Mettre Depozo à jour depuis sa page, ou à la main."
order: 10
group: server
---

Une fois par jour, Depozo demande à GitHub s'il existe une nouvelle version. La demande ne dit rien de ton serveur, et tu peux la désactiver sur la page **Serveur**.

## Depuis la page

Quand une version sort, le propriétaire voit **Nouvelle version** en bas du menu. Sur la page **Serveur**, lis ce qui change, puis clique sur **Mettre à jour** :

1. Depozo télécharge la nouvelle version et copie sa base.
2. Il redémarre. Cela prend une minute environ ; tes applications restent en ligne.
3. Si la nouvelle version ne répond pas, l'ancienne revient avec sa base, et la page dit pourquoi.

Si tu as écrit une version précise dans un `compose.yml`, écris-y aussi la nouvelle. Sinon, le prochain `docker compose up` remettrait l'ancienne, qui refuse une base plus récente qu'elle.

## À la main

Le bouton n'est pas proposé quand Depozo n'a pas accès à Docker, ou quand Dokploy ou un autre outil gère son conteneur. Dans ce cas :

```sh
docker compose pull
docker compose up -d
```

Sans compose : `docker pull ghcr.io/williamloree/depozo`, puis `docker rm -f depozo`, et relance la [commande d'installation](install.html). Les données restent dans le volume.
