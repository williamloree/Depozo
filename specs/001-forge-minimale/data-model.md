# Données

Volume `/data` : `depozo.db`, `secret.key`, `repos/<id>.git`, `releases/<id>/`, `pages/<dépôt>/`, `logs/<exécution>.log`, `certs/`.
Les dossiers portent des identifiants, jamais des noms saisis : renommer un dépôt ne déplace rien.

| Table | Champs principaux | Règles |
| --- | --- | --- |
| `users` | nom, mot de passe haché, `is_owner`, `disabled_at` | Nom unique ; un seul propriétaire |
| `sessions` | empreinte, membre, expiration | 30 jours ; supprimées au retrait du membre |
| `tokens` | nom de l'appareil, empreinte, membre, dernière utilisation | Révocation = suppression |
| `invites` | empreinte, expiration, utilisé le | 7 jours, une fois |
| `repos` | nom, description, branche principale, `protected`, `require_approval`, `ci_enabled`, `releases_public`, `pages_enabled`, `pages_host`, webhook chiffré | Nom unique sur le serveur, mots réservés refusés ; `pages_host` unique |
| `access` | dépôt, membre, niveau `read`, `write`, `admin` | Un niveau par couple |
| `items` | dépôt, numéro, type `issue` ou `pull`, titre, texte, auteur, état `open`, `closed`, `merged` | Numéro unique par dépôt, attribué dans une transaction |
| `pulls` | item, branche source, branche cible, commit de tête, commit de fusion | Même dépôt ; une seule ouverte par couple de branches |
| `comments` | item, auteur, texte, et pour une ligne : commit, fichier, côté, numéro | « Dépassé » calculé à l'affichage |
| `approvals` | pull request, membre, commit | Valable seulement pour le commit de tête actuel |
| `runs` | dépôt, commit, branche, état `queued`, `running`, `passed`, `failed`, dates | Au démarrage, `running` devient `failed` |
| `secrets` | dépôt, nom, valeur chiffrée (AES-GCM) | Jamais relue par l'API |
| `releases` | dépôt, tag, titre, notes, date | Un par tag existant |
| `assets` | release, nom, taille, SHA-256 | Nom unique par release |

`secret.key` chiffre les secrets. Elle est dans la sauvegarde, sinon ils seraient perdus : **le fichier de sauvegarde est donc à garder en lieu sûr**.

## Droits

| Action | Visiteur | Lecture | Écriture | Gestion | Propriétaire |
| --- | --- | --- | --- | --- | --- |
| Releases et site publics | oui | oui | oui | oui | oui |
| Lire, cloner, créer une issue, commenter | – | oui | oui | oui | oui |
| Pousser, pull request, approuver, fusionner, release | – | – | oui | oui | oui |
| Membres du dépôt, secrets, protection, publication, suppression | – | – | – | oui | oui |
| Activer la CI, inviter, retirer un membre, sauvegarder | – | – | – | – | oui |
