---
title: "Sauvegardes"
description: "Sauvegarder bases et dossiers, ici et sur Cloudflare R2."
order: 8
group: server
---

## La première fois

Ouvre **Sauvegardes** dans le menu. Trois questions, environ deux minutes : où vont les copies, comment se connecter, quoi sauvegarder et à quelle heure. La première copie part tout de suite.

## Ce qui est sauvegardé

Chaque environnement est sauvegardé une fois par jour : sa base Postgres et ses dossiers gardés. Dans son onglet **Sauvegardes**, choisis l'heure et le nombre de copies.

Pendant la copie des dossiers, l'application est figée un instant, pour que les fichiers soient cohérents entre eux. Redis n'est pas sauvegardé. Les aperçus non plus, sauf si tu le demandes.

## Envoyer les copies ailleurs

Une copie qui reste sur le serveur disparaît avec lui. Dans **Sauvegardes**, au menu principal, le propriétaire branche un stockage : Cloudflare R2, ou tout stockage compatible S3.

Avec Cloudflare R2 :

1. Dans le tableau de bord Cloudflare, ouvre **R2** et crée un bucket (un espace de stockage). Garde-le privé.
2. Crée un jeton d'API avec le droit de lire et d'écrire les objets de ce bucket.
3. Dans Depozo, recopie l'adresse (`https://<compte>.r2.cloudflarestorage.com`), le nom du bucket, la clé d'accès et son secret. La région est `auto`.
4. *Tester et enregistrer* écrit un petit fichier, puis le supprime.

Ensuite, chaque copie part aussi là-bas, et Depozo s'y envoie lui-même une fois par jour : code, issues, comptes et réglages.

> La copie de Depozo contient la clé qui ouvre tes secrets. Qui la lit peut tout lire.

## Restaurer un environnement

Dans son onglet **Sauvegardes**, choisis une copie, puis *Restaurer*. Les données actuelles sont d'abord sauvegardées, puis remplacées. Si la copie n'est plus sur le serveur, elle vient du stockage distant.

## Repartir sur un nouveau serveur

Prends le fichier le plus récent du dossier `_depozo` de ton stockage, et pars d'un volume vide :

```sh
docker run --rm -i -v depozo:/data ghcr.io/williamloree/depozo restore - < copie.tar.gz
```

Démarre ensuite Depozo avec la [commande d'installation](install.html), déploie chaque environnement une fois, puis restaure ses données depuis son onglet **Sauvegardes**.
