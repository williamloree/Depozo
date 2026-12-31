---
title: "Domains"
description: "Use your own domain, and redirect others to it."
order: 5
group: apps
---

Every environment has an automatic address, like `shop.apps.example.com`. In the **Domains** tab you can add your own.

## Add a domain

1. Type its full name, like `shop.com`.
2. Where you bought the domain, create the record that Depozo shows: type `A`, with the address of the server.
3. The page says when the DNS points here. It can take from a few minutes to a few hours.

HTTPS comes by itself, at the first visit after that.

## Several domains

The first one is the **main address**: `{url}` uses it. For the others, you choose:

- **show the application** at that address too;
- **redirect**: visitors are sent to the main address and keep the page they asked for. This is what you want for `www.shop.com`.

A domain can belong to one environment only.

## When it does not work

- *The DNS does not point here yet*: check the record. If the domain is behind the Cloudflare proxy (orange cloud), the page cannot recognise your server: turn the proxy off, or ignore the message.
- *The browser warns about the certificate*: the record was probably created a moment ago. Wait a few minutes and try again.

On your own computer, a name that ends in `.localhost` works without DNS.
