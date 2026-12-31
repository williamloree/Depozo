---
title: "Schedules"
description: "Run a command at certain times."
order: 7
group: apps
---

A schedule runs a command by itself, inside a container of a service. It never runs on the server itself.

Open **Schedules** in the menu to see all of them, or the **Schedules** tab of an environment.

Examples: clean old files, send a summary every morning, import data every hour.

## The time

Five fields: minute, hour, day of the month, month, day of the week.

| Text | When |
|---|---|
| `*/15 * * * *` | every 15 minutes |
| `0 3 * * *` | every day at 3:00 |
| `0 9 * * 1-5` | at 9:00 from Monday to Friday |
| `0 3 1 * *` | the 1st of each month at 3:00 |

The page shows the time of the server. Set `TZ` when you [install](install.html#settings) Depozo to change its time zone.

## Good to know

- The command runs with `sh`, so the image needs one. It gets the variables of the environment.
- A schedule never runs twice at once, and stops being watched after one hour.
- What was missed while Depozo was off is not caught up.
- The logs of the last 20 runs are kept. *Run now* is the best way to test.
