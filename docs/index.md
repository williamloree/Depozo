---
title: "What Depozo is"
description: "A small, private place for your code and your applications, on your own server."
order: 0
group: begin
---

Depozo keeps your code and puts your applications online, on a server that belongs to you. It is a single program, in a single Docker container, that uses about 10 MB of memory at rest.

You can use it for two things, together or not:

- **Your code**: private repositories, pull requests, issues, automatic tests (CI) and releases.
- **What you put online**: your own applications, and tools made by others, like Umami or n8n. Each one gets an address, HTTPS, backups and curves.

## The words to know

| Word | Meaning |
|---|---|
| **Project** | A box for one application or one tool. It may have a repository, or not. |
| **Repository** | The code of a project, with its history. It is an ordinary Git repository. |
| **Environment** | One copy of the application that runs: `prod` for visitors, `dev` to try things, or any other name. |
| **Deployment** | The moment a new version takes the place of the old one. |
| **Container** | A program in its own box, run by Docker. An environment has one or more. |

## Start here

1. [Install Depozo](install.html) on a server.
2. [Create a first project](first-project.html).
3. [Give it your own domain](domains.html), then [set up backups](backups.html).

Depozo is free and open source, under the MIT licence. It sends no statistics to anyone.
