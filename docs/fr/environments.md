---
title: "Environnements"
description: "Production, recette, dev et aperçus."
order: 3
group: apps
---

Un environnement est un exemplaire de l'application qui tourne, avec son adresse, ses variables, ses bases et ses dossiers. Crées-en autant que tu veux : `prod`, `recette`, `dev`.

## D'où vient l'application

| Source | Ce que ça fait |
|---|---|
| **Dockerfile** | Depozo construit l'image depuis le dépôt. |
| **Fichier compose** | Plusieurs conteneurs, décrits dans le dépôt. |
| **Image toute faite** | Une image publique. |
| **Fichier compose collé** | Plusieurs images publiques, sans dépôt. |

Dans un fichier compose, Depozo refuse ce qui pourrait toucher au serveur : dossiers de la machine, mode privilégié, réseau de l'hôte. Les volumes nommés sont gardés. Les ports ne sont pas ouverts : les visiteurs passent par l'adresse.

## Un déploiement

La nouvelle version démarre à côté de l'ancienne et ne prend sa place que si elle répond. Si elle échoue, l'ancienne reste en ligne.

Avec des dossiers à garder, l'ancienne version doit s'arrêter d'abord : il y a une courte coupure.

Les 5 dernières versions qui ont marché restent prêtes : dans **Déploiements**, un bouton en remet une en quelques secondes. Tes données, elles, ne reviennent pas en arrière : pour ça, utilise une [sauvegarde](backups.html).

## Copies

Plusieurs copies de la même application se partagent les visiteurs. Ce n'est pas possible avec des dossiers à garder, car deux copies écriraient dans les mêmes fichiers.

## Bases de données

Coche Postgres ou Redis quand tu crées l'environnement. L'application trouve l'adresse dans `DATABASE_URL` ou `REDIS_URL`. Une base n'est joignable que depuis son propre environnement.

Redis n'est pas sauvegardé : utilise-le comme cache.

## Dossiers à garder

Chaque version démarre avec des fichiers neufs. Écris dans *Dossiers à garder entre les versions* ce qui doit rester, comme `/app/uploads`.

## Aperçus

Dans les réglages du projet, active les aperçus : chaque pull request ouverte reçoit sa propre adresse, qui disparaît avec elle. Les aperçus ont leurs propres variables et ne reçoivent jamais celles de `prod`.
