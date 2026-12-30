# Contrat : ligne de commande

Dans un dossier Git, le dépôt est déduit de `origin` ; sinon `--repo <nom>`. Les listes acceptent `--json`. Code de sortie : 0 réussi, 1 erreur, 2 mauvaise utilisation.

| Commande | Effet |
| --- | --- |
| `depozo login <adresse>` | Demande nom et mot de passe, crée une clé pour ce PC, règle Git pour cette adresse |
| `depozo logout` | Révoque la clé de ce PC |
| `depozo repo create [nom] [--push]` | Crée le dépôt, ajoute `origin`, envoie la branche |
| `depozo repo list` / `clone <nom>` / `import <adresse>` | Lister, cloner, importer |
| `depozo issue list` / `create` / `view <n>` / `comment <n>` / `close <n>` | Issues |
| `depozo pr list` / `create` / `view <n>` / `checkout <n>` | Pull requests |
| `depozo pr approve <n>` / `merge <n> [--squash]` | Relire et fusionner |
| `depozo ci status` / `logs [exécution]` | CI de la branche ; journal en direct |
| `depozo release create <tag> [fichiers…]` / `list` | Releases |
| `depozo backup > fichier.tar.gz` | Sauvegarde complète (propriétaire) |
| `depozo mcp` | Serveur MCP local |

Sur le serveur, dans le conteneur : `depozo serve`, `depozo restore <fichier>` (volume vide exigé), `depozo reset-password <nom>`.

## Outils MCP

`list_repos`, `read_file`, `list_issues`, `get_issue`, `create_issue`, `list_pulls`, `get_pull` (avec les différences), `create_pull`, `add_comment`, `get_ci_log`.
