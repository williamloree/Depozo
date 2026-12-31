# Plan 003

- **Projet = la table `repos`** avec une colonne `code` (0 : pas de dépôt). Les adresses `/{projet}/…` ne changent pas. Un seul endroit, `allow`, refuse les pages de code d'un projet sans dépôt.
- **Fichier compose collé** : genre d'environnement `stack`, le texte est dans la base.
- **Domaines** : table `domains` (un principal par environnement). `{url}` dans une variable est remplacé au déploiement.
- **Sauvegarde** : un `.tar.gz` par environnement (`postgres.sql` et `folders/`). Les conteneurs sont mis en pause pendant la copie des dossiers, sinon une base SQLite pourrait être copiée à moitié. Les anciens `.sql.gz` restent restaurables.
- **S3** : `internal/s3`, signature v4 écrite à la main (bibliothèque standard).
- **Suivi** : une mesure par minute, 7 jours gardés dans SQLite. La machine vient de `/proc`. Courbes en SVG faites par le serveur.
- **Tâches** : `docker exec` dans un conteneur de l'environnement, jamais sur le serveur.
- **Mise à jour** : un petit conteneur, lancé depuis l'image actuelle, remplace celui de Depozo, attend qu'il soit en bonne santé, sinon remet l'ancien et la base copiée juste avant.
- **Réseau** : la recherche de nouvelle version est le seul appel automatique vers Internet. Il s'éteint, et n'envoie rien.
