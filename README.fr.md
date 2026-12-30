# Depozo

[English](README.md)

Une petite forge Git privée, pour vous et vos proches. Un seul conteneur, environ 10 Mo de mémoire, aucune base de données à installer.

![Une pull request](docs/pull.png)

- **Dépôts privés** par HTTPS, avec clés d'accès, invitations et droits par dépôt
- **Pull requests** : commentaires par ligne, approbation, squash, branche protégée
- **Issues** en Markdown
- **CI** dans un fichier court : conteneurs, secrets, images Docker, appel de déploiement
- **Releases** ouvrables à tous, le code restant privé
- **Un site public** par dépôt, sur son sous-domaine
- **Une ligne de commande** et un **serveur MCP** pour Claude et les autres assistants
- **Import** depuis GitHub ou GitLab, **sauvegarde** en une commande

## Installer

Faites pointer un domaine vers le serveur (et `*.pages.exemple.fr` pour les sites), puis :

```sh
docker run -d --name depozo --restart unless-stopped \
  -p 80:80 -p 443:443 -v depozo:/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e DEPOZO_TLS=auto -e DEPOZO_URL=https://code.exemple.fr \
  -e DEPOZO_PAGES_DOMAIN=pages.exemple.fr \
  ghcr.io/williamloree/depozo
docker logs depozo   # le lien qui crée le compte propriétaire
```

Sans CI, retirez la ligne `docker.sock`. **Derrière un proxy** (Traefik, Dokploy) : retirez `DEPOZO_TLS`, envoyez le trafic sur le port 8080 et ne publiez pas ce port directement.

## Utiliser

```sh
depozo login https://code.exemple.fr
cd mon-projet && depozo repo create --push
depozo help
```

La CI, les sites, la restauration et le développement sont décrits dans le [README anglais](README.md).

## À savoir avant d'allumer la CI

Toute personne qui peut pousser dans un dépôt dont la CI est allumée peut lancer des programmes sur votre serveur et lire les secrets de ce dépôt. Elle est éteinte au départ, et seul le propriétaire peut l'allumer.

[MIT](LICENSE)
