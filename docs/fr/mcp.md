---
title: "MCP"
description: "Laisser un assistant comme Claude utiliser Depozo à ta place."
order: 11
group: server
---

MCP est la façon dont les assistants comme Claude utilisent d'autres programmes. Tu peux alors écrire « mets Umami en ligne » ou « pourquoi la version dev échoue ? », et l'assistant le fait dans Depozo.

## Brancher Claude Code

1. Dans Depozo, ouvre **MCP** dans le menu et crée une clé.
2. Copie dans un terminal la commande affichée sur la page. Elle ressemble à ceci :

```sh
claude mcp add --transport http depozo https://code.example.com/api/v1/mcp --header "Authorization: Bearer <ta clé>"
```

Tout autre assistant qui sait se brancher à un serveur MCP par son adresse marche aussi : donne-lui la même adresse et le même en-tête.

Si la [ligne de commande](first-project.html#envoyer-ton-code) est déjà connectée sur ton ordinateur, cette version se passe de clé : `claude mcp add depozo -- depozo mcp`.

## Ce qu'il peut faire

| | |
|---|---|
| **Lire** | projets, services, fichiers, issues, pull requests, journaux, tâches planifiées, état du serveur |
| **Écrire** | projets, applications depuis une image, issues, pull requests, commentaires, tâches planifiées |
| **Lancer** | déployer, démarrer, arrêter, redémarrer |
| **Jamais** | fusionner, supprimer, changer les réglages, lire les variables |

L'assistant a tes droits : il ne voit et ne fait que ce que ton compte peut faire. Créer une application et lire l'état du serveur sont réservés au propriétaire.

> Une clé vaut un mot de passe. Pour arrêter un assistant, révoque sa clé dans **Compte et clés**.
