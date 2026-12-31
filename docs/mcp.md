---
title: "MCP"
description: "Let an assistant like Claude use Depozo for you."
order: 11
group: server
---

MCP is the way assistants like Claude use other programs. With it, you can write "put Umami online" or "why does the dev version fail?", and the assistant does it in Depozo.

## Connect Claude Code

1. In Depozo, open **MCP** in the menu and create a key.
2. Copy the command shown on the page into a terminal. It looks like this:

```sh
claude mcp add --transport http depozo https://code.example.com/api/v1/mcp --header "Authorization: Bearer <your key>"
```

Any other assistant that connects to an MCP server by address works too: give it the same address and the same header.

If the [command line](first-project.html#send-your-code) is already signed in on your computer, this one needs no key: `claude mcp add depozo -- depozo mcp`.

## What it can do

| | |
|---|---|
| **Read** | projects, services, files, issues, pull requests, logs, schedules, state of the server |
| **Write** | projects, applications from an image, issues, pull requests, comments, schedules |
| **Run** | deploy, start, stop, restart |
| **Never** | merge, delete, change settings, read variables |

The assistant has your rights: it sees and does only what your account can. Creating an application and reading the state of the server are for the owner.

> A key works like a password. To stop an assistant, revoke its key in **Account and keys**.
