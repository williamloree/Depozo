# Spécification : Depozo, forge Git privée et minimale

**Dossier** : `001-forge-minimale` | **Créée** : 2026-12-30 | **Statut** : validée par William le 2026-12-30

**Demande** : « un GitLab minimaliste » : dépôts privés sur son serveur avec Docker, petit site web, CLI en Go, clé d'identification, pull requests, issues, tests et CI/CD. Sans agents, projets, wikis ni insights. Meilleur que l'existant sur l'installation, la légèreté, l'interface et le CLI.

## Ce qui existe déjà

| Outil | Ce qu'il fait | Ce que Depozo fait autrement |
| --- | --- | --- |
| Gitea, Forgejo | Presque tout, y compris une CI proche de GitHub Actions | CI incluse dans le conteneur : pas de programme « runner » à installer et enregistrer à part. Beaucoup moins de menus |
| Gogs | Très léger | Il n'a pas de CI intégrée |
| OneDev | CI et issues dans une image | Écrit en Java, plus lourd |
| GitLab | Tout | Bien trop gros pour quelques personnes |

**À savoir** : Forgejo couvre déjà l'essentiel du besoin aujourd'hui. Depozo se justifie par la simplicité, pas par une fonction introuvable ailleurs.

## Parcours et tests

### US1 – Installer et envoyer son code (P1, premier jalon)

Le propriétaire lance une commande sur son serveur, ouvre l'adresse, crée son compte, puis envoie un dépôt depuis son PC.

**Pourquoi en premier** : sans cela, rien d'autre ne sert.

**Test indépendant** : serveur vide → dépôt visible dans le navigateur, en moins de 5 minutes.

1. **Étant donné** un serveur avec Docker, **quand** on lance la commande d'installation, **alors** les journaux affichent un lien de configuration à usage unique.
2. **Étant donné** une installation neuve, **quand** quelqu'un ouvre l'adresse sans ce lien, **alors** il ne peut pas créer le compte propriétaire.
3. **Étant donné** un dossier Git local, **quand** on fait `depozo login` puis `depozo repo create --push`, **alors** le dépôt existe et le code est en ligne ; ensuite `git push` suffit.
4. **Étant donné** un dépôt en ligne, **quand** on l'ouvre, **alors** on voit le README, les fichiers colorés, les branches, les tags et les commits.
5. **Étant donné** une clé révoquée, **quand** on fait `git push`, **alors** l'envoi est refusé.

### US2 – Inviter ses proches (P1)

Le propriétaire crée un lien d'invitation, puis chaque dépôt est ouvert en lecture ou en écriture à qui on veut.

**Pourquoi** : les droits touchent toutes les autres fonctions ; les ajouter après coup serait risqué.

**Test indépendant** : deux comptes, un dépôt partagé en lecture.

1. **Étant donné** un lien d'invitation, **quand** il a déjà servi ou a plus de 7 jours, **alors** il est refusé.
2. **Étant donné** un dépôt non partagé, **quand** un autre membre l'ouvre par le web, Git, l'API ou MCP, **alors** il reçoit « introuvable ».
3. **Étant donné** un accès en lecture, **quand** la personne clone, **alors** cela marche ; **quand** elle pousse, **alors** c'est refusé.
4. **Étant donné** un membre retiré, **alors** ses clés et ses sessions cessent de marcher aussitôt.

### US3 – Importer et sauvegarder (P2)

**Pourquoi** : on ne confie pas ses dépôts à un outil sans pouvoir les faire entrer et les récupérer.

**Test indépendant** : importer un dépôt, sauvegarder, restaurer ailleurs, comparer.

1. **Étant donné** l'adresse HTTPS d'un dépôt, avec un jeton s'il est privé, **quand** on l'importe, **alors** branches et tags arrivent ; le jeton n'est pas gardé.
2. **Étant donné** une adresse qui mène au réseau interne du serveur, **alors** l'import est refusé.
3. **Étant donné** un serveur rempli, **quand** on lance `depozo backup`, **alors** on obtient un seul fichier ; restauré sur un serveur vide, il rend dépôts, comptes, discussions, releases et sites.

### US4 – Suivre les issues (P2)

**Test indépendant** : créer, commenter, fermer et rouvrir une issue par le web et par le CLI.

