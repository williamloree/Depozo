<p align="center"><img src="assets/logo.svg" width="96" height="96" alt=""></p>

<h1 align="center">Depozo</h1>

<p align="center">Ton code et tes applications en ligne, sur ton serveur : dépôts, pull requests, issues, CI, releases, et des environnements qui se mettent à jour à chaque push.</p>

<p align="center">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.26-00add8?logo=go&logoColor=white">
  <img alt="Docker" src="https://img.shields.io/badge/Docker-amd64%20%7C%20arm64-2496ed?logo=docker&logoColor=white">
  <a href="https://github.com/williamloree/Depozo/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/williamloree/Depozo?label=release"></a>
  <a href="https://github.com/williamloree/Depozo/actions/workflows/ci.yml"><img alt="Build" src="https://github.com/williamloree/Depozo/actions/workflows/ci.yml/badge.svg"></a>
  <img alt="Mémoire" src="https://img.shields.io/badge/m%C3%A9moire-10%20Mo-5fa04e">
  <img alt="Licence" src="https://img.shields.io/badge/licence-MIT-blue">
</p>

<p align="center">Fait par William Loree. · <a href="README.en.md">English</a></p>

![La page des projets dans Depozo, avec des données d'exemple : le menu à gauche, puis trois cartes avec leur nom, leur description, leur date de création et leur nombre de services.](assets/screenshots/accueil.png)

![Un projet : ses services prod, dev et pr-1 avec leur adresse et leur état, puis les derniers commits.](assets/screenshots/projet.png)

![Le monitoring : jauges du processeur, de la mémoire et du disque, puis des courbes avec une couleur par service.](assets/screenshots/monitoring.png)

**[Documentation](https://williamloree.github.io/Depozo/fr/)**

Depozo garde ton code chez toi, pour toi et les proches que tu invites. Le serveur, la ligne de commande et le serveur MCP sont un seul programme. Il n'y a pas de base de données à installer : tout tient dans un volume Docker.

Le code reste toujours privé. Tu peux quand même ouvrir au public les releases d'un dépôt, pour que tout le monde télécharge ton appli, ou publier son site sur un sous-domaine.

Un projet peut aussi mettre son application en ligne : Depozo construit l'image, la démarre en une ou plusieurs copies, lui donne une adresse avec [Traefik](https://traefik.io) et la remplace à chaque push. Un projet peut aussi se passer de dépôt, pour un outil fait par d'autres comme Umami ou n8n.

## Essayer

```sh
docker run --rm -d --name depozo-essai -p 8080:8080 -e DEPOZO_URL=http://localhost:8080 ghcr.io/williamloree/depozo
docker logs depozo-essai   # le lien qui crée ton compte
```

## Installer

1. Fais pointer un domaine vers ton serveur, et `*.pages.exemple.fr` si tu veux des sites.
2. Lance Depozo :

   ```sh
   docker run -d --name depozo --restart unless-stopped \
     -p 80:80 -p 443:443 -v depozo:/data \
     -v /var/run/docker.sock:/var/run/docker.sock \
     -e DEPOZO_TLS=auto -e DEPOZO_URL=https://code.exemple.fr \
     -e DEPOZO_PAGES_DOMAIN=pages.exemple.fr \
     ghcr.io/williamloree/depozo
   ```

3. Ouvre le lien affiché par `docker logs depozo` : il crée le compte propriétaire et ne sert qu'une fois.

La ligne `docker.sock` sert à la CI et aux environnements : retire-la si tu n'en veux pas. Avec Docker Compose, pars de [compose.yml](compose.yml).

| Variable | Rôle |
|---|---|
| `DEPOZO_URL` | L'adresse publique. Obligatoire. |
| `DEPOZO_TLS=auto` | Depozo obtient ses certificats Let's Encrypt et écoute sur 80 et 443. |
| `DEPOZO_PAGES_DOMAIN` | Le domaine des sites publiés. Sans lui, les sites sont éteints. |
| `DEPOZO_APPS` | L'adresse sous laquelle vivent les environnements, comme `https://apps.exemple.fr`. Sans elle, ils sont éteints. |

**Avec les environnements**, Depozo lance lui-même Traefik, qui prend les ports 80 et 443 et gère le HTTPS de tout, Depozo compris. Il faut un serveur où rien d'autre n'utilise ces ports, et `*.apps.exemple.fr` qui pointe vers lui :

```sh
docker run -d --name depozo --restart unless-stopped -v depozo:/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e DEPOZO_URL=https://code.exemple.fr -e DEPOZO_APPS=https://apps.exemple.fr \
  ghcr.io/williamloree/depozo
```

**Derrière un proxy** (Traefik, Caddy, Dokploy) : retire `DEPOZO_TLS`, envoie le trafic sur le port 8080 et laisse le proxy gérer le HTTPS. Ne publie pas le port 8080 directement : Depozo y fait confiance à l'en-tête `X-Forwarded-For`.

## Premiers pas

Télécharge la ligne de commande depuis la [dernière release](https://github.com/williamloree/Depozo/releases/latest) (Windows, macOS, Linux), renomme-la `depozo` et range-la dans un dossier de ton `PATH`. Les empreintes sont dans `SHA256SUMS`.

```sh
depozo login https://code.exemple.fr
cd mon-projet
depozo repo create --push
```

C'est tout : `git push` et `git pull` marchent ensuite sans rien régler. La documentation complète est dans [docs/fr](docs/fr/index.md).

## Ce que tu peux faire

| Fonction | En bref |
|---|---|
| **Dépôts** | Privés, par HTTPS. Fichiers colorés, commits, branches, tags, README. |
| **Proches** | Un lien d'invitation, puis un droit par dépôt : lecture, écriture ou gestion. |
| **Pull requests** | Commentaires par ligne, approbation, fusion ou squash, branche principale protégée. |
| **Issues** | En Markdown, avec discussion. |
| **Projets** | Avec un dépôt pour ton code, ou sans dépôt pour un outil tout fait. |
| **Environnements** | Prod, recette, dev et autres. Variables, domaines et redirections, copies multiples, bases de données, retour arrière. |
| **Monitoring** | Courbes de 7 jours, conteneurs et journaux, pour chaque environnement et pour le serveur. Alertes vers Discord ou un webhook. |
| **Schedules** | Une commande à heure fixe, dans un conteneur. |
| **Aperçus** | Une adresse temporaire par pull request ouverte. |
| **CI** | Un fichier court, des étapes dans Docker, des secrets masqués dans le journal. |
| **Releases** | Notes, fichiers et SHA-256, publics si tu le veux. |
| **Sites** | La branche `pages`, ou un dossier produit par la CI. |
| **Import** | Branches et tags depuis GitHub ou GitLab, par HTTPS. |
| **Sauvegardes** | Bases et dossiers chaque nuit, ici et sur Cloudflare R2 ou un stockage S3. Tout Depozo dans un fichier, avec `depozo backup`. |
| **Mise à jour** | Un bouton. Si la nouvelle version ne répond pas, l'ancienne revient. |

L'interface est en français et en anglais, claire ou sombre selon ton système.

![Une pull request : le lien vers son aperçu en ligne, les onglets Discussion, Commits et Changements, puis les boutons Fusionner et Fusionner en un seul commit.](assets/screenshots/pull-request.png)

### En ligne de commande

| Commande | Effet |
|---|---|
| `depozo repo list`, `clone`, `import` | Lister, cloner, importer |
| `depozo issue create "Titre"` | Ouvrir une issue |
| `depozo pr create`, `view 3 --diff`, `merge 3 --squash` | Proposer, relire, fusionner |
| `depozo ci logs` | Suivre la CI en direct |
| `depozo release create v1.0.0 app.exe` | Publier une version |
| `depozo backup > sauvegarde.tar.gz` | Tout sauvegarder |

`depozo help` donne la liste complète. Depozo complète `git`, il ne le remplace pas.

### Avec Claude

La page **MCP** de Depozo crée une clé et donne la commande à copier :

```sh
claude mcp add --transport http depozo https://code.exemple.fr/api/v1/mcp --header "Authorization: Bearer <ta clé>"
```

L'assistant peut lire le code, les discussions et les journaux, ouvrir des issues et des pull requests, créer un projet, déployer, redémarrer et planifier une tâche. Il a tes droits, mais ne peut ni fusionner, ni supprimer, ni changer un réglage, ni lire une variable. Avec la ligne de commande déjà connectée : `claude mcp add depozo -- depozo mcp`.

### Les environnements

Le propriétaire autorise un projet à lancer des programmes. Un environnement a ensuite quatre sources possibles :

- **Dockerfile** : Depozo construit l'image. Un simple site avec un `index.html` n'en a pas besoin.
- **Fichier compose** : plusieurs conteneurs. Depozo lit lui-même le fichier et refuse ce qui toucherait au serveur : dossiers de la machine, mode privilégié, réseau de l'hôte. Les ports ne sont pas ouverts, tout passe par l'adresse.
- **Image toute faite** : Umami, Kaneo, Uptime Kuma et n8n sont préréglés, toute image publique marche aussi.
- **Fichier compose collé** : plusieurs images publiques, sans dépôt.

Chaque push sur la branche met l'environnement à jour, après la CI si le dépôt en a une. La nouvelle version démarre à côté de l'ancienne et ne la remplace que si elle répond. Avec des dossiers à garder ou un volume, il y a une courte coupure : l'ancienne s'arrête d'abord. Les 5 dernières versions restent prêtes pour un retour arrière.

Postgres et Redis s'ajoutent en cochant une case. L'application trouve leur adresse dans `DATABASE_URL` et `REDIS_URL`. Postgres et les dossiers gardés sont sauvegardés chaque nuit, 7 copies au départ.

### La CI

Elle est éteinte au départ. Le propriétaire l'allume dépôt par dépôt, puis tu ajoutes `.depozo.yml` :

```yaml
steps:
  - image: golang:1.26
    run: go test ./...
docker:                      # facultatif, branche principale seulement
  image: ghcr.io/moi/appli   # connexion avec les secrets REGISTRY_USER et REGISTRY_PASSWORD
pages: dist                  # facultatif : publie ce dossier comme site
deploy: true                 # facultatif : appelle ton adresse de déploiement
```

Les étapes partagent un dossier et s'arrêtent à la première erreur, ou au bout de 30 minutes. Avec une branche protégée, une CI en échec bloque la fusion.

## Mises à jour

Le propriétaire voit « Nouvelle version » en bas du menu, lit ce qui change et clique sur « Mettre à jour ». Depozo copie sa base, télécharge l'image et redémarre. À la main :

```sh
docker pull ghcr.io/williamloree/depozo
docker rm -f depozo   # tes données restent dans le volume
```

Relance ensuite la commande d'installation.

Pour restaurer, pars d'un volume vide :

```sh
docker run --rm -i -v depozo-neuf:/data ghcr.io/williamloree/depozo restore - < sauvegarde.tar.gz
```

Après une restauration sur un nouveau serveur, déploie chaque environnement une fois, puis restaure ses données depuis son onglet Sauvegardes. `depozo backup` contient les copies présentes sur le serveur ; l'envoi vers R2 les range à part.

Pour publier une version : pousser un tag `v…` sur ce dépôt. GitHub construit la ligne de commande et l'image.

## Comment ça marche

| Dossier | Rôle |
|---|---|
| `cmd/depozo` | Le programme : serveur, ligne de commande et mode démo |
| `internal/server` | Pages, API, Git par HTTPS, sites et releases |
| `internal/gitx` | Lance le vrai `git` : lecture, fusion, import |
| `internal/ci` | Pilote Docker : CI, environnements, Traefik, sauvegardes, tâches, mesures et mise à jour |
| `internal/s3` | Le stockage distant |
| `internal/auth` | Mots de passe, clés, chiffrement et calcul des droits |
| `internal/store` | La base SQLite |
| `internal/backup` | Sauvegarde et restauration |
| `internal/client` | La ligne de commande et le serveur MCP |

- Chaque page et chaque appel de l'API passe par un seul contrôle des droits. Un test les rejoue tous avec six profils, du visiteur au propriétaire.
- Un dépôt auquel tu n'as pas accès et un dépôt qui n'existe pas donnent la même réponse.

## Ce que ça coûte

| | Mesure |
|---|---|
| Mémoire au repos | 10 Mo |
| Mémoire après usage | 17 Mo |
| Traefik, si les environnements sont allumés | 16 Mo de plus |
| Tableau de bord d'un dépôt de 10 000 commits | 13 ms |
| Son code | 22 ms (107 ms à la première visite) |
| Page la plus lente ensuite (commits, page 150) | 74 ms |
| Style, script et icônes de l'interface | 40 Ko, sans framework |
| Image Docker | 46 Mo |

Relevés le 31/12/2026 sur une seule machine (Docker Desktop, Windows 11), avec 50 dépôts : à titre indicatif. Refais-les avec `scripts/bench.sh`.

## Sécurité

- **Programmes** : toute personne qui peut pousser dans un dépôt autorisé peut lancer des programmes sur ton serveur et lire les secrets de ce dépôt. Ne l'allume qu'avec des gens de confiance.
- **docker.sock** : ce fichier donne à Depozo le contrôle de Docker, donc de la machine. Les étapes de CI et les applications n'y ont pas accès, Traefik non plus.
- **Applications** : une application en ligne est visible par toute personne qui a son adresse. Chaque environnement a son réseau, mais il peut joindre Internet et le réseau du serveur.
- **Mots de passe** : hachés avec Argon2id. Les clés d'accès sont hachées, les secrets chiffrés.
- **Sauvegarde** : elle contient la clé de chiffrement. Garde-la en lieu sûr.
- **Réseau** : Let's Encrypt pour les certificats, les adresses que tu donnes (déploiement, alertes, stockage), les imports que tu demandes, et les images Docker de ta CI et de tes environnements. Une fois par jour, Depozo demande à GitHub s'il existe une nouvelle version, sans rien dire de ton serveur ; tu peux le désactiver. Aucune télémétrie.

Quelqu'un a perdu son mot de passe ? `docker exec depozo depozo reset-password <nom>`

## Compiler

Il faut Go 1.26 et `git`.

```sh
go run ./cmd/depozo serve --demo      # http://localhost:8080, données inventées
go vet ./... && go test ./...
DEPOZO_LIVE=1 go test ./...           # avec un vrai Docker, sous Linux ou macOS
docker compose -f compose.local.yml up --build   # avec les environnements, sur http://*.apps.localhost:8000
docker build -t depozo .
```

Les spécifications, écrites avec [Spec Kit](https://github.com/github/spec-kit), sont dans `specs/`.

## Limites connues

- Première version : les gros envois derrière un proxy et l'appel de déploiement n'ont pas encore été essayés en conditions réelles.
- Les environnements n'ont tourné qu'en local : leur HTTPS n'a pas encore été essayé sur un vrai serveur. L'envoi des sauvegardes a été essayé avec un faux stockage S3, pas encore avec Cloudflare R2.
- Pas de terminal dans le navigateur, ni de gestion du DNS. Postgres et Redis seulement ; pour MySQL, passe par un fichier compose.
- Une seule exécution de CI et un seul déploiement à la fois. Un seul serveur, une trentaine d'environnements avec les réglages d'origine de Docker.
- Pas d'images privées venant d'un autre registre.
- L'import reprend le code, pas les issues ni les pull requests.
- Pas de SSH, de forks, de Git LFS, de wiki, de tableaux de projet ni d'e-mails. Si tu en as besoin, regarde [Forgejo](https://forgejo.org) ou GitLab.

## Licence

[MIT](LICENSE).
