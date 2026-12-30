<p align="center"><img src="assets/logo.svg" width="96" height="96" alt=""></p>

<h1 align="center">Depozo</h1>

<p align="center">Ton GitHub privé, sur ton serveur : dépôts, pull requests, issues, CI, releases et sites. Un seul conteneur, environ 10 Mo de mémoire.</p>

<p align="center">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.26-00add8?logo=go&logoColor=white">
  <img alt="Docker" src="https://img.shields.io/badge/Docker-amd64%20%7C%20arm64-2496ed?logo=docker&logoColor=white">
  <a href="https://github.com/williamloree/Depozo/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/williamloree/Depozo?label=release"></a>
  <a href="https://github.com/williamloree/Depozo/actions/workflows/ci.yml"><img alt="Build" src="https://github.com/williamloree/Depozo/actions/workflows/ci.yml/badge.svg"></a>
  <img alt="Mémoire" src="https://img.shields.io/badge/m%C3%A9moire-10%20Mo-5fa04e">
  <img alt="Licence" src="https://img.shields.io/badge/licence-MIT-blue">
</p>

<p align="center">Fait par William Loree. · <a href="README.en.md">English</a></p>

![La page d'un dépôt dans Depozo, avec des données d'exemple : les onglets avec le nombre d'issues et de pull requests ouvertes, le bouton Cloner, le dernier commit de chaque fichier, le README, et à droite la description et la dernière release.](assets/screenshots/depot.png)

Depozo garde ton code chez toi, pour toi et les proches que tu invites. Le serveur, la ligne de commande et le serveur MCP sont un seul programme. Il n'y a pas de base de données à installer : tout tient dans un volume Docker.

Le code reste toujours privé. Tu peux quand même ouvrir au public les releases d'un dépôt, pour que tout le monde télécharge ton appli, ou publier son site sur un sous-domaine.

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

La ligne `docker.sock` ne sert qu'à la CI : retire-la si tu n'en veux pas. Avec Docker Compose, pars de [compose.yml](compose.yml).

| Variable | Rôle |
|---|---|
| `DEPOZO_URL` | L'adresse publique. Obligatoire. |
| `DEPOZO_TLS=auto` | Depozo obtient ses certificats Let's Encrypt et écoute sur 80 et 443. |
| `DEPOZO_PAGES_DOMAIN` | Le domaine des sites publiés. Sans lui, les sites sont éteints. |

**Derrière un proxy** (Traefik, Caddy, Dokploy) : retire `DEPOZO_TLS`, envoie le trafic sur le port 8080 et laisse le proxy gérer le HTTPS. Ne publie pas le port 8080 directement : Depozo y fait confiance à l'en-tête `X-Forwarded-For`.

## Premiers pas

Télécharge la ligne de commande depuis la [dernière release](https://github.com/williamloree/Depozo/releases/latest) (Windows, macOS, Linux), renomme-la `depozo` et range-la dans un dossier de ton `PATH`. Les empreintes sont dans `SHA256SUMS`.

```sh
depozo login https://code.exemple.fr
cd mon-projet
depozo repo create --push
```

C'est tout : `git push` et `git pull` marchent ensuite sans rien régler.

## Ce que tu peux faire

| Fonction | En bref |
|---|---|
| **Dépôts** | Privés, par HTTPS. Fichiers colorés, commits, branches, tags, README. |
| **Proches** | Un lien d'invitation, puis un droit par dépôt : lecture, écriture ou gestion. |
| **Pull requests** | Commentaires par ligne, approbation, fusion ou squash, branche principale protégée. |
| **Issues** | En Markdown, avec discussion. |
| **CI** | Un fichier court, des étapes dans Docker, des secrets masqués dans le journal. |
| **Releases** | Notes, fichiers et SHA-256, publics si tu le veux. |
| **Sites** | La branche `pages`, ou un dossier produit par la CI. |
| **Import** | Branches et tags depuis GitHub ou GitLab, par HTTPS. |
| **Sauvegarde** | Tout le serveur dans un fichier, avec `depozo backup`. |

L'interface est en français et en anglais, claire ou sombre selon ton système.

![Une pull request : les onglets Discussion, Commits et Changements, un commentaire posé sur la ligne 6 de main.go, puis les boutons Fusionner, Fusionner en un seul commit et Approuver.](assets/screenshots/pull-request.png)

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

```sh
claude mcp add depozo -- depozo mcp
```

L'assistant peut lire le code, les discussions et les journaux de CI, ouvrir des issues et des pull requests, et commenter. Il ne peut ni fusionner, ni supprimer, ni changer un réglage.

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

```sh
docker pull ghcr.io/williamloree/depozo
docker rm -f depozo   # tes données restent dans le volume
```

Relance ensuite la commande d'installation. Fais une sauvegarde avant.

Pour restaurer, pars d'un volume vide :

```sh
docker run --rm -i -v depozo-neuf:/data ghcr.io/williamloree/depozo restore - < sauvegarde.tar.gz
```

Pour publier une version : pousser un tag `v…` sur ce dépôt. GitHub construit la ligne de commande et l'image.

## Comment ça marche

| Dossier | Rôle |
|---|---|
| `cmd/depozo` | Le programme : serveur, ligne de commande et mode démo |
| `internal/server` | Pages, API, Git par HTTPS, sites et releases |
| `internal/gitx` | Lance le vrai `git` : lecture, fusion, import |
| `internal/ci` | Lit `.depozo.yml` et pilote Docker |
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
| Mémoire après usage | 14 Mo |
| Page d'un dépôt de 10 000 commits | 14 à 18 ms (85 ms à la première visite) |
| Page la plus lente ensuite (commits, page 150) | 50 ms |
| Style, script et icônes de l'interface | 27 Ko, sans framework |
| Image Docker | 45 Mo |

Relevés le 30/12/2026 sur une seule machine (Docker Desktop, Windows 11), avec 50 dépôts : à titre indicatif. Refais-les avec `scripts/bench.sh`.

## Sécurité

- **CI** : toute personne qui peut pousser dans un dépôt dont la CI est allumée peut lancer des programmes sur ton serveur et lire les secrets de ce dépôt. Ne l'allume qu'avec des gens de confiance.
- **docker.sock** : ce fichier donne à Depozo le contrôle de Docker, donc de la machine. Les étapes de CI n'y ont pas accès.
- **Mots de passe** : hachés avec Argon2id. Les clés d'accès sont hachées, les secrets chiffrés.
- **Sauvegarde** : elle contient la clé de chiffrement. Garde-la en lieu sûr.
- **Réseau** : Let's Encrypt pour les certificats, ton adresse de déploiement, les imports que tu demandes, et les images Docker de ta CI. Aucune télémétrie.

Quelqu'un a perdu son mot de passe ? `docker exec depozo depozo reset-password <nom>`

## Compiler

Il faut Go 1.26 et `git`.

```sh
go run ./cmd/depozo serve --demo      # http://localhost:8080, données inventées
go vet ./... && go test ./...
DEPOZO_LIVE=1 go test ./internal/ci   # avec un vrai Docker, sous Linux ou macOS
docker build -t depozo .
```

Les spécifications, écrites avec [Spec Kit](https://github.com/github/spec-kit), sont dans `specs/`.

## Limites connues

- Première version : les gros envois derrière un proxy et l'appel de déploiement n'ont pas encore été essayés en conditions réelles.
- Une seule exécution de CI à la fois.
- L'import reprend le code, pas les issues ni les pull requests.
- Pas de SSH, de forks, de Git LFS, de wiki, de tableaux de projet ni d'e-mails. Si tu en as besoin, regarde [Forgejo](https://forgejo.org) ou GitLab.

## Licence

[MIT](LICENSE).
