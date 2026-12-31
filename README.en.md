# Depozo

[Français](README.md)

Your code and your running applications, on your own server. A small private Git forge that also builds, starts and updates what each project puts online.

![Projects](assets/screenshots/accueil.png)

![Monitoring](assets/screenshots/monitoring.png)

**[Documentation](https://williamloree.github.io/Depozo/)**

- **Private repositories** over HTTPS, with access keys, invitations and rights per repository
- **Pull requests** with line comments, approval, squash and a protected branch
- **Issues** in Markdown
- **Projects** with a repository for your code, or without one for a ready-made tool
- **Environments** (prod, staging, dev, others): variables, domains and redirections, copies, Postgres and Redis, rollback
- **Monitoring**: 7 days of curves, containers and logs, for each environment and for the server; alerts to Discord or a webhook
- **Schedules**: a command at certain times, inside a container
- **Backups** every night, here and on Cloudflare R2 or any S3 storage
- **Updates** in one click, with a way back when the new version does not answer
- **Previews**: a temporary address per open pull request
- **CI** from one short file: containers, secrets, Docker images, deployment webhook
- **Releases** you can open to everyone while the code stays private
- **A public web site** per repository, on its own subdomain
- **A command line** and an **MCP server** for Claude and other assistants
- **Import** from GitHub or GitLab, and the whole server in one file with `depozo backup`
- English and French, light and dark

## Try it

```sh
docker run --rm -d --name depozo-demo -p 8080:8080 -e DEPOZO_URL=http://localhost:8080 ghcr.io/williamloree/depozo
docker logs depozo-demo   # the link that creates the owner account
```

## Install

Point a domain at your server (and `*.pages.example.com` if you want sites), then:

```sh
docker run -d --name depozo --restart unless-stopped \
  -p 80:80 -p 443:443 -v depozo:/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e DEPOZO_TLS=auto -e DEPOZO_URL=https://code.example.com \
  -e DEPOZO_PAGES_DOMAIN=pages.example.com \
  ghcr.io/williamloree/depozo
docker logs depozo
```

Certificates come from Let's Encrypt. Leave out the `docker.sock` line if you want neither CI nor environments. There is a [compose.yml](compose.yml) too.

**Behind a proxy** (Traefik, Caddy, Dokploy): remove `DEPOZO_TLS`, send the traffic to port 8080, and let the proxy handle HTTPS. Do not publish 8080 directly: Depozo trusts the `X-Forwarded-For` header there.

| Variable | Meaning |
| --- | --- |
| `DEPOZO_URL` | Public address, required |
| `DEPOZO_TLS=auto` | Get certificates and listen on 80 and 443 |
| `DEPOZO_PAGES_DOMAIN` | Domain of the published sites; without it, sites are off |
| `DEPOZO_APPS` | Address under which environments live, like `https://apps.example.com`; without it, they are off |

## Command line

Download it from the [latest release](https://github.com/williamloree/Depozo/releases/latest) (Windows, macOS, Linux), rename it to `depozo` and put it in your `PATH`.

```sh
depozo login https://code.example.com    # git push and git pull now work too
cd my-project && depozo repo create --push
depozo pr create "Add search"
depozo pr merge 3 --squash
depozo ci logs
depozo release create v1.0.0 app.exe
depozo backup > backup.tar.gz
```

`depozo help` lists everything. It works next to `git` and does not replace it.

For Claude Code, the **MCP** page of Depozo creates a key and shows the command to copy; with the command line signed in, `claude mcp add depozo -- depozo mcp` is enough. The assistant can read, open issues and pull requests, create projects, deploy, restart and schedule. It cannot merge, delete, change settings or read variables.

## Environments

Set `DEPOZO_APPS`, drop `DEPOZO_TLS` and the `-p` options: Depozo then starts Traefik, which takes ports 80 and 443 and handles HTTPS for everything, Depozo included. Use a server where nothing else needs these ports, and point `*.apps.example.com` at it.

The owner lets a project run programs. An environment comes from a Dockerfile (a plain web site needs none), a compose file, a public image, or a pasted compose file. Each push to its branch updates it, after CI if there is one. The new version replaces the old one only when it answers. With a volume there is a short cut, because the old version stops first. The last 5 versions are ready for a rollback.

Depozo reads the compose file itself and refuses whatever would reach the server: its folders, privileged mode, the host network. Databases are given to the application in `DATABASE_URL` and `REDIS_URL`; Postgres and kept folders are saved every night, 7 copies at first.

To try it on your computer: `docker compose -f compose.local.yml up --build`.

## CI

CI is off until the owner turns it on for a repository. Then add `.depozo.yml`:

```yaml
steps:
  - image: golang:1.26
    run: go test ./...
docker:                      # main branch only, optional
  image: ghcr.io/me/app      # signs in with the REGISTRY_USER and REGISTRY_PASSWORD secrets
pages: dist                  # publish this folder as the site, optional
deploy: true                 # call the deployment address, optional
```

Steps share one folder and stop at the first failure, or after 30 minutes. One run at a time.

## Security

- Mounting `docker.sock` gives Depozo control of the machine, and **anyone who can push to a repository allowed to run programs can use the machine and read that repository's secrets**. Turn it on for people you trust.
- Neither CI steps, applications nor Traefik can reach Docker. Each environment has its own network, with access to the Internet and to the server's network. Anyone who has its address can see it.
- Passwords use Argon2id, access keys are stored hashed, secrets are encrypted.
- A backup contains the encryption key: store it somewhere safe.
- Once a day, Depozo asks GitHub if there is a new version, and says nothing about your server. You can turn it off. No telemetry.
- `docker exec depozo depozo reset-password <name>` when someone is locked out.

To restore, use an empty volume:

```sh
docker run --rm -i -v depozo-new:/data ghcr.io/williamloree/depozo restore - < backup.tar.gz
```

## What it does not do

Several servers, private images from another registry, two deployments at once. HTTPS for environments has not been tried on a real server yet, and remote backups only with a fake S3 storage. A terminal in the browser, DNS management, databases other than Postgres and Redis (use a compose file).

SSH, forks, Git LFS, wikis, project boards, e-mail notifications, organisations. If you need these, Forgejo or GitLab will suit you better.

## Develop

Go 1.26 and git are enough.

```sh
go run ./cmd/depozo serve --demo   # http://localhost:8080, invented data
go test ./...
DEPOZO_LIVE=1 go test ./...         # with a real Docker, on Linux or macOS
sh scripts/bench.sh                # memory and page times
```

[MIT](LICENSE)