1. **Étant donné** un accès en lecture, **quand** on crée une issue avec du Markdown, **alors** elle reçoit le numéro suivant du dépôt.
2. **Étant donné** du HTML ou du JavaScript dans le texte, **alors** il s'affiche sans jamais s'exécuter.

### US5 – Proposer et relire un changement (P2)

Une pull request va d'une branche à une autre du même dépôt. On lit les différences, on commente une ligne, on approuve, on fusionne.

**Test indépendant** : ouvrir, commenter, approuver et fusionner une pull request sans CI.

1. **Étant donné** une branche poussée, **quand** on fait `depozo pr create`, **alors** la page montre commits, lignes changées et discussion.
2. **Étant donné** un commentaire sur une ligne, **quand** cette ligne change ensuite, **alors** le commentaire reste lisible, marqué « dépassé ».
3. **Étant donné** une approbation, **quand** de nouveaux commits arrivent, **alors** elle ne compte plus. L'auteur ne peut pas s'approuver lui-même.
4. **Étant donné** une pull request sans conflit, **alors** on peut fusionner normalement ou en un seul commit (squash).
5. **Étant donné** un conflit, **alors** la fusion est bloquée et les fichiers en cause sont listés ; la résolution se fait sur le PC.
6. **Étant donné** une branche principale **protégée**, **alors** l'envoi direct est refusé, et la fusion exige la CI au vert et, si le réglage est coché, une approbation.

### US6 – Tester et déployer à chaque envoi (P2)

Un fichier `.depozo.yml` décrit des étapes : une image Docker et des commandes.

**Test indépendant** : un dépôt d'exemple avec une étape qui passe, puis qui échoue.

1. **Étant donné** un dépôt neuf, **alors** la CI est éteinte ; seul le propriétaire du serveur peut l'activer, après un avertissement clair.
2. **Étant donné** la CI active, **quand** on pousse, **alors** les étapes tournent dans l'ordre et le journal défile en direct ; la première erreur arrête tout.
3. **Étant donné** un secret du dépôt, **alors** les étapes le reçoivent, il est masqué dans les journaux et n'est plus jamais affiché après sa saisie.
4. **Étant donné** la branche principale au vert, **quand** le fichier le demande, **alors** Depozo construit l'image Docker, l'envoie au registre, puis appelle le webhook de déploiement.
5. **Étant donné** une étape trop longue ou un redémarrage du serveur, **alors** l'exécution est marquée en échec et ses conteneurs sont nettoyés.

### US7 – Publier des versions à télécharger (P3)

**Test indépendant** : publier un exe et le télécharger en navigation privée.

1. **Étant donné** un tag, **quand** on fait `depozo release create v1.0.0 app.exe`, **alors** la page montre notes, fichier, taille et empreinte SHA-256.
2. **Étant donné** des releases publiques, **quand** un visiteur ouvre la page, **alors** il télécharge les fichiers, sans voir ni le code, ni les commits, ni les issues.
3. **Étant donné** un programme qui se met à jour seul, **alors** une adresse fixe mène toujours au fichier de la dernière version.

### US8 – Publier le site d'un dépôt (P3)

**Test indépendant** : une page HTML visible en navigation privée sur son sous-domaine.

1. **Étant donné** une branche `pages` avec du HTML, **quand** le site est activé, **alors** il est visible sur `<nom>.pages.<domaine>`.
2. **Étant donné** la CI active, **quand** `.depozo.yml` indique un dossier `pages`, **alors** ce dossier remplace le site après une exécution réussie sur la branche principale.
3. **Étant donné** un site désactivé, **alors** l'adresse répond « introuvable ».
4. **Étant donné** du JavaScript dans un site publié, **alors** il ne peut pas agir au nom d'une personne connectée à Depozo.

### US9 – Laisser Claude s'en servir (P3)

**Test indépendant** : ajouter le serveur MCP à Claude Code et créer une issue.

1. **Étant donné** un PC connecté avec `depozo login`, **quand** on ajoute `depozo mcp` à Claude Code, **alors** Claude lit les dépôts, issues, pull requests et journaux de CI, et crée issues, pull requests et commentaires, avec les droits de la personne.
2. **Alors** il ne peut ni fusionner, ni supprimer, ni changer un réglage.

### Cas limites

