---
title: "Premier projet"
description: "Créer un projet depuis ton code, un import, un outil prêt à l'emploi ou une image."
order: 2
group: begin
---

Clique sur **Nouveau projet**. Depozo pose une seule question : d'où vient-il ?

| Choix | Quand |
|---|---|
| **Mon code** | Tu commences un dépôt, ou tu as un dossier sur ton ordinateur. |
| **Importer** | Le code est sur GitHub, GitLab ou un autre serveur. Les branches et les tags sont copiés, pas les issues. |
| **Outil prêt à l'emploi** | Tu veux Umami, Kaneo, Uptime Kuma ou n8n. Tout est rempli d'avance. |
| **Image ou compose** | Tu veux une autre image publique, ou tu as un `compose.yml`. |

Les deux derniers créent un projet **sans dépôt** : son menu n'a ni code, ni pull requests, ni CI. Tu peux ajouter un dépôt plus tard, dans les réglages du projet.

## Envoyer ton code

Télécharge la ligne de commande depuis la [dernière release](https://github.com/williamloree/Depozo/releases/latest), puis :

```sh
depozo login https://code.exemple.fr
cd mon-projet
depozo repo create --push
```

Ensuite, `git push` et `git pull` marchent comme d'habitude.

## Le mettre en ligne

1. Dans le projet, ouvre **Services** et autorise le projet à lancer des programmes. Seul le propriétaire du serveur peut le faire : toute personne qui peut écrire dans le projet pourra alors lancer des programmes sur le serveur.
2. Crée l'environnement `prod` et choisis la branche qu'il suit.
3. Depozo construit l'application, la démarre et affiche son adresse.

À partir de là, chaque push sur cette branche met l'environnement à jour.

Un fichier `Dockerfile` dit à Depozo comment construire l'application. Un simple site avec un `index.html` n'en a pas besoin.

## Tester avant de mettre en ligne

Ajoute un fichier `.depozo.yml` au dépôt :

```yaml
steps:
  - image: node:24-alpine
    run: npm ci && npm test
```

Un commit n'est déployé que si ses étapes réussissent.

## Inviter quelqu'un

Dans **Membres**, crée un lien d'invitation. Un nouveau membre ne voit rien tant que tu ne partages pas un projet avec lui, dans ses réglages : lecture, écriture ou gestion.
