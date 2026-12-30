# Plan : Depozo v1

**Dossier** : `001-forge-minimale` | **Date** : 2026-12-30 | **Spec** : [spec.md](spec.md)

## Résumé

Un exécutable Go qui sert le site, l'API et Git, lance la CI dans des conteneurs voisins et fait aussi office de CLI. Décisions et alternatives : [research.md](research.md).

## Contexte technique

- **Langage** : Go 1.26
- **Dépendances** : `modernc.org/sqlite`, `goldmark`, `chroma`, `goccy/go-yaml`, `golang.org/x/crypto`, `golang.org/x/term` (saisie du mot de passe), SDK MCP Go
- **Stockage** : SQLite et dépôts Git nus dans `/data`
- **Tests** : `go test`, avec de vrais dépôts Git temporaires et un vrai client `git`
- **Cibles** : image Linux amd64 et arm64 ; CLI Windows, macOS, Linux
- **Objectifs** : moins de 60 Mo au repos, pages en moins de 100 ms
- **Échelle** : une dizaine de membres, quelques centaines de dépôts

## Contrôle de la constitution

| Principe | Respect |
| --- | --- |
| I. Privé par défaut | Une seule fonction de contrôle des droits, table de tests qui parcourt toutes les routes |
| II. Une commande | Un exécutable, un conteneur, un volume |
| III. Git reste Git | Vrai `git`, dépôts nus standards |
| IV. Ne jamais perdre de code | `update-ref` conditionnel, sauvegarde sous verrou, test de restauration |
| V. Simple | Sept dépendances directes, pas de framework web |
| VI. Code des autres | Socket jamais transmis, sites sur un autre hôte, HTML échappé |

Aucun écart à justifier.

## Structure

```text
cmd/depozo/main.go     commandes
internal/store/        SQLite, migrations, requêtes
internal/auth/         mots de passe, clés, sessions, droits
internal/gitx/         appels à git : lecture, diff, fusion, import
internal/server/       routes web, API, Git, sites, HTTPS
internal/server/web/   gabarits HTML, CSS, JavaScript, textes en/fr (embarqués)
internal/ci/           lecture de .depozo.yml, file d'attente, API Docker
internal/backup/       sauvegarde et restauration
internal/client/       client de l'API, commandes du CLI, MCP
Dockerfile, compose.yml, .github/workflows/
```

Les tests sont à côté du code (`*_test.go`), comme le veut Go.

## Points de fonctionnement

- **Image** : Alpine avec `git`. Démarre en root pour régler les droits du volume et du socket, puis passe à un utilisateur ordinaire.
- **Sauvegarde** : bloque les écritures le temps de la copie, base copiée avec `VACUUM INTO`.
- **Réglages Git du serveur** : objets vérifiés à la réception, hooks des dépôts importés ignorés.
- **Mise à jour** : `docker pull` et relance ; la base migre seule au démarrage.

## Risques

1. **CI** : la partie la plus sensible. Elle arrive après un cœur déjà utilisable, et passe en revue de sécurité avant toute mise en ligne.
2. **Sites derrière Dokploy** : certificats à régler à la main, voir `research.md`.
3. **Périmètre** : la v1 est large. Chaque phase de `tasks.md` donne une version utilisable, on peut s'arrêter après n'importe laquelle.
