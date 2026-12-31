---
title: "Monitoring"
description: "Curves, logs and containers."
order: 6
group: apps
---

## The server

**Monitoring**, in the menu, is for the owner. At the top: processor, memory, disk, swap (disk used as extra memory) and load. Below, the same things over 1 hour, 24 hours or 7 days, with one colour per service to see at once which one takes the most.

Point at a curve to read its values. The page refreshes itself every minute.

## One environment

| Tab | What it shows |
|---|---|
| **Containers** | Each container, its state, its memory and its processor. You can restart one alone. |
| **Logs** | The last 300 lines of a container, refreshed every 3 seconds. |
| **Monitoring** | Processor, memory and network over 1 hour, 24 hours or 7 days. |

## Reading the curves

There is one measure per minute, kept for 7 days. 100 % is one full processor: an application that uses two shows 200 %.

A hole in a curve means that Depozo or the application was stopped.

To be told when an application goes down, set up [alerts](server.html#alerts).
