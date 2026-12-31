---
title: "Tâches"
description: "Lancer une commande à certaines heures."
order: 7
---

Une tâche lance une commande toute seule, dans un conteneur de l'environnement. Jamais sur le serveur lui-même.

Exemples : nettoyer de vieux fichiers, envoyer un résumé chaque matin, importer des données toutes les heures.

## L'horaire

Cinq champs : minute, heure, jour du mois, mois, jour de la semaine. C'est le format « cron ».

| Texte | Quand |
|---|---|
| `*/15 * * * *` | toutes les 15 minutes |
| `0 3 * * *` | chaque jour à 3 h |
| `0 9 * * 1-5` | à 9 h du lundi au vendredi |
| `0 3 1 * *` | le 1er du mois à 3 h |

La page montre l'heure du serveur. Pour changer son fuseau, règle `TZ` à l'[installation](install.html#réglages).

## Bon à savoir

- La commande passe par `sh`, donc l'image doit en avoir un. Elle reçoit les variables de l'environnement.
- Une tâche ne tourne jamais deux fois en même temps, et n'est plus suivie après une heure.
- Ce qui a été manqué pendant un arrêt de Depozo n'est pas rattrapé.
- Les journaux des 20 derniers passages sont gardés. *Lancer maintenant* est le meilleur moyen d'essayer.
