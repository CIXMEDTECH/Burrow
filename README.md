# Burrow

Burrow is an open-source, self-hosted mail server that you deploy with Docker and set up entirely in a web wizard.

> **Version 0.1.1.** See the [changelog](CHANGELOG.md). Burrow is new and has seen little production use yet, so try it on a spare domain first.

[中文说明](#中文说明)

## What you get

- **Mail server:** SMTP for incoming mail (port 25), submission for mail apps (465 and 587) with a retrying outbound queue and bounce messages, IMAP (993) with IDLE push, folders, flags, search and move.
- **Deliverability and authentication:** DKIM signing, SPF/DKIM/DMARC checks on incoming mail (`Authentication-Results`, spoofed mail goes to Junk or is rejected per DMARC policy).
- **TLS everywhere:** certificates from Let's Encrypt for the mail host and the web host, renewed automatically. HTTP validation by default, DNS validation when you add a Cloudflare token.
- **Domains, mailboxes and aliases:** any number of domains, per-mailbox quotas, aliases that forward to local or external addresses, `+tag` subaddressing, optional catch-all.
- **Setup wizard:** checks ports and outbound port 25, detects the public IP, shows every DNS record with copy buttons and checks them live, writes them for you through the Cloudflare API, gets certificates, creates the first admin.
- **Webmail:** every user reads and sends mail in the browser at `https://<web host>/mail`: folders, search, HTML mail in a script-free sandbox with remote images blocked by default, attachments, reply, forward, drafts (saved automatically), Bcc and sending from aliases. Mail is written in Markdown with a formatting bar and a live preview and goes out as HTML plus plain text; plain text only is one click away. Signatures, address suggestions from past mail, pasted screenshots as attachments. Same mail store as IMAP.
- **Admin console:** overview, domains with live DNS status, mailboxes, aliases, outbound queue, logs, banned IPs and settings. Admins can open any mailbox in the webmail (for handovers or a disabled account); every visit and what was opened, sent, moved or deleted is kept in an access log for a year, opened mail stays unread, and users can see on their account page when an admin was in their mailbox (can be turned off). Every user also gets an account page with 2FA (TOTP), app passwords, mail app settings and an iPhone/Mac configuration profile (download it, or scan a QR code with the phone). IMAP and SMTP share one hostname; old `imap.`/`smtp.` names from a previous server can be kept as aliases.
- **Safety:** a one-time setup link printed in the container log, login brute-force protection across web, IMAP and SMTP, app passwords required for mail apps once 2FA is on.
- **Storage:** SQLite by default; switch to PostgreSQL from the wizard or the settings page and Burrow migrates the data for you.

Rspamd spam filtering, backups and monitoring are planned for later releases; see [docs/FEATURES.md](docs/FEATURES.md).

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
    image: ghcr.io/cixmedtech/burrow:latest   # or a fixed version such as 0.1.1
```

| Tag | What it is |
| --- | --- |
| `latest` | The newest release |
| `0.1.1`, `0.1` | A fixed release, or the newest patch of a minor version (from 1.0 on there is also a major tag such as `1`) |
| `edge` | The newest development build from the `edge` branch, not for production |
| `beta` | The newest pre-release, when there is one |
| `sha-abc1234` | The build of one commit |

## Cloudflare API token

If your domain's DNS is at Cloudflare, a token lets Burrow write all DNS records with one click and get certificates by DNS validation, which needs neither port 80 nor 443. Create it under "API Tokens" with the "Edit zone DNS" template and your domain as the zone resource (adding "Zone → Zone → Read" doesn't hurt). User tokens and account-owned tokens (starting with `cfat_`) both work; Burrow only needs the token, not the account ID.

With a token, certificates are validated through DNS only. Without one, Let's Encrypt connects to port 80 (and to 443, except behind your own reverse proxy). Certificates are only requested once the wizard reaches the certificate step, so DNS records and the token can be in place first.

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

Burrow still needs a certificate for the mail host name. Either add a Cloudflare API token (DNS validation, easiest), or let the proxy pass Let's Encrypt's HTTP challenge for the mail host through. Port 443 belongs to your proxy, so in this mode Burrow never uses the TLS-ALPN challenge. An Nginx example:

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

**Cloudflare in front of your own proxy** (orange cloud → Nginx → Burrow): choose "own reverse proxy" and turn on "代理前面还有 Cloudflare". This adds the word `cloudflare` to the trusted list, which stands for Cloudflare's address ranges, so Burrow looks past Cloudflare's edge to the visitor's address. Don't choose the Cloudflare mode in this setup: there Burrow expects Cloudflare to connect to it directly.

## Ports

| Port | Used for |
| --- | --- |
| 25 | Incoming mail from other servers |
| 80 | Let's Encrypt HTTP validation, redirect to HTTPS |
| 443 | Admin console |
| 465 | Sending from mail apps (SSL/TLS) |
| 587 | Sending from mail apps (STARTTLS) |
| 993 | Reading mail from mail apps (IMAP over TLS) |

## IPv6

Burrow works fine with IPv4 only. If your server also has an IPv6 address, enter it in the wizard (or in the settings under "公网 IP 和 IPv6"): Burrow then lists AAAA records for both host names, and other servers and mail apps can connect over IPv6.

**Give the container IPv6 as well.** Docker's default network has no IPv6. Docker still accepts IPv6 connections on the host, but passes them on from its own gateway address, so Burrow can't see who is connecting: SPF can't be checked for that mail and brute-force attempts can't be banned. Burrow warns about this in the server check and on the overview page. Fix it in one of two ways:

1. **Docker 27 or newer:** add this to the end of `docker-compose.yml`, then recreate the container with `docker compose down && docker compose up -d`:

   ```yaml
   networks:
     default:
       enable_ipv6: true
   ```

   Docker picks a private IPv6 range for the network by itself and passes the real client addresses through. Check your version with `docker version`.

2. **Any Docker version:** use the host's network directly. Replace the whole `ports:` list with `network_mode: host`. Nothing on the host may already use ports 25, 80, 443, 465, 587 or 993.

Also allow the ports over IPv6 in your firewall and in your provider's security group; many providers keep separate IPv4 and IPv6 rules.

**Sending over IPv6 is off by default.** Burrow sends all outgoing mail over IPv4, because Gmail and others are much stricter with mail arriving over IPv6. To turn it on, first set the reverse DNS (PTR) of the IPv6 address to the mail host name at your provider and add the mail host's AAAA record, then switch on "用 IPv6 发信" in the settings. Burrow checks the PTR, the AAAA record and outgoing port 25 over IPv6 before it saves the switch, and keeps checking them in the server check afterwards.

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
- **IPv6 needs IPv6 inside the container.** Without it, IPv6 clients reach Burrow from Docker's gateway address (see [IPv6](#ipv6)). Mail from them is still accepted, but a failed DMARC check moves it to Junk instead of rejecting it, because SPF couldn't be checked.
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

## Releases

Development happens on the `edge` branch; `main` holds releases.

1. Work on `edge`. Every push builds the `edge` image.
2. To release, set `Version` in `internal/app/app.go` and add a `## x.y.z` section to `CHANGELOG.md` on `edge`.
3. Open a pull request from `edge` to `main` and merge it. The build on `main` reads the version, publishes `x.y.z`, `x.y` and `latest`, and creates the git tag `vx.y.z` with a GitHub Release whose notes come from the changelog.

If `main` gets a new commit without a new version, the image is only tagged `sha-…` and the run shows a warning. Pushing a tag such as `v1.2.3` by hand also still publishes that version. Pull requests build on a GitHub-hosted runner without pushing; pushes to `edge` and `main` build on a self-hosted runner with the labels `self-hosted`, `Linux`, `X64`, so one needs to be registered for the repository (or change `runs-on` in `.github/workflows/docker.yml` to `ubuntu-latest`).

## Docs

- [Feature plan](docs/FEATURES.md): features by release, the web setup wizard and the minimal docker-compose.yml
- [UI design spec](docs/UI.md): Liquid Glass style, design tokens and the control demo spec for the admin UI

## 中文说明

Burrow 是一个开源的自建邮局，用 Docker 部署，全部配置都在网页向导里完成。

1. 把本仓库的 `docker-compose.yml` 放到服务器上的空文件夹里，运行 `docker compose up -d --build`。
2. 运行 `docker compose logs burrow`，复制日志里的一次性设置链接，用浏览器打开。
3. 按向导走：检查服务器、填域名、添加 DNS 记录（域名在 Cloudflare 的话可以一键写入）、申请证书、创建管理员邮箱。

注意：服务器要能连出 25 端口（很多云服务商默认封锁，需要提工单解封），防火墙要放行 25、80、443、465、587、993。建议在 VPS 服务商后台把 IP 的反向解析设成邮件主机名。所有数据都在 `./data` 文件夹里，备份时打包这个文件夹即可。

IPv6：只有 IPv4 也完全可以用。服务器有 IPv6 的话，在向导或设置里填上地址，Burrow 会生成 AAAA 记录。同时要让容器也有 IPv6，否则 IPv6 来信在 Burrow 看来都来自 Docker 网关，做不了 SPF 检查也封禁不了暴力破解（服务器检查和概览页会提醒）。两种办法：Docker 27 及以上在 `docker-compose.yml` 末尾加上 `networks: default: enable_ipv6: true` 后执行 `docker compose down && docker compose up -d`；或者把 `ports:` 换成 `network_mode: host`。发信默认只用 IPv4；要用 IPv6 发信，先在服务商后台把 IPv6 的反向解析设成邮件主机名、加好 AAAA 记录，再到设置里打开“用 IPv6 发信”，保存时会自动检查。详见上面的 “IPv6”。

网页邮箱：每个邮箱用户登录 `https://网页主机名/mail` 就能在浏览器里收发信，和手机、电脑上的邮件 App 看到的是同一份邮件。

手机和邮件 App：收信（IMAP 993）和发信（SMTP 465 或 587）都用同一个邮件主机名，比如 `mail.xxx.com`，不需要另外的 `imap.xxx.com`、`smtp.xxx.com`。iPhone、iPad、Mac 在“我的账户”里扫码或下载描述文件一键安装；安卓和其他 App 按页面上列出的设置手动填写。以前的邮局用分开的名字、设备上已经填好了的话，在“设置 → 主机名 → 旧的邮件主机名”里填上这些名字，并把它们的 A 记录指向这台服务器，旧设备不用改。网页后台放在自己的反向代理后面时，想让 Thunderbird 自动配置，把 `autoconfig.你的域名` 也转发给 Burrow。

网页后台可以直接访问（默认），也可以放在 Cloudflare（橙色云朵）或你自己的 Nginx/Caddy 后面，在向导的“网页后台的访问方式”或后台设置里选择，详见上面的 “Web console behind Cloudflare or a reverse proxy”。邮件主机名永远不能经过代理。

镜像由 GitHub Actions 自动构建（amd64 和 arm64），推送到 GitHub Container Registry（`ghcr.io/cixmedtech/burrow`）。日常开发在 `edge` 分支，每次推送都会更新 `edge` 镜像。发版时在 `edge` 上改好 `internal/app/app.go` 里的 `Version` 和 `CHANGELOG.md`，再从 `edge` 向 `main` 提 PR 并合并，`main` 的构建会自动发布 `0.1.1`、`0.1`、`latest` 这几个标签，并创建 git 标签 `v0.1.1` 和 GitHub Release。手动推 `v1.2.3` 这样的 git 标签也照样能发布。

## License

To be decided.
