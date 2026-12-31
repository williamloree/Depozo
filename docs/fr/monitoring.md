---
title: "Monitoring"
description: "Courbes, journaux et conteneurs."
order: 6
group: apps
---

## Le serveur

**Monitoring**, dans le menu, est réservé au propriétaire. En haut : processeur, mémoire, disque, swap (du disque utilisé comme mémoire en plus) et charge. Dessous, les mêmes choses sur 1 heure, 24 heures ou 7 jours, avec une couleur par service pour voir tout de suite lequel prend le plus.

Passe la souris sur une courbe pour lire ses valeurs. La page se met à jour toutes les minutes.

## Un environnement

| Onglet | Ce qu'il montre |
|---|---|
| **Conteneurs** | Chaque conteneur, son état, sa mémoire et son processeur. Tu peux en redémarrer un seul. |
| **Journaux** | Les 300 dernières lignes d'un conteneur, mises à jour toutes les 3 secondes. |
| **Monitoring** | Le processeur, la mémoire et le réseau sur 1 heure, 24 heures ou 7 jours. |

## Lire les courbes

Il y a une mesure par minute, gardée 7 jours. 100 % = un processeur entier : une application qui en utilise deux affiche 200 %.

Un trou dans une courbe veut dire que Depozo ou l'application était arrêté.

Pour être prévenu quand une application tombe, règle les [alertes](server.html#alertes).
