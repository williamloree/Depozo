# Spec 002 : environnements

**Demande** (31/12/2026) : mélanger GitHub/GitLab et Dokploy/Portainer. Chaque dépôt fait tourner son application : images construites par Depozo, prod, dev et autres environnements créés à la volée, copies multiples, adresses avec Traefik. Nouvelle interface pour tout sauf les issues et les pull requests.

**Choix de William** : d'abord en local, puis sur un VPS réservé à Depozo (jamais à côté de Dokploy) ; un environnement suit une branche, et chaque pull request peut avoir son aperçu ; dans la première version : fichier compose, images toutes faites, bases de données avec sauvegarde, suivi et retour arrière ; on arrive sur un tableau de bord du projet, avec un menu à gauche.

## Exigences
- **EF-01** : un environnement a un nom, une source (Dockerfile, fichier compose ou image) et une adresse. Un push sur sa branche le met à jour, après la CI si elle existe.
- **EF-02** : la nouvelle version ne remplace l'ancienne que si elle répond. Sinon, l'ancienne reste en ligne.
- **EF-03** : 1 à 10 copies, réparties par Traefik.
- **EF-04** : retour à l'une des 5 dernières versions sans reconstruire.
- **EF-05** : aperçu par pull request, créé à l'ouverture et supprimé à la fermeture ou à la fusion.
- **EF-06** : Postgres et Redis par environnement, adresse donnée à l'application, sauvegarde Postgres chaque nuit (7 gardées), téléchargement et restauration.
- **EF-07** : journaux, mémoire et processeur en direct.
- **EF-08** : variables chiffrées, visibles seulement par les gestionnaires.
- **EF-09** : supprimer un environnement demande de retaper son nom et enlève conteneurs, volumes et images.

## Sécurité
- Seul le propriétaire du serveur autorise un dépôt à lancer des programmes (même interrupteur que la CI).
- Un dépôt ne reçoit jamais Docker, un dossier du serveur, un mode privilégié ou un port de la machine. Un fichier compose qui en demande est refusé avec une explication.
- Un réseau par environnement. Traefik est le seul point commun ; il n'a pas accès à Docker et lit sa configuration dans Depozo avec un jeton.
- Une application mise en ligne est visible par toute personne qui a l'adresse.

## Hors de cette version
Plusieurs serveurs, images privées d'un registre externe, mot de passe devant une application, commandes CLI et MCP pour les environnements, sauvegarde des volumes autres que Postgres.
