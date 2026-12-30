# Contrat : adresses

| Adresse | Accès |
| --- | --- |
| `/<dépôt>.git/…` | Git, clé d'accès en mot de passe HTTP |
| `/api/v1/…` | JSON, `Authorization: Bearer <clé>` ; utilisé par le CLI et MCP |
| `/<dépôt>`, `/<dépôt>/issues`, `/pulls`, `/ci`, `/settings` | Session web |
| `/<dépôt>/releases` | Public si activé |
| `/<dépôt>/releases/latest/download/<fichier>` | Public si activé, adresse fixe |
| `/healthz` | Public, « ok » |
| `<site>.pages.<domaine>/…` | Public si activé ; aucune autre route sur cet hôte |

- Pas de droit de lecture = 404, comme un dépôt qui n'existe pas. Lecture sans droit d'agir = 403.
- Erreurs de l'API : `{"error": "message"}`.
- Fichiers bruts : servis en texte ou en pièce jointe, avec `nosniff` et une CSP `sandbox`.
- Cookie de session lié à l'hôte principal (`__Host-`), jamais envoyé aux sites.

## Réglages du serveur

| Variable | Rôle |
| --- | --- |
| `DEPOZO_URL` | Adresse publique, obligatoire, ex. `https://code.exemple.fr` |
| `DEPOZO_PAGES_DOMAIN` | Domaine des sites, ex. `pages.exemple.fr` ; absent = fonction éteinte |
| `DEPOZO_TLS=auto` | HTTPS automatique sur 80 et 443 ; absent = HTTP sur 8080 derrière un proxy |
