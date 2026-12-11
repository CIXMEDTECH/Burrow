# Changelog

All notable changes to Burrow are listed here. Versions follow [Semantic Versioning](https://semver.org/); release images are published as `ghcr.io/cixmedtech/burrow:<version>`.

## Unreleased

### Webmail

- Every mailbox user can now read and send mail in the browser at `/mail` on the web host. Users without admin rights land there after logging in; admins reach it from the sidebar.
- Folders with unread counts, search, multi-select, mark read/unread, flag, archive, junk, move, delete (to Trash, then for good), empty Trash and Junk, create, rename and delete folders.
- Reading: HTML mail is shown in a sandboxed frame with no scripts, remote images are blocked until you allow them (once or always for that sender), inline `cid:` images and old charsets such as GBK display correctly, attachments download, the original message can be saved as `.eml`.
- Writing: compose, reply, reply all and forward (with the original attachments), Cc and Bcc, attachments up to the message size limit, drafts, sending as one of your aliases. Sent mail is DKIM-signed and copied to Sent; local recipients get it at once.
- The web and IMAP share the same mail store, so changes show up in phone and desktop apps.

### Phone and mail app setup

- The Apple profile now has a fixed identifier, so installing it again updates the account instead of adding a second one.
- "用 iPhone 扫码安装": the account page shows a QR code with a 15-minute link, so the profile can be installed on the phone without logging in there.
- Thunderbird-style autoconfig answers for every hosted domain (from `autoconfig.<domain>` or the address entered), works over plain HTTP on port 80, and lists port 587 (STARTTLS) next to 465. The DNS page suggests an optional `autoconfig.<domain>` record.
- The setup page says that one hostname is used for both IMAP and SMTP.
- New setting "旧的邮件主机名": old names such as `imap.xxx.com` and `smtp.xxx.com` from a previous mail server get certificates too, so devices set up with them keep working. Their A/AAAA records are listed on the DNS page.

## 0.1.1 (2026-12-10)

### IPv6

- Sending over IPv6 is now a setting ("用 IPv6 发信"), off by default: Burrow sends over IPv4 only unless it is on. It can only be switched on after Burrow has checked that the IPv6 address it sends from has a PTR naming the mail host, that the mail host's AAAA record contains it, and that outgoing port 25 works over IPv6.
- Server check: IPv6 reverse DNS, incoming ports over IPv6, outgoing port 25 over IPv6, and whether the container itself has IPv6. Port 465 is now checked as well.
- The IPv6 PTR is listed with the DNS records, and becomes required while sending over IPv6.
- Warning in the logs and on the overview page when mail servers connect from Docker's gateway or another private address, which means the container has no IPv6 and the real client addresses are hidden.
- Mail from such hidden clients that fails a DMARC `reject` policy goes to Junk instead of being rejected, since SPF couldn't be checked for it.
- README: how to give the container IPv6 (`enable_ipv6` in Compose on Docker 27 or newer, or `network_mode: host`).

### Certificates and Cloudflare

- Cloudflare account-owned API tokens (`cfat_…`) are accepted. Burrow used to check tokens at `/user/tokens/verify`, which only knows user tokens, so account tokens were reported as invalid. It now checks that the token can see the domain's zone, which works for both kinds and needs no account ID. A new token entered in the settings is checked before it is saved.
- With a Cloudflare token, certificates are validated through DNS only. Attempts started before the token was saved are now stopped when the settings change; they used to keep retrying with HTTP or TLS-ALPN validation in the background and show their errors.
- Behind your own reverse proxy, the TLS-ALPN challenge (port 443) is no longer used.
- During setup, certificates are only requested from the certificate step on, so early attempts can't use up Let's Encrypt's limit of failed validations.
- Failed certificates show what to do in plain words (proxy in the way, port closed, DNS record missing, rate limit, Cloudflare permissions), with the raw error folded away.

### Setup

- Cloudflare in front of your own reverse proxy is supported: in "own reverse proxy" mode, a switch adds Cloudflare's ranges (the word `cloudflare`) to the trusted proxies, so the visitor's real address is found behind both. Cloudflare's `CF-Visitor` header also counts as HTTPS.
- The certificate step no longer asks to "switch to HTTPS" when the browser already uses HTTPS through a proxy Burrow doesn't know about (it used to send you back to the same page); it explains which access mode to pick instead. Plain-HTTP requests that a local proxy forwarded from HTTPS are no longer redirected to HTTPS, which would loop.
- Before setup is finished, every page leads to the wizard. The login page no longer appears while no account exists; the wizard explains how to get the one-time setup link.

### Fixes

- A manually entered IPv6 address is no longer cleared when the server check can't detect IPv6 from inside the container.

### Releases

- New branch scheme: development on `edge`, releases on `main`. Pushes to `edge` publish the `edge` image.
- Merging into `main` publishes the version from `internal/app/app.go` as `x.y.z`, `x.y` and `latest` (and `x` from 1.0 on), creates the git tag and a GitHub Release with the notes from this changelog. A commit on `main` without a new version only gets a `sha-` tag and a warning.

## 0.1.0 (2026-12-10)

The first release.

### Mail

- SMTP server for incoming mail on port 25, with SPF, DKIM and DMARC checks and `Authentication-Results` headers. Mail failing DMARC is rejected or moved to Junk according to the sender's policy.
- Submission for mail apps on ports 465 (SSL/TLS) and 587 (STARTTLS), with sender address checks and DKIM signing.
- Outbound queue that retries for up to 5 days and sends bounce messages.
- IMAP server on port 993 with IDLE push, folders, flags, search, copy and move.
- Multiple domains, mailboxes with storage quotas, aliases and forwarding, `+tag` subaddressing, optional catch-all, automatic `postmaster@` and `abuse@`.

### Setup and administration

- Web setup wizard: server and port checks (including outbound port 25), public IP detection, domain and host names, every DNS record with copy buttons and live checks, one-click DNS through the Cloudflare API, Let's Encrypt certificates, first admin mailbox.
- Admin console in the Liquid Glass style: overview, domains with live DNS status and DKIM key rotation, mailboxes, aliases, outbound queue, logs, banned IPs and settings.
- Account page for every user: two-factor authentication (TOTP), app passwords, mail app settings, iPhone/Mac configuration profile and test message.
- Choice of how the web console is reached: directly, through Cloudflare's proxy, or behind your own reverse proxy (trusted proxy list, plain HTTP allowed).
- SQLite by default, with a one-step migration to PostgreSQL.

### Security

- One-time setup link printed in the container log.
- Brute-force protection shared by the web console, IMAP and SMTP.
- App passwords required for mail apps once two-factor authentication is on.

### Deployment

- Docker image of about 22 MB (distroless), with a health check. `docker-compose.yml` contains only the image, ports and one data folder.
- GitHub Actions workflow that builds amd64 and arm64 images and publishes them to GitHub Container Registry, with versions taken from git tags.

### Known limitations

- Forwarding to external addresses uses `postmaster@` of the alias's domain as the envelope sender; there is no SRS yet.
- IPv6 clients behind Docker's port mapping can't be SPF-checked or banned.
- No webmail, spam filtering (Rspamd), backups or monitoring yet; they are planned for later releases.
