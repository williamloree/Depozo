# Constitution de Depozo

## Principes

### I. Privé par défaut
Sans compte, on ne voit rien. Depozo n'appelle Internet de lui-même que pour ses certificats et, une fois par jour, pour savoir s'il existe une nouvelle version : cette demande ne dit rien du serveur et peut être coupée. Seuls les releases, le site et les environnements d'un dépôt peuvent devenir publics, chacun par un réglage explicite. Le code ne le devient jamais. Les droits sont vérifiés dans chaque route, avec un test qui rejoue la requête sans session et avec un compte sans droit.

### II. Une commande, un programme
Un seul exécutable Go sert de serveur et de CLI. Un seul conteneur, un seul volume, aucune base ni programme à installer à côté. Quand les environnements sont allumés, Depozo lance lui-même Traefik.

### III. Git reste Git
`git push`, `git pull` et VS Code marchent sans le CLI. Les dépôts sur le disque sont des dépôts Git ordinaires : on peut repartir avec, sans Depozo.

### IV. Ne jamais perdre de code
Une fusion ne bouge la branche que si elle n'a pas changé entre-temps. La sauvegarde est cohérente et sa restauration est testée, pour Depozo comme pour les données des environnements. Une mise à jour qui échoue remet la version et la base d'avant. Une suppression demande de retaper le nom du dépôt.

### V. Le plus simple qui marche
Pas d'option ni d'abstraction non demandée. Bibliothèque standard d'abord ; chaque dépendance est justifiée dans `research.md`.

### VI. Le code des autres est dangereux
Les étapes de CI et les applications ne reçoivent jamais l'accès au Docker du serveur. Les sites publiés sont servis sur un autre nom d'hôte que l'application. Tout contenu de dépôt affiché est échappé.

## Contraintes
Go, SQLite, HTML rendu par le serveur, licence MIT. Code et CLI en anglais, interface web en anglais et en français. Serveur sous Linux dans Docker ; CLI sous Windows, macOS et Linux.

## Qualité
Avant chaque commit : `gofmt -l .` vide, `go vet ./...`, `go test ./...`, `go build ./...`. Pas de tests navigateur : William essaie l'interface.

## Gouvernance
Ce document passe avant la spec et le plan. Le modifier demande l'accord de William et un changement de version.

**Version** : 1.2.0 | **Adoptée** : 2026-12-30 | **Modifiée** : 2026-12-31
