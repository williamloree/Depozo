---
title: "Suivi"
description: "Courbes, journaux et conteneurs d'un environnement."
order: 6
---

| Onglet | Ce qu'il montre |
|---|---|
| **Conteneurs** | Chaque conteneur, son état, sa mémoire et son processeur. Tu peux en redémarrer un seul. |
| **Journaux** | Les 300 dernières lignes d'un conteneur, mises à jour toutes les 3 secondes. |
| **Suivi** | Le processeur et la mémoire sur 1 heure, 24 heures ou 7 jours. |

Il y a une mesure par minute, gardée 7 jours. 100 % = un processeur entier : une application qui en utilise deux affiche 200 %.

Un trou dans une courbe veut dire que Depozo ou l'application était arrêté.

Pour être prévenu quand une application tombe, règle les [alertes](server.html#alertes).
