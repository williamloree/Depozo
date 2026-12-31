---
title: "Variables"
description: "Donner des réglages et des secrets à une application."
order: 4
group: apps
---

Les variables donnent ses réglages à une application, sans les écrire dans le code. L'onglet **Variables** marche comme un fichier `.env` :

```sh
# un commentaire
API_KEY=abc123
PUBLIC_URL={url}
```

Elles sont chiffrées sur le serveur et cachées dans les journaux. Les enregistrer redéploie l'environnement.

- `{url}` devient l'adresse de l'environnement. Si tu changes le domaine principal, l'application est redéployée avec la nouvelle adresse.
- `DATABASE_URL` et `REDIS_URL` sont ajoutées quand l'environnement a ces bases. Écris-les toi-même pour les remplacer.

## Partagées par tout le projet

La seconde zone contient les variables que tous les environnements reçoivent. Quand un nom est dans les deux, c'est l'environnement qui gagne. Un changement ici s'applique au prochain déploiement de chaque environnement.

Les aperçus des pull requests ne reçoivent jamais les variables partagées, car ils lancent du code que personne n'a encore accepté.