- Deux fusions au même moment : la seconde est refusée avec « la branche a changé ».
- Dépôt vide, fichier binaire, très gros fichier ou énorme différence : message ou affichage tronqué, jamais de page bloquée.
- Disque plein pendant un envoi : l'envoi échoue, le dépôt reste intact.
- Mot de passe propriétaire perdu : commande à lancer sur le serveur.
- Nom de dépôt peu compatible avec un sous-domaine (`williamloree.fr`) : une adresse de site est proposée, modifiable.
- `.depozo.yml` invalide : exécution en échec avec la ligne fautive.

## Exigences

- **FR-001** : une commande installe le serveur ; HTTPS automatique si les ports 80 et 443 sont libres, sinon fonctionnement derrière un proxy (Dokploy, Caddy).
- **FR-002** : le compte propriétaire ne se crée qu'avec le lien à usage unique des journaux.
- **FR-003** : une clé d'accès par appareil, montrée une seule fois, révocable, avec date de dernière utilisation. Le serveur n'en garde qu'une empreinte.
- **FR-004** : connexion web par nom et mot de passe, essais limités.
- **FR-005** : membres sur invitation seulement ; droits lecture, écriture ou gestion par dépôt.
- **FR-006** : tout membre peut créer un dépôt et en devient gestionnaire. Le propriétaire du serveur accède à tout.
- **FR-007** : envoi et clonage par HTTPS avec n'importe quel client Git.
- **FR-008** : consultation du code, des commits, des branches et des tags.
- **FR-009** : import par adresse HTTPS.
- **FR-010** : sauvegarde en un fichier et restauration.
- **FR-011** : issues et pull requests avec numérotation commune, Markdown et commentaires.
- **FR-012** : commentaires par ligne, approbation, fusion normale ou squash, détection des conflits.
- **FR-013** : protection de la branche principale (envoi direct refusé, CI au vert, approbation facultative).
- **FR-014** : CI par `.depozo.yml`, éteinte par défaut, étapes isolées, durée et mémoire limitées.
- **FR-015** : secrets chiffrés par dépôt.
- **FR-016** : construction d'image Docker et webhook de déploiement après succès.
- **FR-017** : releases avec fichiers et SHA-256, publiques ou non, au choix par dépôt.
- **FR-018** : site par dépôt, public, depuis une branche ou la CI.
- **FR-019** : CLI pour connexion, dépôts, issues, pull requests, CI, releases, sauvegarde ; `--json` sur les listes.
- **FR-020** : serveur MCP avec les droits de la personne connectée.
- **FR-021** : interface web en anglais et en français selon le navigateur, claire ou sombre selon le système, utilisable au clavier et sur téléphone.

### Données principales

Membre, clé d'accès, invitation, dépôt, droit, issue ou pull request, commentaire, approbation, exécution de CI, secret, release, fichier de release, site. Détail : [data-model.md](data-model.md).

## Critères de réussite

- **SC-001** : du serveur vide au premier code en ligne en moins de 5 minutes, sans lire plus d'une page.
- **SC-002** : moins de 60 Mo de mémoire au repos avec 50 dépôts.
- **SC-003** : pages courantes prêtes en moins de 100 ms côté serveur, sur un dépôt de 10 000 commits.
- **SC-004** : aucune donnée privée accessible sans compte ou sans droit, vérifié route par route.
- **SC-005** : une sauvegarde restaurée rend exactement les mêmes branches et tags.
- **SC-006** : une première CI verte avec un fichier de 5 lignes au plus.

SC-002 et SC-003 sont des objectifs : à mesurer, pas encore prouvés.

## Hypothèses

- Quelques personnes qui se connaissent, sur un seul serveur.
- Toute personne avec le droit d'écriture sur un dépôt où la CI est active est digne de confiance : elle peut utiliser les secrets du dépôt et changer ses tests.
- Pas d'e-mails : les invitations sont des liens à copier.
- Une exécution de CI à la fois.
- Une adresse de site public révèle le nom choisi pour ce site.

## Hors périmètre de la v1

- **Plus tard** : Renovate (mises à jour de dépendances), notifications, miroir vers GitHub, runner sur une autre machine, releases créées par la CI, Git LFS (très gros fichiers).
- **Exclu** : wikis, projets, insights, agents, dépôts publics, forks, SSH, labels et jalons, organisations, compatibilité GitHub Actions, import des issues GitHub.
