# Tâches : Depozo v1

**Sources** : [plan.md](plan.md), [spec.md](spec.md), [data-model.md](data-model.md), [contracts/](contracts/)

`[P]` = peut avancer en parallèle. `[USn]` = parcours concerné. Chaque tâche comprend ses tests (exigés par la constitution).

> Tout est fait. Quelques fichiers ont été regroupés : `items.go` (issues et pull requests), `repo.go` (réglages, import), `account.go` (membres), `runs.go` (CI), `runner.go` (secrets, livraison), `commands.go` (CLI), `api.go`, `server_test.go` (droits).

## Phase 1 : base du projet

- [x] T001 Créer `go.mod`, `cmd/depozo/main.go`, `LICENSE` (MIT) et `.gitignore`
- [x] T002 [P] Écrire `Dockerfile`, `compose.yml` et `docker-entrypoint.sh` (droits du volume, passage en utilisateur ordinaire)
- [x] T003 [P] Écrire `.github/workflows/ci.yml` : format, vet, tests, construction de l'image

## Phase 2 : fondations (bloque la suite)

- [x] T004 Schéma et migrations dans `internal/store/store.go`
- [x] T005 Mots de passe, clés, sessions et fonction unique de droits dans `internal/auth/auth.go`
- [x] T006 [P] Exécution sûre de `git` (arguments, environnement, délais) dans `internal/gitx/git.go`
- [x] T007 Routes, erreurs, CSRF, en-têtes de sécurité et limite d'essais dans `internal/server/server.go`
- [x] T008 Mise en page, thème clair et sombre, textes en/fr dans `internal/server/web/`
- [x] T009 Table de tests des droits (visiteur, sans droit, lecture, écriture, gestion, propriétaire) dans `internal/server/access_test.go`, complétée à chaque nouvelle route

## Phase 3 : US1, installer et envoyer (P1, premier jalon)

- [x] T010 [US1] Lien de configuration unique, connexion et déconnexion dans `internal/server/account.go`
- [x] T011 [US1] Page des clés d'accès dans `internal/server/account.go`
- [x] T012 [US1] Envoi et clonage par HTTPS, verrou par dépôt, détection des refs changées dans `internal/server/githttp.go`, testés avec le vrai client `git`
- [x] T013 [P] [US1] Lecture des fichiers, commits, branches, tags et diffs dans `internal/gitx/read.go`
- [x] T014 [US1] Pages du dépôt : README, fichiers colorés, commits, réglages, suppression confirmée dans `internal/server/repo.go`
- [x] T015 [US1] API des dépôts dans `internal/server/api.go`
- [x] T016 [US1] `login`, `logout`, assistant Git, `repo create`, `list`, `clone` dans `internal/client/`
- [x] T017 [US1] HTTPS automatique dans `internal/server/tls.go`
- [x] T018 [US1] Commande `reset-password` dans `cmd/depozo/main.go`

**Jalon** : Depozo remplace déjà un GitHub privé pour une personne.

## Phase 4 : US2, proches (P1)

- [x] T019 [US2] Invitations et retrait d'un membre dans `internal/server/members.go`
- [x] T020 [US2] Droits par dépôt dans `internal/server/repo_settings.go`

## Phase 5 : US3, importer et sauvegarder (P2)

- [x] T021 [P] [US3] Import HTTPS avec refus des adresses privées dans `internal/gitx/import.go`
- [x] T022 [P] [US3] Sauvegarde et restauration dans `internal/backup/backup.go`, avec test aller-retour comparant toutes les refs
- [x] T023 [US3] Page d'import, API et commandes `repo import`, `backup`, `restore` dans `internal/server/import.go` et `internal/client/`

**Jalon** : premier usage réel possible sur le serveur.

## Phase 6 : US4, issues (P2)

- [x] T024 [US4] Issues, commentaires et Markdown sûr dans `internal/server/issues.go`
- [x] T025 [US4] API et commandes `issue` dans `internal/server/api_items.go` et `internal/client/issue.go`

## Phase 7 : US5, pull requests (P2)

- [x] T026 [P] [US5] Conflits, fusion et squash dans `internal/gitx/merge.go`, avec test de deux fusions simultanées
- [x] T027 [US5] Création, page, différences et discussion dans `internal/server/pulls.go`
- [x] T028 [US5] Commentaires par ligne et état « dépassé » dans `internal/server/review.go`
- [x] T029 [US5] Approbations et branche protégée (hook `pre-receive`) dans `internal/server/review.go` et `internal/gitx/hooks/pre-receive`
- [x] T030 [US5] API et commandes `pr` dans `internal/server/api_items.go` et `internal/client/pr.go`

## Phase 8 : US6, CI (P2)

- [x] T031 [P] [US6] Lecture et validation de `.depozo.yml` dans `internal/ci/config.go`
- [x] T032 [P] [US6] Client minimal de l'API Docker dans `internal/ci/docker.go`, testé contre un faux serveur
- [x] T033 [US6] File d'attente, étapes, limites, nettoyage et reprise après redémarrage dans `internal/ci/runner.go`
- [x] T034 [US6] Secrets chiffrés et masquage dans les journaux dans `internal/ci/secrets.go`
- [x] T035 [US6] Construction d'image et webhook dans `internal/ci/deliver.go`
- [x] T036 [US6] Activation, pages, journal en direct et blocage de la fusion dans `internal/server/ci.go`
- [x] T037 [US6] API et commandes `ci` dans `internal/client/ci.go`
- [x] T038 [US6] Essai réel avec Docker : réussite, échec, délai dépassé, socket absent des étapes, dans `internal/ci/live_test.go`

## Phase 9 : US7, releases (P3)

- [x] T039 [US7] Releases, fichiers, SHA-256, page publique et adresse « latest » dans `internal/server/releases.go`
- [x] T040 [US7] API et commandes `release` dans `internal/client/release.go`

## Phase 10 : US8, sites (P3)

- [x] T041 [US8] Publication depuis la branche `pages` ou la CI, sans liens symboliques, remplacement en une fois dans `internal/server/pages.go`
- [x] T042 [US8] Service par sous-domaine et certificats à la demande dans `internal/server/pages.go` et `internal/server/tls.go`

## Phase 11 : US9, MCP (P3)

- [x] T043 [US9] Commande `mcp` et ses dix outils dans `internal/client/mcp.go`

## Phase 12 : finition

- [x] T044 Mode démo avec données fictives, sur un dossier temporaire, dans `cmd/depozo/demo.go`
- [x] T045 Mesurer mémoire et vitesse (SC-002, SC-003) dans `scripts/bench.sh` et noter les résultats
- [x] T046 Revue de sécurité complète et corrections
- [x] T047 [P] `README.md` (anglais) et `README.fr.md`
- [x] T048 [P] `.github/workflows/release.yml` : CLI pour chaque système et image GHCR
- [x] T049 Dérouler [quickstart.md](quickstart.md) en entier

## Ordre

Phases 1 et 2, puis US1, puis US2. Ensuite US3 et US4 sont indépendantes. US5 réutilise les discussions de US4. Dans US6, seul le blocage de fusion (T036) dépend de US5. US7 est indépendante. Dans US8, la publication par la CI dépend de US6. US9 vient en dernier.

La revue de sécurité (T046) précède toute mise en ligne avec la CI active.
