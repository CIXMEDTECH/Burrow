# Changelog

All notable changes to Burrow are listed here. Versions follow [Semantic Versioning](https://semver.org/); release images are published as `ghcr.io/OWNER/burrow:<version>`.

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
