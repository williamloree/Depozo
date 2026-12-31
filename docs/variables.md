---
title: "Variables"
description: "Give settings and secrets to an application."
order: 4
group: apps
---

Variables give an application its settings, without writing them in the code. The **Variables** tab works like a `.env` file:

```sh
# a comment
API_KEY=abc123
PUBLIC_URL={url}
```

They are encrypted on the server and hidden in the logs. Saving them deploys the environment again.

- `{url}` becomes the address of the environment. If you change the main domain, the application is deployed again with the new address.
- `DATABASE_URL` and `REDIS_URL` are added when the environment has these databases. Write them yourself to replace them.

## Shared by the whole project

The second box holds the variables that every environment gets. When a name is in both, the environment wins. A change here applies at the next deployment of each environment.

Previews of pull requests never get the shared variables, because they run code that nobody has accepted yet.
