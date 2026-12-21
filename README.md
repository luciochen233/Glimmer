<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/readme/lucio-monogram-lit-dark.svg">
    <img src="docs/readme/lucio-monogram-lit-light.svg" width="24" height="24" alt="">
  </picture>
  Glimmer
</h1>
<p align="center">
  <img src="docs/readme/akari.svg" width="99" height="20" alt="Akari · 灯火">
</p>
<p align="center">
  <strong>A small light for long links.</strong><br>
  Self-hosted short links, Markdown pages and printable QR cards.
</p>
<p align="center">
  <a href="https://luci.ooo/">Live site</a> ·
  <a href="#features">Features</a> ·
  <a href="#deployment">Deploy</a> ·
  <a href="#integrations">API &amp; MCP</a> ·
  <a href="LICENSE">MIT</a>
</p>

<table>
  <tr>
    <td width="50%"><img src="docs/readme/poster.webp" width="100%" alt="An observatory poster with a QR code for a stargazing night."></td>
    <td width="50%"><img src="docs/readme/field-guide.webp" width="100%" alt="A visitor's phone showing a star chart beside a telescope."></td>
  </tr>
  <tr>
    <td valign="top"><strong>On the poster</strong><br>Give the event a short link like <code>/stars</code>. Add a title and print the QR card.</td>
    <td valign="top"><strong>At the telescope</strong><br>Visitors scan to open your guide. Edit the schedule anytime without reprinting the poster.</td>
  </tr>
</table>

Glimmer lets you share links, notes and files on your own domain. Point a short link at any URL, or write a page in the built-in pastebin and attach the files your readers need.

<details>
<summary><strong>See the actual QR card and Markdown page</strong></summary>

The browser generated this [full-size PNG](docs/readme/share-card.png) for a fictional event. The sample address illustrates the output and does not lead to a live guide.

<p align="center">
  <img src="docs/readme/share-card.png" width="520" alt="Glimmer's exported QR card for Stargazing night at go.example.org/stars.">
</p>

The short link points to a public Markdown paste. This is what a visitor sees.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/readme/paste-dark.webp">
    <img src="docs/readme/paste-light.webp" width="520" alt="The public Stargazing night paste with a program table and packing list.">
  </picture>
</p>

</details>

## Features

<picture>
  <source media="(max-width: 640px) and (prefers-color-scheme: dark)" srcset="docs/readme/mobile-dark.webp">
  <source media="(max-width: 640px)" srcset="docs/readme/mobile-light.webp">
  <source media="(prefers-color-scheme: dark)" srcset="docs/readme/desk-dark.webp">
  <img src="docs/readme/desk-light.webp" width="100%" alt="Glimmer's dashboard showing sample short links, destinations and click counts for the observatory.">
</picture>

