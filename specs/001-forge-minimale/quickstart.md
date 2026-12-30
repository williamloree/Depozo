# Essai de bout en bout

Tant que l'image n'est pas publiée : `docker build -t ghcr.io/williamloree/depozo .`

**Serveur nu** (CI comprise ; retirer la ligne `docker.sock` pour s'en passer) :

```sh
docker run -d --name depozo --restart unless-stopped \
  -p 80:80 -p 443:443 -v depozo:/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e DEPOZO_TLS=auto -e DEPOZO_URL=https://code.exemple.fr \
  -e DEPOZO_PAGES_DOMAIN=pages.exemple.fr \
  ghcr.io/williamloree/depozo
docker logs depozo   # lien de configuration
```

**Derrière Dokploy** : même image sans `DEPOZO_TLS`, port 8080, volume sur `/data`.

**PC** :

```sh
depozo login https://code.exemple.fr
cd mon-projet && depozo repo create --push
```

## À observer

1. Le dépôt s'affiche ; en navigation privée, on ne voit que la page de connexion, comme pour un dépôt qui n'existe pas.
2. Inviter un second compte en lecture : il clone, il ne peut pas pousser.
3. Ouvrir une pull request, commenter une ligne, approuver, fusionner en squash.
4. Activer la CI, pousser le fichier minimal : vert ; casser un test : rouge et fusion bloquée si la branche est protégée.
5. Publier un exe, le télécharger en navigation privée, comparer le SHA-256.
6. Publier une branche `pages`, ouvrir le site.
7. `depozo backup`, restaurer dans un second volume, comparer les branches.
8. `docker stats depozo` au repos : moins de 60 Mo.

## Résultats du 30/12/2026 (en local, Docker Desktop)

Déroulé par les tests automatiques et par un conteneur réel : points 1 à 8.

| Mesure (`scripts/bench.sh`, 50 dépôts dont un de 10 000 commits) | Résultat | Objectif |
| --- | --- | --- |
| Mémoire au repos | 10 Mo | 60 Mo |
| Page la plus lente (commits, page 150) | 56 ms | 100 ms |
| Autres pages | 4 à 21 ms | 100 ms |
| Image Docker | 45 Mo | |

Pas encore vérifié : vrai certificat HTTPS, serveur en ligne derrière Dokploy, macOS.
