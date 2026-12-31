# Plan 002

- **Moteur** : `internal/ci` parle déjà à l'API Docker. `deploy.go` met en ligne, `compose.go` lit les fichiers compose, `proxy.go` gère Traefik, `database.go` les bases. Aucune dépendance Go ajoutée.
- **Compose lu par Depozo** et non par `docker compose` : un fichier du dépôt pourrait sinon prendre le contrôle du serveur. Clé inconnue = refus.
- **Traefik** : un conteneur, fournisseur HTTP (il interroge Depozo toutes les 2 s). Pas de socket Docker.
- **Construction** : `docker build` dans le conteneur `docker:cli`, comme la CI, avec une commande fixe.
- **Bascule** : démarrer la nouvelle version, attendre qu'elle réponde depuis Traefik, changer la configuration, retirer l'ancienne. Avec un volume, l'ancienne est arrêtée d'abord : deux programmes ne doivent pas écrire dans les mêmes fichiers.
- **Données** : tables `envs`, `deploys`, `databases`.
- **Réglage** : `DEPOZO_APPS=http://apps.localhost` en local, `https://apps.exemple.fr` sur un serveur (Traefik prend alors 80 et 443 et sert aussi Depozo).
