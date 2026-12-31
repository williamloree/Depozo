---
title: "C'est quoi, Depozo ?"
description: "Un petit endroit privé pour ton code et tes applications, sur ton propre serveur."
order: 0
group: begin
---

Depozo garde ton code et met tes applications en ligne, sur un serveur qui t'appartient. C'est un seul programme, dans un seul conteneur Docker, qui prend environ 10 Mo de mémoire au repos.

Il sert à deux choses, ensemble ou séparément :

- **Ton code** : dépôts privés, pull requests, issues, tests automatiques (CI) et releases.
- **Ce que tu mets en ligne** : tes applications, et des outils faits par d'autres, comme Umami ou n8n. Chacun reçoit une adresse, le HTTPS, des sauvegardes et des courbes.

## Les mots à connaître

| Mot | Ce que ça veut dire |
|---|---|
| **Projet** | Une boîte pour une application ou un outil. Il a un dépôt, ou pas. |
| **Dépôt** | Le code d'un projet, avec son historique. C'est un dépôt Git ordinaire. |
| **Environnement** | Un exemplaire de l'application qui tourne : `prod` pour les visiteurs, `dev` pour essayer, ou un autre nom. |
| **Déploiement** | Le moment où une nouvelle version prend la place de l'ancienne. |
| **Conteneur** | Un programme dans sa propre boîte, lancé par Docker. Un environnement en a un ou plusieurs. |

## Par où commencer

1. [Installer Depozo](install.html) sur un serveur.
2. [Créer un premier projet](first-project.html).
3. [Lui donner ton domaine](domains.html), puis [régler les sauvegardes](backups.html).

Depozo est gratuit et open source, sous licence MIT. Il n'envoie de statistiques à personne.
