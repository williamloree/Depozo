# Spec 003 : tout réorganiser autour des projets

**Demande de William** : on ne s'y retrouve pas. Un projet doit regrouper ses environnements et, si on veut, un dépôt. Les outils des autres (Umami, n8n…) n'ont pas de dépôt. Reprendre de Dokploy : onglets par environnement, `.env`, domaines et redirections, conteneurs, suivi, tâches, sauvegardes vers Cloudflare. Ajouter en bas : mise à jour, support, documentation.

## Scénarios
1. **Projets** : l'accueil montre une carte par projet, avec l'état, l'adresse et le dernier déploiement de chaque environnement.
2. **Projet sans dépôt** : ni Code, ni Pull requests, ni CI, ni Releases. On peut lui ajouter un dépôt plus tard.
3. **Créer un projet** : une question, quatre réponses : dépôt, import, outil tout fait, image ou fichier compose.
4. **Un environnement** : Général, Environnement, Domaines, Déploiements, Conteneurs, Journaux, Suivi, Tâches, Sauvegardes, Réglages.
5. **Variables communes** : écrites une fois pour tout le projet ; celles de l'environnement passent avant. Les aperçus ne les reçoivent pas.
6. **Domaines** : plusieurs par environnement, un principal, les autres servent ou redirigent.
7. **Sauvegardes** : bases et dossiers gardés, heure et nombre de copies au choix, envoi vers R2 ou un stockage S3, restauration depuis la page.
8. **Tâches** : commande dans un conteneur, format cron, journal, « Lancer maintenant ».
9. **Serveur** (propriétaire) : processeur, mémoire, disque, 7 jours de courbes, conteneurs, place prise par Docker, nettoyage.
10. **Alertes** Discord ou webhook : déploiement, sauvegarde ou tâche en échec, application tombée, disque presque plein.
11. **Mise à jour** en un clic, avec retour à l'ancienne version et à ses données si la nouvelle ne répond pas.
12. **Support** : issue GitHub préparée, avec la version et le système seulement. **Documentation** : GitHub Pages, français et anglais.

## Hors périmètre
Terminal dans le navigateur, plusieurs serveurs, MySQL, MongoDB, rôles détaillés, gestion du DNS.
