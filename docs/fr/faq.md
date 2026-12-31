---
title: "Questions"
description: "Réponses courtes aux questions fréquentes."
order: 12
group: server
---

### Mon code est-il public ?

Non. Sans compte, personne ne voit rien. Tu peux ouvrir les releases d'un dépôt, publier son site ou mettre une application en ligne : chaque choix est séparé, et le code reste privé.

### J'ai perdu mon mot de passe

```sh
docker exec depozo depozo reset-password <nom>
```

### Est-ce que je peux quitter Depozo ?

Oui. Les dépôts sont des dépôts Git ordinaires : `git clone` suffit. Les données d'un environnement sont un fichier avec un `postgres.sql` et tes dossiers, dans *Sauvegardes*.

### Mon application ne démarre pas

Ouvre **Déploiements**, puis celui qui a échoué : son journal dit pourquoi. Les raisons les plus courantes :

- elle écoute sur `127.0.0.1` au lieu de `0.0.0.0` ;
- elle écoute sur un autre port que celui de `EXPOSE` : écris-le dans les réglages ;
- elle a besoin de plus de mémoire que sa limite.

### Est-ce que je peux utiliser une image privée ?

Pas encore. Les images doivent être publiques, ou construites depuis ton dépôt.

### MySQL, plusieurs serveurs, un terminal dans le navigateur ?

Non. Depozo reste petit exprès. Pour MySQL, passe par un fichier compose : son volume est sauvegardé comme un dossier gardé.

### Comment signaler un problème ?

**Support**, en bas du menu, ouvre un formulaire sur GitHub avec ta version déjà remplie. Il est public : n'y écris pas de secret.
