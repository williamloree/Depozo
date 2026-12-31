---
title: "First project"
description: "Create a project from your code, an import, a ready-made tool or an image."
order: 2
group: begin
---

Click **New project**. Depozo asks one question: where does it come from?

| Choice | When |
|---|---|
| **My code** | You start a repository, or you have a folder on your computer. |
| **Import** | The code is on GitHub, GitLab or another server. Branches and tags are copied; issues are not. |
| **Ready-made tool** | You want Umami, Kaneo, Uptime Kuma or n8n. Everything is filled in. |
| **Image or compose** | You want any other public image, or you have a `compose.yml`. |

The last two make a project **without repository**: its menu has no code, no pull requests, no CI. You can add a repository later, in the settings of the project.

## Send your code

Download the command line from the [latest release](https://github.com/williamloree/Depozo/releases/latest), then:

```sh
depozo login https://code.example.com
cd my-project
depozo repo create --push
```

After that, `git push` and `git pull` work as usual.

## Put it online

1. In the project, open **Services** and allow the project to run programs. Only the owner of the server can do it, because everyone who can write to the project will be able to run programs on the server.
2. Create the environment `prod`, and choose the branch it follows.
3. Depozo builds the application, starts it and shows its address.

From now on, each push to that branch updates the environment.

A `Dockerfile` tells Depozo how to build the application. A plain site with an `index.html` does not need one.

## Tests before going online

Add a `.depozo.yml` file to the repository:

```yaml
steps:
  - image: node:24-alpine
    run: npm ci && npm test
```

A commit is deployed only when its steps pass.

## Invite someone

In **Members**, create an invitation link. A new member sees nothing until you share a project with them, in its settings: read, write or manage.
