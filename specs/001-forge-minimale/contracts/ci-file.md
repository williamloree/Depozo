# Contrat : `.depozo.yml`

Le plus petit fichier utile :

```yaml
steps:
  - image: golang:1.26
    run: go test ./...
```

Complet :

```yaml
steps:
  - name: tests            # facultatif
    image: node:24
    run: |                 # exécuté par sh, arrêt à la première erreur
      corepack enable
      pnpm install --frozen-lockfile
      pnpm test
      pnpm build

# La suite : branche principale seulement, si toutes les étapes passent
docker:
  image: ghcr.io/moi/app   # tags : latest et commit court
  file: Dockerfile         # facultatif
pages: dist                # dossier publié comme site
deploy: true               # appelle le webhook du dépôt, en dernier
```

- Déclenché par chaque envoi de branche. Une pull request montre le résultat de son dernier commit.
- Le code est dans `/work`, partagé entre les étapes.
- Variables : `CI=true`, `DEPOZO_REPO`, `DEPOZO_BRANCH`, `DEPOZO_SHA`, et les secrets du dépôt sous leur nom.
- Registre : secrets `REGISTRY_USER` et `REGISTRY_PASSWORD`.
- Limites : 30 minutes par exécution, 2 Go de mémoire par étape.
- Clé inconnue ou type faux : échec avec le numéro de ligne.