*The dashboard above uses fictional links and click counts. The [live site](https://luci.ooo/) shows the visitor view. Creating content requires sign-in.*

- **Short links.** Pick a memorable name or let Glimmer generate one. See click counts, open your 20 most visited links and edit a destination without changing its short address.
- **QR cards.** Copy the link, get its SVG code or save a named 2520 × 1080 PNG for a poster, slide or handout. Reopen previous cards from the same browser.
- **Pastes.** Publish Markdown with tables or plain text with a copy button. Share an open page, require a token or append `?raw=1` for the source.
- **Uploads.** Paste an image straight into the editor, attach a file or reuse an upload. Browse thumbnails, copy Markdown and resize PNGs and JPEGs in place.
- **Your own server.** Keep separate [accounts](#more-than-one-user) on one instance. SQLite stores the records, a directory holds the files and the binary includes both themes, fonts and scripts.

## Deployment

Build with **[Go 1.26.1 or later](go.mod)**. Glimmer uses pure-Go SQLite and needs no separate database service or frontend build.

<details>
<summary><strong>macOS and Linux</strong> · Run a local instance</summary>

```sh
git clone https://github.com/luciochen233/Glimmer.git
cd Glimmer
cp config.example.toml config.toml
CGO_ENABLED=0 go build -o glimmer .
```

Before starting, set `host = "127.0.0.1"` under `[server]`. The template's empty host listens on all interfaces. Keep `base_url = "http://localhost:8888"` for the local trial.

Choose a password. In Bash or Zsh, use a private terminal to generate its bcrypt hash without typing the password into shell history.

```bash
printf 'Password: '
IFS= read -rs password
printf '\n'
./glimmer --hash-password "$password"
unset password
```

The helper receives the password as a process argument. Paste the hash into `password_hash` under `[admin]`, keeping the quotes. **There is no default password.** The server refuses to start with an empty hash.

```sh
./glimmer --config config.toml
```

Open [the dashboard](http://localhost:8888/admin), sign in as `admin` with your password and choose **New Link**. Visit [the homepage](http://localhost:8888/) in a private window to check the signed-out view.

</details>

<details>
<summary><strong>Windows and Raspberry Pi</strong> · Build for another platform</summary>

In Windows PowerShell, start in a fresh checkout.

```powershell
Copy-Item config.example.toml config.toml
$env:CGO_ENABLED = "0"
go build -o glimmer.exe .
.\glimmer.exe --hash-password "replace-with-your-password"
```

Use a private terminal. A literal password can appear in shell history and process listings. Set `[admin] password_hash` to the result and `[server] host` to `"127.0.0.1"` before running `.\glimmer.exe --config config.toml`.

The [Makefile](Makefile) includes `make build-linux` for Linux amd64 and `make build-arm` for 32-bit Linux using `GOARM=5`, compatible with the original Raspberry Pi Zero. To cross-compile from a Unix shell and copy the service files to a Pi, replace the example SSH destination below.

```sh
make build-arm
scp glimmer-arm pi@raspberrypi.local:~/glimmer
scp config.toml pi@raspberrypi.local:~/config.toml
scp -r deploy pi@raspberrypi.local:~/
```

The other targets are `build` (native binary named `glimmer.exe`), `run`, `hash` and `clean`.

</details>

<details>
<summary><strong>Linux service</strong> · Install with systemd or SysV init</summary>

On Debian or Ubuntu, place the Linux binary `glimmer`, your prepared `config.toml` and the `deploy/` directory together. The [installer](deploy/install.sh) creates a service account, installs the binary under `/opt/glimmer` and enables the [systemd unit](deploy/glimmer.service) or [SysV script](deploy/glimmer.init).

```sh
sudo sh deploy/install.sh
```

**Before starting**, check `/etc/glimmer/config.toml`. The installer adjusts the database path on a fresh install, leaves the upload path unchanged and preserves an existing config. Set both paths explicitly. The systemd unit permits writes under `/var/lib/glimmer`.

```toml
[database]
path = "/var/lib/glimmer/urls.db"

[upload]
dir = "/var/lib/glimmer/uploads"
max_size_mb = 50
```

The installer does not copy existing data. If migrating, restore the database and uploads with permissions for the `glimmer` user before starting.

```sh
sudo systemctl start glimmer
sudo systemctl status glimmer
sudo journalctl -u glimmer -f
```

With SysV, use `sudo service glimmer start` and check `/var/log/glimmer.log`. After configuration changes, restart the service.

</details>

<details>
<summary><strong>HTTPS and nginx</strong> · Put Glimmer on your domain</summary>

Set the public URL **before printing codes**. Glimmer builds short links from `base_url`. A phone scanning a localhost URL would look for Glimmer on the phone itself.

```toml
[server]
host = "127.0.0.1"
port = 8888
base_url = "https://go.example.org"
trust_proxy = true
proxy_hops = 1
```

For nginx on the same host, use the following site as a starting point. Replace the hostname, enable the site and check it with `sudo nginx -t`. Reload nginx and configure HTTPS, for example with `sudo certbot --nginx -d go.example.org`. Verify HTTPS before signing in.

```nginx
server {
    listen 80;
    server_name go.example.org;
    client_max_body_size 52m;

    location / {
        proxy_pass http://127.0.0.1:8888;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 120s;
        proxy_send_timeout 120s;
    }
}
```

- **Direct connections.** Leave `trust_proxy = false`. With a proxy, enable it only when the backend is reachable exclusively through trusted proxies. Otherwise clients can supply their own forwarding headers. Leaving it off behind nginx makes visitors share one rate limit.
- **Proxy chains.** Glimmer reads `X-Forwarded-For` from the right. The example replaces it with one address. For Cloudflare → nginx → Glimmer, use `$proxy_add_x_forwarded_for` and two hops only when the trusted chain supplies both addresses and the origin accepts requests solely from [Cloudflare's published ranges](https://www.cloudflare.com/ips/).
- **HTTPS.** With Cloudflare, use Full (strict) TLS to the origin. Enable HSTS at the HTTPS edge after checking the site. Start with a short lifetime and consider subdomains separately.
- **Health.** Check `/healthz` for HTTP 200 and `{"status":"ok"}`. A failed SQLite ping returns 503. Check a known short URL with `curl -I`. Glimmer sends a 301 redirect, which browsers can cache after you edit the destination.

</details>

## Configuration and privacy

Use [config.example.toml](config.example.toml) as the reference. Keep `config.toml` private and restart Glimmer after editing it.

> [!IMPORTANT]
> A token protects the paste itself. **Anyone with a direct upload URL can open that file**, including images embedded in a protected paste. Token-bearing URLs can appear in browser history, the owner's request log and proxy logs.

<details>
<summary><strong>Links, pastes and upload limits</strong></summary>

- **Links.** Destinations accept HTTP or HTTPS and up to 2,048 bytes. Bare domains get `https://`. The example sets `[slugs] length = 7`. Custom names allow up to 64 letters, digits, hyphens and underscores. Glimmer normalizes them to lowercase and reserves route names. Without a custom slug it reuses your own existing link to the same URL.
- **QR cards.** Choose **New Link**, shorten a URL, fill in **Share name** and select **Generate Image**, then **Save Image**. The browser keeps up to 100 previous results per user on that device. Clicks count redirects handled by Glimmer.
- **Pastes.** The editor accepts up to 512 KiB. Share `/bin/{name}` or `/bin/{name}/{token}`. Supply a token or generate a 12-character one. A hidden protected paste returns 404 instead of a prompt if the token is missing or wrong. Raw views still require the token.
- **Uploads.** Image requests default to 50 MiB and file requests have a fixed 5 MiB cap, including multipart overhead. The image endpoint checks PNG, JPEG, GIF and WebP signatures. Glimmer saves files under random names and keeps original display names in SQLite. Images display inline, other files download as attachments. Thumbnails are cached at up to 512 pixels on the long side. Resizing a PNG or JPEG replaces the original.

</details>

<details>
<summary><strong>Storage, sessions and backups</strong></summary>

| Setting | Behavior |
| --- | --- |
| `[server] port` and `base_url` | The template uses `8888` and `http://localhost:8888`. The loader falls back to `8080` and `http://localhost:8080` when omitted. |
| `read_timeout` and `write_timeout` | 5s and 10s. Upload handlers extend both deadlines to 120s. |
| `max_concurrent` | 64 requests in flight. Additional requests receive HTTP 503. |
| `[admin] session_hours` | 24 hours. Hashed session identifiers persist in SQLite across restarts. |
| `[database] path` and `[upload] dir` | `./data/urls.db` and `./data/uploads`, relative to the working directory. |

Glimmer checks CSRF tokens on forms and verifies browser request origins. It rate-limits failed sign-ins and token guesses. Session cookies use HttpOnly, SameSite=Lax and Secure on HTTPS. The owner's **Log** holds 100 recent requests in memory, including paths and IP addresses. Restarting clears it.

**Before upgrading**, stop Glimmer and back up the database with its SQLite sidecar files, the uploads directory and the private configuration. Migrations run at startup. Restore all three together when rolling back. See [the schema and migrations](internal/db/db.go).

</details>

## More than one user

Each account has separate links, pastes, uploads, dashboard counts and browser history. Public URLs still work across accounts. Slugs and paste names must be unique across the server.

<details>
<summary><strong>Cloudflare Access, ownership and migration</strong></summary>

Protect `/admin` and its subpaths with Cloudflare Access and configure the application's team domain and audience. Glimmer verifies the signed assertion against the team's keys and matches the verified email to a user.

```toml
[admin.cloudflare_access]
team_domain = "yourteam.cloudflareaccess.com"
aud = "<admin application audience>"

[[users]]
id = "owner"
name = "Owner"
email = "owner@example.org"

[[users]]
id = "editor"
name = "Editor"
email = "editor@example.org"
```

- **Keep the owner first and IDs stable.** The first account inherits existing records and sessions. Its storage key is `admin`. Other accounts use their configured IDs. Changing the first entry can hand the original owner's data to another person.
- On upgrade, Glimmer adds ownership to pastes and uploads and a user ID to sessions. Files without metadata belong to the owner. Only the owner sees the request log, legacy anonymous links and application links.
- Use `emails` for multiple addresses belonging to one user. With `[[users]]`, the listed addresses form the allowlist unless the Access section specifies an additional `emails` restriction. Unregistered emails are refused.
- Without `[[users]]`, every allowed Access identity signs in as the same owner. Set `emails` explicitly for single-user Access. The password remains an owner login.

</details>

## Integrations

Use the REST API to give another application its own set of links. Use the Model Context Protocol (MCP) for a client that also needs pastes or uploads. Both accept `Authorization: Bearer <key>` or `X-API-Key: <key>`.

<details>
<summary><strong>REST link API</strong> · Keys, endpoints and examples</summary>

For an app such as [Solis](https://github.com/luciochen233/Solis), generate a distinct key with `openssl rand -hex 24`. Add a block per application and restart Glimmer.

```toml
[[api.keys]]
name = "solis"
key = "<replace with a unique random key>"
```

Names allow 1–32 lowercase letters, digits, hyphens and underscores. Keys require at least 24 characters. Keep the name stable when rotating the key. Each application can only manage its own links and cannot use MCP. The owner sees them under **App Links**.

REST routes are available with an application key or with an enabled MCP owner key. The latter reaches the owner's, anonymous and application links. Other users' links stay separate. Personal MCP keys do not authorize REST requests.

| Method | Path | Result |
| --- | --- | --- |
| POST | `/api/links` | Send `url` and optionally `slug`. Returns 201, or 200 for a reused link when no slug was supplied. |
| GET | `/api/links` | Returns up to 1,000 links in `links`, newest first. |
| GET | `/api/links/{slug}` | Returns the matching record. |
| PATCH | `/api/links/{slug}` | Supply `url`, `slug` or both. Omitted fields stay unchanged. |
| DELETE | `/api/links/{slug}` | Returns `deleted` and the removed `slug`. |

Set `GLIMMER_URL` to your base URL and `GLIMMER_API_KEY` to the application key in your shell. These requests create a link and then update its destination.

```sh
curl -X POST "$GLIMMER_URL/api/links" \
  -H "Authorization: Bearer $GLIMMER_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.org/observatory/guide","slug":"stars"}'

curl -X PATCH "$GLIMMER_URL/api/links/stars" \
  -H "Authorization: Bearer $GLIMMER_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.org/observatory/new-guide"}'
```

Responses include `id`, `slug`, `url`, `short_url`, `created_by`, `clicks` and `created_at`. Unknown JSON fields are rejected. Errors include an `error` field. Expect 400 for invalid input, 401 for invalid credentials, 404 for inaccessible or missing links, 409 for a taken slug and 429 for repeated authentication failures.

</details>

<details>
<summary><strong>MCP</strong> · Tools, personal keys and OAuth</summary>

Edit the existing section to enable `POST /mcp`. Replace the placeholder before restarting.

```toml
[mcp]
enabled = true
api_key = "<unique random owner secret>"
```

The shared key and HTTP Basic authentication with admin credentials both act as the owner. For individual access, give each user a distinct `mcp_api_key` of at least 24 random characters in their `[[users]]` entry. Protect `/mcp` separately from `/admin`. These tools can change and delete records.

| Resource | Tools |
| --- | --- |
| Links | `list_links`, `get_link`, `create_link`, `update_link`, `delete_link` |
| Pastes | `list_pastes`, `get_paste`, `create_paste`, `update_paste`, `delete_paste` |
| Uploads | `list_uploads`, `delete_upload` |

For OAuth clients, use a separate Cloudflare Access application with Managed OAuth on `/mcp`. Set `team_domain`, `aud` and `emails` under `[mcp.cloudflare_access]`. With multiple users, omit `emails` to use the configured addresses. A separate hostname lets key clients keep using the original endpoint. Glimmer verifies the signed token and selects the matching account.

</details>

## Contributing

Include a minimal example, your OS, Go version and expected result when [reporting an issue](https://github.com/luciochen233/Glimmer/issues). Replace real links, tokens and visitor data with samples. Run `go test ./...` and `go build ./...` before submitting changes.

<details>
<summary><strong>Project layout and HTTP routes</strong></summary>

[main.go](main.go) loads the [configuration](internal/config/) and opens [SQLite](internal/db/). The [HTTP server](internal/server/) embeds the [templates](internal/server/templates/) and [static assets](internal/server/static/), so rebuild after editing them. The [slug generator](internal/slug/), [Access verifier](internal/cfaccess/) and [HTTP middleware](internal/httpguard/) are separate packages.

| Routes | Purpose |
| --- | --- |
| `GET /`, `POST /shorten` | Public overview or signed-in form. Shortening requires a session and redirects to `/?slug=...`. |
| `GET /{slug}`, `GET /healthz`, `GET /static/*` | Redirect, database health and embedded assets |
| `GET /bin/{name}`, `GET /bin/{name}/{token}` | Read a paste. Use `?raw=1` for source or `?embed=1` for the preview body. |
| `GET /uploads/{filename}`, `GET /uploads/thumb/{filename}` | Public files and cached thumbnails |
| `GET/POST /admin/login`, `POST /admin/logout` | Session management |
| `GET /admin`, `GET /admin/log` | Link dashboard and owner-only request log |
| `GET/POST /admin/edit/{id}`, `POST /admin/delete/{id}`, `GET /admin/qr/{slug}` | Edit, remove or get a link QR code |
| `GET /admin/bin`, `GET/POST /admin/bin/new`, `GET/POST /admin/bin/edit/{id}` | List, create and edit pastes |
| `POST /admin/bin/delete/{id}`, `GET /admin/bin/qr/{name}` | Remove a paste or get its QR code |
| `POST /admin/upload`, `POST /admin/upload-file`, `GET /admin/uploads` | Upload images and files or browse them |
| `POST /admin/uploads/resize/{filename}`, `POST /admin/uploads/delete/{filename}` | Resize or remove an upload |
| `/api/links`, `/api/links/{slug}`, `POST /mcp` | Optional [integrations](#integrations) |

Use the [route registrations](internal/server/server.go) and [isolation tests](internal/server/isolation_test.go) together when adding an endpoint.

</details>

## License

Glimmer is available under the [MIT License](LICENSE).
