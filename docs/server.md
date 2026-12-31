---
title: "Server"
description: "The state of the machine, cleaning and alerts."
order: 9
---

The **Server** page is for the owner. It shows the processor, the memory and the disk of the machine over 7 days, and every container that Depozo runs.

## Space

Docker keeps images and a build cache that grow over time.

- **Remove old images of Depozo** deletes the versions you cannot go back to any more. It touches nothing else.
- **Empty the build cache** frees more space. The cache is shared by every program that uses Docker on the machine: the next builds will be slower.

## Alerts

Give the address of a webhook, and Depozo sends a message when:

- a deployment, a backup or a task fails;
- an application is down for two minutes, then when it comes back;
- the disk is 90 % full.

With Discord: open the settings of a channel, then **Integrations**, **Webhooks**, and copy the address. Slack, Mattermost and tools like n8n work too: they receive `{"text": "…"}`.

If the whole server stops, Depozo cannot tell you. For that, watch it from elsewhere.
