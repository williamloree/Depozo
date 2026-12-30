# Essai de bout en bout

Commandes visées ; elles marcheront une fois le code écrit.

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

1. Le dépôt s'affiche ; en navigation privée, il est introuvable.
2. Inviter un second compte en lecture : il clone, il ne peut pas pousser.
3. Ouvrir une pull request, commenter une ligne, approuver, fusionner en squash.
4. Activer la CI, pousser le fichier minimal : vert ; casser un test : rouge et fusion bloquée si la branche est protégée.
5. Publier un exe, le télécharger en navigation privée, comparer le SHA-256.
6. Publier une branche `pages`, ouvrir le site.
7. `depozo backup`, restaurer dans un second volume, comparer les branches.
8. `docker stats depozo` au repos : moins de 60 Mo.
