# Recherche et décisions

Versions relevées le 2026-12-30.

| Sujet | Décision | Pourquoi | Écarté |
| --- | --- | --- | --- |
| Programme | Un seul exécutable `depozo` ; `depozo serve` lance le serveur | Une version, une publication | Deux exécutables |
| Git côté serveur | Le vrai `git`, lancé directement (`upload-pack` et `receive-pack`, option `--stateless-rpc`) | Protocole complet, presque aucun code ; `git http-backend` via `net/http/cgi` refuse les gros envois découpés | go-git (réécriture partielle de Git) |
| Fusion | `git merge-tree --write-tree`, `git commit-tree`, puis `git update-ref` avec l'ancienne valeur | Sans copie de travail ; refus si la branche a bougé | Cloner puis fusionner |
| Détection des envois | Comparer les refs avant et après, sous un verrou par dépôt | Pas de communication avec un hook | Hook post-receive |
| Branche protégée | Petit hook `pre-receive` commun à tous les dépôts | Message clair dans le terminal | `receive.hideRefs` (message obscur) |
| Base | SQLite, `modernc.org/sqlite` 1.64.0, sans CGO | Un fichier, compilation facile pour chaque système | Postgres |
| Web | `net/http`, `html/template`, très peu de JavaScript | Léger, échappement automatique | React |
| CSRF | `http.CrossOriginProtection` (bibliothèque standard) | Les sites publiés sont sur un domaine voisin : `SameSite` seul ne protège pas | Jetons dans chaque formulaire |
| Markdown | `goldmark` 1.8.8, sans HTML brut | Sûr par défaut | Ajouter un nettoyeur HTML |
| Couleurs du code | `chroma` 2.27.0 | Fait côté serveur | highlight.js |
| Mots de passe | argon2id, `golang.org/x/crypto` 0.62.0 | Pratique actuelle | |
| Clés d'accès | 32 octets aléatoires, seule l'empreinte SHA-256 est gardée | Clé trop longue pour être devinée | |
| HTTPS | `autocert` (dans `x/crypto`) si demandé, sinon proxy | Vraie installation en une commande, sites compris | Imposer un proxy |
| Lecture YAML | `goccy/go-yaml` 1.19.2 | Donne la ligne fautive | `yaml.v3` |
| MCP | SDK Go officiel 1.9.1, en local (`depozo mcp`) | Réutilise la connexion du CLI | Serveur MCP distant |
| Clé sur le PC | Fichier lisible par l'utilisateur seul ; `depozo` sert d'assistant d'identification à Git | Marche pareil partout | Coffre de chaque système |

## CI et sécurité

- Depozo parle au Docker du serveur par son socket (point d'accès local), avec `net/http` : pas de client Docker dans l'image.
- **Donner ce socket à Depozo revient à lui donner tous les droits sur le serveur.** Il est donc facultatif : sans lui, tout marche sauf la CI.
- Les étapes ne reçoivent jamais ce socket. Elles tournent sur un réseau à part, sans privilèges, avec limites de mémoire, de processus et de durée.
- Le code est copié dans un volume temporaire propre à l'exécution, partagé entre ses étapes, puis supprimé.
- `docker build` est lancé par Depozo dans un conteneur `docker:cli` avec une commande fixe : le dépôt fournit le Dockerfile, pas la commande.
- Une étape garde l'accès à Internet et peut joindre les ports publiés du serveur. Un conteneur n'est pas une machine virtuelle : d'où l'activation réservée au propriétaire.

## Accès réseau sortants

- **Import** : HTTPS seulement, adresses privées refusées, adresse vérifiée puis imposée à Git (`http.curloptResolve`), redirections refusées.
- **Webhook** : HTTPS, adresses privées refusées au moment de la connexion.

## Sites publics et certificats

- Avec HTTPS automatique : un certificat par site, demandé seulement pour les sites activés. Il faut un DNS générique `*.pages.<domaine>`.
- **Derrière Dokploy** : même DNS, mais il faut soit ajouter chaque site comme domaine dans Dokploy, soit régler un certificat générique dans Traefik. C'est la limite principale pour William.

## À vérifier pendant le développement

- Mémoire et vitesse réelles (SC-002, SC-003).
- De gros envois derrière Traefik (envois découpés testés sans proxy).
- Comportement du socket Docker avec un utilisateur non root dans l'image.
