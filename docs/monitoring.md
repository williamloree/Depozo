---
title: "Monitoring"
description: "Curves, logs and containers of an environment."
order: 6
---

| Tab | What it shows |
|---|---|
| **Containers** | Each container, its state, its memory and its processor. You can restart one alone. |
| **Logs** | The last 300 lines of a container, refreshed every 3 seconds. |
| **Monitoring** | Processor and memory over 1 hour, 24 hours or 7 days. |

There is one measure per minute, kept for 7 days. 100 % is one full processor: an application that uses two shows 200 %.

A hole in a curve means that Depozo or the application was stopped.

To be told when an application goes down, set up [alerts](server.html#alerts).
