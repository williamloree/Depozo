---
title: "Questions"
description: "Short answers to common questions."
order: 12
group: server
---

### Is my code public?

No. Without an account, nobody sees anything. You can open the releases of a repository, publish its site, or put an application online: each is a separate choice, and the code stays private.

### I lost my password

```sh
docker exec depozo depozo reset-password <name>
```

### Can I leave Depozo?

Yes. Repositories are ordinary Git repositories: `git clone` is enough. The data of an environment is a file with a `postgres.sql` and your folders, in *Backups*.

### My application does not start

Open **Deployments**, then the one that failed: its log says why. The most common reasons:

- it listens on `127.0.0.1` instead of `0.0.0.0`;
- it listens on another port than the one in `EXPOSE`: write it in the settings;
- it needs more memory than its limit.

### Can I use a private image?

Not yet. Images must be public, or built from your repository.

### MySQL, several servers, a terminal in the browser?

No. Depozo stays small on purpose. For MySQL, use a compose file: its volume is saved like any kept folder.

### How do I report a problem?

**Support**, at the bottom of the menu, opens a form on GitHub with your version filled in. It is public: do not write secrets there.
