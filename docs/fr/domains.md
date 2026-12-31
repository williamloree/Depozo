---
title: "Domaines"
description: "Utiliser ton propre domaine, et rediriger les autres vers lui."
order: 5
group: apps
---

Chaque environnement a une adresse automatique, comme `boutique.apps.exemple.fr`. Dans l'onglet **Domaines**, tu peux ajouter la tienne.

## Ajouter un domaine

1. Écris son nom complet, comme `boutique.fr`.
2. Là où tu as acheté le domaine, crée l'enregistrement affiché par Depozo : type `A`, avec l'adresse du serveur.
3. La page dit quand le DNS (l'annuaire des domaines) pointe ici. Cela prend de quelques minutes à quelques heures.

Le HTTPS arrive tout seul, à la première visite qui suit.

## Plusieurs domaines

Le premier est l'**adresse principale** : c'est elle que `{url}` utilise. Pour les autres, tu choisis :

- **afficher l'application** à cette adresse aussi ;
- **rediriger** : les visiteurs sont envoyés vers l'adresse principale, sur la page qu'ils demandaient. C'est ce qu'il faut pour `www.boutique.fr`.

Un domaine ne peut appartenir qu'à un seul environnement.

## Quand ça ne marche pas

- *Le DNS ne pointe pas encore ici* : vérifie l'enregistrement. Si le domaine passe par le proxy de Cloudflare (nuage orange), la page ne peut pas reconnaître ton serveur : désactive le proxy, ou ignore le message.
- *Le navigateur se plaint du certificat* : l'enregistrement vient sans doute d'être créé. Attends quelques minutes et réessaie.

Sur ton propre ordinateur, un nom qui finit par `.localhost` marche sans DNS.
