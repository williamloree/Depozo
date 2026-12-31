---
title: "Serveur"
description: "La place, les alertes et la version."
order: 9
group: server
---

La page **Serveur** est réservée au propriétaire : la place, les alertes et les [mises à jour](updates.html). Les courbes de la machine sont dans [Monitoring](monitoring.html).

## Place

Docker garde des images et un cache de construction qui grossissent avec le temps.

- **Supprimer les vieilles images de Depozo** efface les versions auxquelles tu ne peux plus revenir. Rien d'autre n'est touché.
- **Vider le cache de construction** libère plus de place. Ce cache est partagé par tous les programmes qui utilisent Docker sur la machine : les prochaines constructions seront plus lentes.

## Alertes

Donne l'adresse d'un webhook (une adresse qui reçoit des messages), et Depozo prévient quand :

- un déploiement, une sauvegarde ou une tâche échoue ;
- une application ne répond plus depuis deux minutes, puis quand elle revient ;
- le disque est plein à 90 %.

Avec Discord : ouvre les réglages d'un salon, puis **Intégrations**, **Webhooks**, et copie l'adresse. Slack, Mattermost et des outils comme n8n marchent aussi : ils reçoivent `{"text": "…"}`.

Si tout le serveur s'arrête, Depozo ne peut pas te prévenir. Pour ça, surveille-le depuis ailleurs.
