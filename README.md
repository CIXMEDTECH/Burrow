# Burrow

Burrow is an open-source, self-hosted mail server that you deploy with Docker and set up entirely in a web wizard.

> **Version 0.1.0**, the first release. See the [changelog](CHANGELOG.md). Burrow is new and has seen little production use yet, so try it on a spare domain first.

[中文说明](#中文说明)

## What you get

- **Mail server:** SMTP for incoming mail (port 25), submission for mail apps (465 and 587) with a retrying outbound queue and bounce messages, IMAP (993) with IDLE push, folders, flags, search and move.
- **Deliverability and authentication:** DKIM signing, SPF/DKIM/DMARC checks on incoming mail (`Authentication-Results`, spoofed mail goes to Junk or is rejected per DMARC policy).
- **TLS everywhere:** certificates from Let's Encrypt for the mail host and the web host, renewed automatically. HTTP validation by default, DNS validation when you add a Cloudflare token.
- **Domains, mailboxes and aliases:** any number of domains, per-mailbox quotas, aliases that forward to local or external addresses, `+tag` subaddressing, optional catch-all.
- **Setup wizard:** checks ports and outbound port 25, detects the public IP, shows every DNS record with copy buttons and checks them live, writes them for you through the Cloudflare API, gets certificates, creates the first admin.
- **Admin console:** overview, domains with live DNS status, mailboxes, aliases, outbound queue, logs, banned IPs and settings. Every user also gets an account page with 2FA (TOTP), app passwords, mail app settings and an iPhone/Mac configuration profile.
- **Safety:** a one-time setup link printed in the container log, login brute-force protection across web, IMAP and SMTP, app passwords required for mail apps once 2FA is on.
- **Storage:** SQLite by default; switch to PostgreSQL from the wizard or the settings page and Burrow migrates the data for you.

Webmail, Rspamd spam filtering, backups and monitoring are planned for later releases; see [docs/FEATURES.md](docs/FEATURES.md).

## Before you start

- A VPS with a public IPv4 address. Many cloud providers (AWS, Google Cloud, Alibaba Cloud, Tencent Cloud and others) block **outbound port 25** by default; ask them to unblock it or pick a provider that doesn't. The wizard checks this for you.
- A domain whose DNS you can edit.
- Docker with Compose v2.
- Ports 25, 80, 443, 465, 587 and 993 open in the firewall and the provider's security group.
- If possible, set the IP's reverse DNS (PTR) to your mail host name (for example `mail.example.com`) at your VPS provider. Many receivers treat mail without it as spam.

## Quick start

1. Put the [`docker-compose.yml`](docker-compose.yml) from this repository in an empty folder on the server and start Burrow:

   ```sh
   docker compose up -d --build
   ```

2. Get the one-time setup link from the log and open it in your browser:

   ```sh
   docker compose logs burrow
   ```

3. Follow the wizard: server check, domain, DNS records, certificates, your admin mailbox. When it finishes, it shows the settings for your mail apps.

Nothing else needs to be configured in `docker-compose.yml`. The domain, host names, certificates, database and accounts all live in the `./data` folder.

By default Burrow uses two host names: `mail.example.com` for mail (MX, SMTP, IMAP) and `mailbox.example.com` for the admin console. You can change both in the wizard or later in the settings.

### Using the published image

Images for amd64 and arm64 are built by GitHub Actions and published to GitHub Container Registry. To use one instead of building locally, replace the `image:` and `build:` lines in `docker-compose.yml` with:

```yaml
    image: ghcr.io/OWNER/burrow:latest   # or a fixed version such as 0.1.0
```

`latest` is the newest stable release, `beta` the newest pre-release, `main` the current development state.

## Web console behind Cloudflare or a reverse proxy

How browsers reach the admin console is a choice in the wizard ("网页后台的访问方式") and in the settings. It only affects the console: mail ports always connect directly, and the mail host name (`mail.example.com`) must never go through a proxy or Cloudflare's orange cloud.

| Mode | When to use it | What Burrow does |
| --- | --- | --- |
| Direct (default) | Browsers connect straight to the server | Ignores forwarding headers |
| Cloudflare | The console host name has the orange cloud on | Reads the visitor's address from `CF-Connecting-IP`, only for connections from Cloudflare's IP ranges |
| Own reverse proxy | Nginx, Caddy, Traefik… in front of Burrow | Reads `X-Forwarded-For` and `X-Forwarded-Proto` from trusted proxy addresses only; allows plain HTTP; leaves the console's certificate to the proxy |

The visitor's real address matters: brute-force protection bans by address, so without the right mode Burrow would see (and could ban) the proxy itself.

**Cloudflare:** turn the orange cloud on for `mailbox.example.com` only, and set SSL/TLS to "Full" or "Full (strict)". "Flexible" works too but leaves the hop to your server unencrypted. Adding a Cloudflare API token in the wizard makes certificate issuance independent of the proxy (DNS validation).

**Own reverse proxy:** your proxy usually owns ports 80 and 443, so publish Burrow's web port on localhost instead and keep the mail ports as they are:

```yaml
    ports:
      - "25:25"
      - "465:465"
      - "587:587"
      - "993:993"
      - "127.0.0.1:8080:80"
```

Burrow still needs a certificate for the mail host name. Either add a Cloudflare API token (DNS validation), or let the proxy pass Let's Encrypt's HTTP challenge for the mail host through. An Nginx example:

```nginx
server {
    listen 443 ssl;
    server_name mailbox.example.com;
    # ssl_certificate / ssl_certificate_key: your proxy's certificate

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}

server {
    listen 80;
    server_name mail.example.com;

    location /.well-known/acme-challenge/ {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
    }
}
```

The default trusted proxy list covers localhost and private networks, which includes Docker's own network, so it rarely needs changing.

## Ports

| Port | Used for |
| --- | --- |
| 25 | Incoming mail from other servers |
| 80 | Let's Encrypt HTTP validation, redirect to HTTPS |
| 443 | Admin console |
| 465 | Sending from mail apps (SSL/TLS) |
| 587 | Sending from mail apps (STARTTLS) |
| 993 | Reading mail from mail apps (IMAP over TLS) |

## Data and backups

Everything is in the `/data` volume (`./data` next to `docker-compose.yml`):

| Path | Contents |
| --- | --- |
| `burrow.db` | SQLite database: settings, domains, mailboxes, DKIM keys, queue |
| `burrow.json` | Only present after switching to PostgreSQL: the connection string |
| `mail/` | Message files |
| `queue/` | Outbound messages waiting to be sent |
| `certs/` | TLS certificates and ACME account |

To back up, stop the container and archive the whole folder.

## Known limitations

- **Forwarding to external addresses** rewrites the envelope sender to `postmaster@` of the alias's domain so SPF passes at the receiver. There is no SRS yet, and DMARC-strict senders may still land in the receiver's spam folder.
- **IPv6 clients behind Docker's port mapping** reach Burrow from a private address, so SPF can't be checked for them and they are never banned. IPv4 is not affected. If you need IPv6, run the container with `network_mode: host`.
- **Port checks from inside the server** depend on the provider allowing hairpin connections; a yellow result in the wizard is not necessarily a problem.

## Development

Requirements: Go 1.26, Node.js 22 or newer.

```sh
# Admin UI (output goes to web/dist and is embedded in the Go binary)
cd web && npm install && npm run build && cd ..

# Run on unprivileged ports, without asking Let's Encrypt for certificates
BURROW_ACME=off BURROW_DATA=./data \
BURROW_HTTP=:8080 BURROW_HTTPS=:8443 BURROW_SMTP=:2525 \
BURROW_SUBMISSION=:2587 BURROW_SUBMISSIONS=:2465 BURROW_IMAP=:2993 \
go run ./cmd/burrow

# UI with hot reload against the server above (proxies /api to :8080)
cd web && npm run dev

# End-to-end tests: SMTP, IMAP, setup wizard and admin API on local ports
go test ./internal/e2e/
```

The environment variables above exist for development only; the Docker image needs none.

| Folder | Contents |
| --- | --- |
| `cmd/burrow` | Entry point, `healthcheck` and `version` subcommands |
| `internal/smtpd`, `internal/imapd` | SMTP and IMAP servers |
| `internal/queue`, `internal/delivery`, `internal/inbound` | Outbound queue, local delivery and aliases, SPF/DKIM/DMARC checks |
| `internal/mailstore`, `internal/store`, `internal/db` | Message storage, data access, SQLite/PostgreSQL |
| `internal/tlsmgr`, `internal/dnscheck`, `internal/cloudflare` | Certificates, DNS and environment checks, Cloudflare API |
| `internal/web`, `internal/app` | HTTP API and wiring |
| `web/` | React admin console (Liquid Glass style, see [docs/UI.md](docs/UI.md)) |

## Docs

- [Feature plan](docs/FEATURES.md): features by release, the web setup wizard and the minimal docker-compose.yml
- [UI design spec](docs/UI.md): Liquid Glass style, design tokens and the control demo spec for the admin UI

## 中文说明

Burrow 是一个开源的自建邮局，用 Docker 部署，全部配置都在网页向导里完成。

1. 把本仓库的 `docker-compose.yml` 放到服务器上的空文件夹里，运行 `docker compose up -d --build`。
2. 运行 `docker compose logs burrow`，复制日志里的一次性设置链接，用浏览器打开。
3. 按向导走：检查服务器、填域名、添加 DNS 记录（域名在 Cloudflare 的话可以一键写入）、申请证书、创建管理员邮箱。

注意：服务器要能连出 25 端口（很多云服务商默认封锁，需要提工单解封），防火墙要放行 25、80、443、465、587、993。建议在 VPS 服务商后台把 IP 的反向解析设成邮件主机名。所有数据都在 `./data` 文件夹里，备份时打包这个文件夹即可。

网页后台可以直接访问（默认），也可以放在 Cloudflare（橙色云朵）或你自己的 Nginx/Caddy 后面，在向导的“网页后台的访问方式”或后台设置里选择，详见上面的 “Web console behind Cloudflare or a reverse proxy”。邮件主机名永远不能经过代理。

镜像由 GitHub Actions 自动构建（amd64 和 arm64），推送到 GitHub Container Registry。打一个 `v1.2.3` 这样的 git 标签就会发布对应版本和 `latest`。

## License

To be decided.
