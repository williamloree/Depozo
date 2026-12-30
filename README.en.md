# Depozo

[Français](README.md)

A small private Git forge for you and the people you trust. One container, about 10 MB of memory, and no database to install.

![Repository page](assets/screenshots/depot.png)

- **Private repositories** over HTTPS, with access keys, invitations and rights per repository
- **Pull requests** with line comments, approval, squash and a protected branch
- **Issues** in Markdown
- **CI** from one short file: containers, secrets, Docker images, deployment webhook
- **Releases** you can open to everyone while the code stays private
- **A public web site** per repository, on its own subdomain
- **A command line** and an **MCP server** for Claude and other assistants
- **Import** from GitHub or GitLab, and a **backup** in one command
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

Certificates come from Let's Encrypt. Leave out the `docker.sock` line if you do not want CI. There is a [compose.yml](compose.yml) too.

**Behind a proxy** (Traefik, Caddy, Dokploy): remove `DEPOZO_TLS`, send the traffic to port 8080, and let the proxy handle HTTPS. Do not publish 8080 directly: Depozo trusts the `X-Forwarded-For` header there.

| Variable | Meaning |
| --- | --- |
| `DEPOZO_URL` | Public address, required |
| `DEPOZO_TLS=auto` | Get certificates and listen on 80 and 443 |
| `DEPOZO_PAGES_DOMAIN` | Domain of the published sites; without it, sites are off |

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

For Claude Code: `claude mcp add depozo -- depozo mcp`. The assistant can read, open issues and pull requests, and comment. It cannot merge, delete or change settings.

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

- Mounting `docker.sock` gives Depozo control of the machine, and **anyone who can push to a repository with CI on can run programs on it and read that repository's secrets**. Turn it on for people you trust.
- Passwords use Argon2id, access keys are stored hashed, secrets are encrypted.
- A backup contains the encryption key: store it somewhere safe.
- `docker exec depozo depozo reset-password <name>` when someone is locked out.

To restore, use an empty volume:

```sh
docker run --rm -i -v depozo-new:/data ghcr.io/williamloree/depozo restore - < backup.tar.gz
```

## What it does not do

SSH, forks, Git LFS, wikis, project boards, e-mail notifications, organisations. If you need these, Forgejo or GitLab will suit you better.

## Develop

Go 1.26 and git are enough.

```sh
go run ./cmd/depozo serve --demo   # http://localhost:8080, invented data
go test ./...
DEPOZO_LIVE=1 go test ./internal/ci   # with a real Docker, on Linux or macOS
sh scripts/bench.sh                # memory and page times
```

[MIT](LICENSE)
