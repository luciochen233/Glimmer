# Glimmer

A lightweight, single-binary URL shortener and pastebin built in Go. Hosted on [luci.ooo](https://luci.ooo). Designed to run on a Raspberry Pi Zero (512MB RAM, single-core ARM) with minimal dependencies and no external runtime requirements.

---

## Features

### URL Shortener
- **Sign-in only:** Creating a link needs the admin session (or an API/MCP key). A visitor to `/` gets a readme page about Glimmer; existing short links redirect for everyone
- **Auto-scheme:** Submitting `google.com` automatically becomes `https://google.com`
- **Deduplication:** Submitting the same URL a second time returns the existing short link
- **POST-Redirect-GET:** Creating a link 303-redirects to `/?slug=...` — refreshing the result page never prompts to re-submit the form, and the result URL is bookmarkable
- **QR codes:** Server-side SVG QR codes generated for every short link (crisp, no CDN)
- **Share card:** After shortening, the result shows the original URL, the QR code, a custom share name, and the short link with a copy button
- **Generate/Save Image:** One click composites a 21:9 (2520×1080) PNG — QR on the left, share name and short link (always one line) on the right — entirely client-side via canvas, previews it with a print animation, then downloads as `qr-<slug>.png`
- **Local history:** Shortened links are kept in the browser's localStorage (up to 100, per-device). Previous links appear below the form as collapsed two-line boxes (truncated original URL + short link); click to expand back into the full share card and regenerate the image. Stored QR SVGs are re-validated before re-injection
- **Click tracking:** Every redirect increments the click counter
- **Short slugs:** 3-character base-36 auto-generated (`a-z`, `0-9`); up to 64 characters for custom (admin only)

### Admin Dashboard
- Login protected with bcrypt-hashed password; centered dark-theme login card
- **Dark UI** throughout all admin pages (login, dashboard, edit forms, pastes)
- **Stats bar:** live counts of My Links, Anonymous Links, and Quick Links at a glance
- **My Links** card: links the admin created, with edit/delete/QR and click counts
- **Anonymous Links** card: links created without a sign-in, from when shortening was public; also manageable
- **Quick Links tile grid:** Top 20 most-clicked admin links displayed as tiles with favicon, destination hostname, and click count; one click to open
- **Pastes list:** format and token-status badges; empty states with guidance
- Create links with custom slugs
- Edit slug and destination URL

### Pastebin
- **Admin:** Create, edit, delete pastes
- **Public:** Read-only access; optionally protected by a 12-character access token
- **Formats:** Markdown (GitHub-Flavored, rendered server-side) and plain text
- **Raw view:** Append `?raw=1` to any paste URL for `text/plain` output
- **Copy button:** One-click clipboard copy in the paste viewer
- **Image embedding:** Paste an image from clipboard or use the Upload Image button in the paste editor — image is uploaded and a markdown link is inserted at the cursor automatically
- **File attachments:** Use the Upload File button to attach any file type (up to 5 MB); a markdown download link is inserted at the cursor

### Image & File Uploads
- **Two upload modes:**
  - **Images** — PNG, JPEG, GIF, WebP up to 50 MB (configurable). Validated by magic bytes, not file extension.
  - **Files** — any file type up to 5 MB (hard-coded). Validated by extension regex only.
- **Original filenames preserved:** Stored on disk as `[32 hex chars].[ext]` but the user's original filename is recorded in a SQLite `uploads` table and used in the admin listing and the `Content-Disposition` header when the file is downloaded.
- **Uploads management tab:** View all uploaded files with thumbnails (images) or document icons (files), extension chip, original name, file size, and image dimensions.
- **Resize:** Downscale PNG or JPEG images in-place by setting a max dimension — re-encodes JPEG at 85% quality; no additional dependencies.
- **Delete:** Remove individual uploads from the admin uploads tab.
- **Copy markdown:** One-click copy of the `![](/uploads/...)` (images) or `[name](/uploads/...)` (files) link for use in any paste.
- **Public serving:** Uploaded images are served inline at `/uploads/{filename}` and render in public paste views. **Non-image files are forced to download** with `Content-Disposition: attachment` to prevent same-origin XSS via uploaded HTML/SVG/JS.
- **Per-upload timeout:** Upload requests get a 120-second read/write deadline via `http.NewResponseController`; all other routes keep the 5s/10s defaults.

### Security
- CSRF protection on every state-changing POST (double-submit cookie pattern), backed by a global cross-origin check (`Sec-Fetch-Site` / `Origin`) on all non-GET requests
- `crypto/subtle.ConstantTimeCompare` for CSRF and paste token comparisons
- Session cookie: `HttpOnly`, `SameSite=Lax`, conditionally `Secure` when behind HTTPS proxy
- Security headers on all responses: `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy`
- Input length limits: URLs 2048 chars, paste content 512 KB
- URL scheme re-validated before every redirect (defense in depth)
- Sessions persisted in SQLite (only a SHA-256 of the cookie value is stored) with hourly cleanup

---

## Project Layout

```
glimmer/
├── main.go                         # Entry point; flag parsing; --hash-password helper
├── config.toml                     # Runtime configuration (port, admin creds, db path)
├── go.mod / go.sum
├── Makefile
├── deploy/
│   ├── install.sh                  # Install script (auto-detects systemd vs SysV)
│   ├── glimmer.service            # systemd unit file (Ubuntu 15.04+)
│   └── glimmer.init               # SysV init script (Ubuntu 14.04 and older)
├── data/
│   ├── urls.db                     # SQLite database (auto-created on first run)
│   └── uploads/                    # Uploaded images & files (auto-created on first run)
└── internal/
    ├── config/
    │   └── config.go               # TOML config loader; Config struct (incl. UploadConfig)
    ├── db/
    │   └── db.go                   # SQLite open/migrate; Link & Paste & Upload CRUD
    ├── slug/
    │   └── slug.go                 # Base-36 slug generation and validation
    └── server/
        ├── server.go               # HTTP mux registration; security headers middleware
        ├── handlers.go             # All request handlers; template rendering helpers
        ├── middleware.go           # requireAuth, requireCSRF, sessionStore; aliases into internal/httpguard
        ├── static/
        │   ├── css/style.css            # Design system (Lucio theme, dark and light)
        │   ├── js/                      # Per-page scripts (CSP blocks inline JS); base.js + upload.js shared
        │   └── upload.js                # Shared client-side upload helper (window.GlimmerUpload)
        └── templates/
            ├── index.html          # Signed-in home: shorten form + QR share card + local history
            ├── home.html           # Visitor home: readme page (no shorten form)
            ├── admin_login.html    # Login form (dark, centered card)
            ├── admin.html          # Admin dashboard: stats bar, tiles, links tables
            ├── admin_edit.html     # Edit a single link
            ├── admin_bin.html      # Pastes list with format/token badges
            ├── admin_bin_edit.html # Create / edit a paste (with image + file upload)
            ├── admin_uploads.html  # Upload management: list, resize, delete
            ├── bin_view.html       # Public paste viewer (GitHub Gist style)
            └── 404.html            # Not found page
```

---

## Dependencies

| Package | Purpose |
|---|---|
| `github.com/BurntSushi/toml` | TOML config parsing |
| `golang.org/x/crypto/bcrypt` | Admin password hashing |
| `modernc.org/sqlite` | Pure-Go SQLite driver (no CGo required) |
| `github.com/yuin/goldmark` | Markdown rendering (GFM + tables) |
| `rsc.io/qr` | Server-side QR code generation (SVG) |

All other entries in `go.sum` are transitive dependencies of the above.

---

## Getting Started

### Prerequisites

- Go 1.22 or later
- No CGo, no external C libraries, no system SQLite needed

> **Windows note:** If Go is not in your bash `PATH`, prefix every command:
> ```bash
> export PATH="/c/Program Files/Go/bin:$PATH"
> ```

### 1. Clone and install dependencies

```bash
git clone <repo-url>
cd url
go mod download
```

### 2. Configure

Edit `config.toml`:

```toml
[server]
host       = ""                        # "" = all interfaces; "127.0.0.1" behind a local reverse proxy
port       = 8888
base_url   = "http://localhost:8888"   # Used for short links, QR codes, and cookie Secure flag
read_timeout  = "5s"
write_timeout = "10s"

[admin]
username      = "admin"
password_hash = "$2a$10$..."           # See step 3 below
session_hours = 24

[mcp]
enabled = false                         # Enable POST /mcp
api_key = "replace-with-a-long-random-token"

[database]
path = "./data/urls.db"

[slugs]
length = 3   # Auto-generated slug length (characters)

[upload]
dir         = "./data/uploads"   # Where uploaded images & files are stored (auto-created)
max_size_mb = 50                 # Max image upload size in MB (file uploads are hard-capped at 5 MB)
```

### 3. Set your admin password

```bash
./glimmer --hash-password "your-secure-password"
# or via make:
make hash
```

Copy the printed bcrypt hash into `config.toml` under `admin.password_hash`.

### MCP Access

Glimmer can expose a Model Context Protocol endpoint at `POST /mcp`. Enable it in `config.toml`:

```toml
[mcp]
enabled = true
api_key = "replace-with-a-long-random-token"
```

MCP clients can authenticate with `Authorization: Bearer <api_key>` or `X-API-Key: <api_key>`. Basic auth using the configured admin username and password is also accepted. Both act as the owner; with [`[[users]]`](#more-than-one-user), a user's own `mcp_api_key` or Access sign-in acts as that user, and every tool only sees that user's links, pastes and uploads. The endpoint exposes tools for listing, creating, updating, and deleting links and pastes, plus listing and deleting upload metadata/files.

**OAuth clients (Cloudflare Access).** Clients that can only sign in with OAuth, such as Claude's custom connectors, cannot send the API key. For those, put `/mcp` behind a Cloudflare Access application of its own with Managed OAuth turned on (a separate hostname that proxies to this server works well and leaves key-based clients on the main address alone), and set `[mcp.cloudflare_access]` (`team_domain`, `aud`, `emails`). A request that Access authenticated for that application and an allowed email is accepted without the key. The token is verified by this server against the team's signing keys, so a request that reaches the server without passing through Access gains nothing.

### More than one user

Glimmer can be shared by several people, each with links, pastes and uploads of their own. List them in `config.toml`:

```toml
[[users]]                 # the first entry is the owner
id    = "lucio"
name  = "Lucio"           # shown in the sidebar; defaults to id
email = "owner@example.com"
# emails = ["owner@example.com", "other-address@example.com"]   # several Access identities

[[users]]
id    = "shu"             # a-z, 0-9, - or _; never change it once she has data
name  = "Shu"
email = "second-person@example.com"
# mcp_api_key = "at-least-24-random-chars"   # optional personal key for POST /mcp
```

- **Who is who.** A user signs in through Cloudflare Access: the verified email picks the user. An email no user lists is refused, even if Access let it through. The password login and the Basic-auth MCP login are the owner's. The shared `[mcp] api_key` acts as the owner; a user's own `mcp_api_key` acts as that user. If `[admin.cloudflare_access] emails` (or `[mcp.cloudflare_access] emails`) is set, it is an extra gate in front of the users; leave it empty and the users' emails are the allowlist.
- **Separate data.** Each user sees, lists, edits, deletes, resizes and gets QR codes for only their own links, pastes and uploads, in the admin pages and over MCP. Someone else's item looks exactly like one that does not exist. Deduplicating a URL on shortening only reuses your own link. The dashboard's stats and Quick Links are per user.
- **Shared public names.** Short links, paste names and upload files are one public namespace: `/<slug>`, `/bin/<name>` and `/uploads/<file>` work for everyone, and a slug or paste name someone else already uses is simply "taken".
- **The owner.** The first user owns everything created before there were users (no data is rewritten: the owner's rows are stored as `admin`, other users' under their `id`), and is the only one who sees the request log, the Anonymous Links and App Links sections. Other users get 403 on `/admin/log`. Do not reorder the list: the first entry always owns the old data.
- **Upgrading.** On first start the database gains an `owner` column on pastes and uploads and a `user_id` column on sessions, all defaulting to the owner. Existing sessions stay signed in as the owner. Upload files on disk without a database row belong to the owner.
- Without a `[[users]]` section Glimmer behaves as before: one user, and every email Access lets through signs in as them.

### REST API for agents and applications

`/api/links` lets an agent or another application create, read, change and delete short links over plain JSON. (MCP clients get the same operations as the `create_link` / `update_link` / `delete_link` / `get_link` / `list_links` tools on `POST /mcp`.)

**Keys.** Send the key as `Authorization: Bearer <key>` or `X-API-Key: <key>`; keys are compared in constant time, and wrong keys are throttled per client address and logged.

| Key | Configured as | Reach |
|---|---|---|
| Administrator | `[mcp] api_key` (needs `[mcp] enabled = true`) | Every link except those of other `[[users]]` (the owner's, anonymous and applications' links). Also authenticates `POST /mcp` as the owner. Links it creates are recorded as `created_by = "admin"`. |
| Application | one `[[api.keys]]` entry per app | Only the links that app created (`created_by = "api:<name>"`). Any other link looks like it does not exist. Cannot use `/mcp`. |

```toml
[[api.keys]]
name = "solis"                                  # a-z, 0-9, - or _
key  = "replace-with-at-least-24-random-chars"  # e.g. openssl rand -hex 24
```

Give each application its own key: it can be revoked on its own, and a leaked application key cannot read or redirect anyone else's links. The routes exist only when at least one key is configured; without one they return 404 like any unknown path. Links created by applications are listed under **App Links** on the admin dashboard.

**Endpoints**

| Method | Path | Body | Result |
|---|---|---|---|
| `POST` | `/api/links` | `{"url": "...", "slug": "optional"}` | `201` with the new link; `200` with the caller's existing link when the same URL is sent again without a slug |
| `GET` | `/api/links` | — | `200` `{"links": [...]}`, the caller's links, newest first (max 1000) |
| `GET` | `/api/links/{slug}` | — | `200` with the link |
| `PATCH` | `/api/links/{slug}` | `{"url": "...", "slug": "..."}` (either or both) | `200` with the updated link |
| `DELETE` | `/api/links/{slug}` | — | `200` `{"deleted": true, "slug": "..."}` |

Rules:
- `url` — max 2048 chars, `http://` or `https://`. Bare domains are auto-prefixed with `https://`.
- `slug` — lowercase letters, digits, hyphens and underscores, up to 64 chars; reserved words (`admin`, `api`, `bin`, …) are refused. Omit it on create for a generated slug.
- Unknown JSON fields are rejected.

Errors are `{"error": "..."}` with `400` (bad JSON, URL or slug), `401` (missing or wrong key), `404` (no such link, or not yours), `409` (slug already taken), `429` (too many wrong keys from this address) or `500`.

Link payload (snake_case, same as the MCP tools):
```json
{
  "id": 42,
  "slug": "docs",
  "url": "https://example.com/very/long/path",
  "short_url": "https://s.example.com/docs",
  "created_by": "api:solis",
  "clicks": 0,
  "created_at": "2026-06-08T20:36:55Z"
}
```

Examples:
```bash
# create
curl -X POST https://s.example.com/api/links \
  -H "Authorization: Bearer $GLIMMER_API_KEY" \
  -d '{"url":"https://example.com/docs"}'

# point it somewhere else
curl -X PATCH https://s.example.com/api/links/docs \
  -H "Authorization: Bearer $GLIMMER_API_KEY" \
  -d '{"url":"https://example.com/docs/v2"}'

# delete
curl -X DELETE https://s.example.com/api/links/docs \
  -H "Authorization: Bearer $GLIMMER_API_KEY"
```

### 4. Build and run

```bash
# Windows
make build
./glimmer.exe

# Linux / macOS
make build-linux
./glimmer

# Raspberry Pi Zero (ARMv5)
make build-arm
# Copy glimmer-arm to the Pi, then run it there
```

The server starts on `http://localhost:8888` (or whatever port you set).

---

## Makefile Targets

| Target | Description |
|---|---|
| `make build` | Build `glimmer.exe` for Windows (stripped binary) |
| `make build-linux` | Build `glimmer` for Linux x86-64 |
| `make build-arm` | Cross-compile `glimmer-arm` for Raspberry Pi Zero (ARMv5) |
| `make run` | Build then immediately run on Windows |
| `make clean` | Remove all compiled binaries |
| `make hash` | Interactively hash a password for `config.toml` |

---

## Deploying to Raspberry Pi Zero

```bash
# On your dev machine — cross-compile for ARMv5 (Pi Zero)
make build-arm

# Copy binary, config, and deploy scripts to the Pi
scp glimmer-arm    pi@raspberrypi.local:~/glimmer
scp config.toml     pi@raspberrypi.local:~/config.toml
scp -r deploy/      pi@raspberrypi.local:~/deploy/
```

The binary is fully self-contained — no Go runtime, no system SQLite, no shared libraries required.

### Install as a system service

The `deploy/` directory contains an install script and service files compatible with Ubuntu/Debian (both modern systemd and older SysV init systems):

```bash
# On the Pi (or any Ubuntu/Debian host):
chmod +x glimmer
sudo ./deploy/install.sh
```

The script will:
- Create a dedicated `glimmer` system user
- Install the binary to `/opt/glimmer/`
- Install the config to `/etc/glimmer/config.toml`
- Create `/var/lib/glimmer/` for the database
- Register and enable the service (systemd or SysV, auto-detected)

**After install**, set your admin password hash in the config:

```bash
/opt/glimmer/glimmer -hash-password "your-secure-password"
# Paste the output into /etc/glimmer/config.toml → admin.password_hash
sudo systemctl start glimmer
```

**Service management:**

```bash
sudo systemctl status glimmer
sudo systemctl restart glimmer
sudo journalctl -u glimmer -f      # live logs
```

---

## Behind a Reverse Proxy — nginx

The app reads `Host` and `X-Forwarded-Proto` headers automatically to build correct short URLs and set `Secure` cookies. No `base_url` change is needed in `config.toml` when running behind a proxy.

### 1. Install nginx

```bash
sudo apt update
sudo apt install -y nginx
```

### 2. Create a site config

```bash
sudo nano /etc/nginx/sites-available/glimmer
```

Paste the following, replacing `short.example.com` with your domain:

```nginx
server {
    listen 80;
    server_name short.example.com;

    location / {
        proxy_pass         http://127.0.0.1:8888;
        proxy_set_header   Host              $host;
        proxy_set_header   X-Forwarded-Proto $scheme;
        proxy_set_header   X-Real-IP         $remote_addr;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;

        proxy_read_timeout  120s;   # Allow time for large image uploads (up to 50 MB)
        proxy_send_timeout  120s;
    }
}
```

```bash
sudo ln -s /etc/nginx/sites-available/glimmer /etc/nginx/sites-enabled/
sudo nginx -t && sudo systemctl reload nginx
```

At this point the site is reachable over HTTP. Proceed to step 3 to add HTTPS.

### 3. Add HTTPS with Let's Encrypt (certbot)

```bash
sudo apt install -y certbot python3-certbot-nginx
sudo certbot --nginx -d short.example.com
```

Certbot will automatically update the nginx config to add SSL and redirect HTTP → HTTPS. Certificates auto-renew via a systemd timer or cron job that certbot installs.

> **No public domain?** If running on a local network (e.g. Raspberry Pi at home), skip certbot and use a self-signed certificate instead:
> ```bash
> sudo openssl req -x509 -nodes -days 3650 -newkey rsa:2048 \
>   -keyout /etc/ssl/private/glimmer.key \
>   -out /etc/ssl/certs/glimmer.crt \
>   -subj "/CN=glimmer"
> ```
> Then reference them manually in the nginx config (`ssl_certificate`, `ssl_certificate_key`).

### 4. Recommended production nginx config

After certbot runs, your config will look roughly like this. The additions below tighten security headers and enable compression:

```nginx
server {
    listen 80;
    server_name short.example.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    server_name short.example.com;

    # TLS — managed by certbot
    ssl_certificate     /etc/letsencrypt/live/short.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/short.example.com/privkey.pem;
    include             /etc/letsencrypt/options-ssl-nginx.conf;
    ssl_dhparam         /etc/letsencrypt/ssl-dhparams.pem;

    # Compression
    gzip on;
    gzip_types text/css text/html application/javascript;
    gzip_min_length 1024;

    # Security headers
    add_header Strict-Transport-Security "max-age=31536000" always;
    add_header X-Content-Type-Options    "nosniff"          always;
    add_header X-Frame-Options           "DENY"             always;
    add_header Referrer-Policy           "strict-origin"    always;

    location / {
        proxy_pass         http://127.0.0.1:8888;
        proxy_set_header   Host              $host;
        proxy_set_header   X-Forwarded-Proto $scheme;
        proxy_set_header   X-Real-IP         $remote_addr;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;

        proxy_read_timeout  120s;   # Allow time for large image uploads (up to 50 MB)
        proxy_send_timeout  120s;
        proxy_buffering     off;
    }
}
```

```bash
sudo nginx -t && sudo systemctl reload nginx
```

### 5. Update config.toml base_url (optional)

`base_url` is only used as a fallback when no `Host` header is present (e.g. direct `curl` on localhost). When nginx is in front, the `Host` header is always forwarded, so the generated short links will automatically use your domain. If you want the fallback to also be correct:

```toml
[server]
base_url = "https://short.example.com"
```

Then restart the service: `sudo systemctl restart glimmer`

### Verify everything works

```bash
# Confirm redirect (should return 301 to https)
curl -I http://short.example.com/

# Confirm HTTPS proxy is working
curl -I https://short.example.com/

# Check glimmer is running and nginx can reach it
sudo systemctl status glimmer
sudo systemctl status nginx
```

### Cloudflare note

Proxies (nginx's `$proxy_add_x_forwarded_for`, Cloudflare) *append* to `X-Forwarded-For`; they do not strip what the client sent. Glimmer therefore reads the client IP `proxy_hops` entries from the **right** of the header and ignores everything further left. Set `trust_proxy = true` and `proxy_hops = 1` for a single proxy (nginx alone, or Cloudflare straight to the app), or `proxy_hops = 2` for Cloudflare → nginx → Glimmer. Leave `trust_proxy = false` for direct-to-internet deployments so the header is ignored entirely.

With `trust_proxy = false` behind a proxy, every visitor appears as `127.0.0.1`: the per-IP limits (login, paste-token guesses) collapse into one shared bucket that any single client can exhaust for everyone, and the request log is useless. So behind a proxy, always set `trust_proxy = true` with the right `proxy_hops` — and set `host = "127.0.0.1"` in `[server]` so the app cannot be reached around the proxy (where a forged `X-Forwarded-For` would be believed). For Cloudflare → nginx → Glimmer also firewall ports 80/443 to [Cloudflare's IP ranges](https://www.cloudflare.com/ips/), otherwise a client connecting straight to nginx can still forge the second-from-right entry.

#### Enabling HSTS (HTTP Strict-Transport-Security)

HSTS tells browsers to always use HTTPS for this domain. Because Glimmer sits behind Cloudflare, enable HSTS at Cloudflare's edge rather than in the app (the origin connection from Cloudflare may be plain HTTP depending on your SSL mode, so the app is not a reliable place to emit it):

1. **SSL/TLS → Overview**: set SSL mode to **Full (strict)**. HSTS requires the origin to be reachable over HTTPS.
2. **SSL/TLS → Edge Certificates**: enable **Always Use HTTPS**.
3. **SSL/TLS → Edge Certificates → HTTP Strict Transport Security (HSTS)**: start with a short `max-age` (e.g. `300` / 5 minutes) and verify the site still works over HTTPS. Once confirmed, raise `max-age` to `31536000` (1 year). Only enable **Preload** and "Apply to subdomains" if you actually intend those.

> Caveat: once a browser accepts HSTS with a long `max-age` (especially with Preload), it will refuse plain HTTP for that domain until the age expires. This is mildly one-way — fine for a permanently-HTTPS domain like luci.ooo.

Verify: `curl -I https://luci.ooo` should return a `strict-transport-security` header.

---

## URL Routes

| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/` | Public | Visitors: readme page. Signed in: shorten form; `?slug=...` renders a previous result's share card |
| `POST` | `/shorten` | Admin | Create short link; 303-redirects to `/?slug=...` (PRG — no re-submit prompt on refresh) |
| `GET` | `/{slug}` | Public | Redirect to destination |
| `GET` | `/bin/{name}` | Public | View paste |
| `GET` | `/bin/{name}/{token}` | Public | View token-protected paste |
| `GET` | `/uploads/{filename}` | Public | Serve uploaded image inline; non-images forced as `attachment` |
| `GET` | `/uploads/thumb/{filename}` | Public | Serve a 512px (long side) JPEG thumbnail of an uploaded image, generated and cached on first request |
| `GET` | `/admin/login` | Public | Login form |
| `POST` | `/admin/login` | Public | Submit login |
| `POST` | `/admin/logout` | Admin | Logout (CSRF protected) |
| `GET` | `/admin` | Admin | Dashboard: links + tiles |
| `GET` | `/admin/edit/{id}` | Admin | Edit link form |
| `POST` | `/admin/edit/{id}` | Admin | Save link edit (CSRF) |
| `POST` | `/admin/delete/{id}` | Admin | Delete link (CSRF) |
| `GET` | `/admin/qr/{slug}` | Admin | QR code SVG for a short link |
| `GET` | `/admin/bin` | Admin | Pastes list |
| `GET` | `/admin/bin/new` | Admin | New paste form |
| `POST` | `/admin/bin/new` | Admin | Create paste (CSRF) |
| `GET` | `/admin/bin/edit/{id}` | Admin | Edit paste form |
| `POST` | `/admin/bin/edit/{id}` | Admin | Save paste edit (CSRF) |
| `POST` | `/admin/bin/delete/{id}` | Admin | Delete paste (CSRF) |
| `GET` | `/admin/uploads` | Admin | Uploads management list |
| `POST` | `/admin/upload` | Admin | Upload an image — PNG/JPEG/GIF/WebP, up to 50 MB (returns JSON) |
| `POST` | `/admin/upload-file` | Admin | Upload any file — up to 5 MB (returns JSON) |
| `POST` | `/admin/uploads/delete/{filename}` | Admin | Delete an uploaded file (CSRF) |
| `POST` | `/admin/uploads/resize/{filename}` | Admin | Resize a PNG/JPEG in-place (returns JSON) |
| `POST` | `/mcp` | MCP auth | JSON-RPC MCP endpoint, when `[mcp].enabled = true` |
| `POST` | `/api/links` | API key | REST: create a short link (routes exist only when an API key is configured) |
| `GET` | `/api/links` | API key | REST: list the caller's links |
| `GET` `PATCH` `DELETE` | `/api/links/{slug}` | API key | REST: read, change or delete one of the caller's links |
| `GET` | `/static/*` | Public | CSS / static assets |

---

## Database Schema

SQLite, WAL mode, single writer, auto-migrated on startup.

```sql
CREATE TABLE links (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    slug       TEXT NOT NULL UNIQUE,
    url        TEXT NOT NULL,
    created_by TEXT NOT NULL DEFAULT 'anonymous',  -- 'admin' or 'anonymous'
    clicks     INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE pastes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL UNIQUE,   -- URL slug, e.g. "my-script"
    title      TEXT NOT NULL DEFAULT '',
    content    TEXT NOT NULL DEFAULT '',
    format     TEXT NOT NULL DEFAULT 'markdown',  -- 'markdown' | 'text'
    token      TEXT,                   -- NULL = public; non-null = token required
    hidden     INTEGER NOT NULL DEFAULT 0,        -- 1 = return 404 instead of token prompt
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE uploads (
    filename      TEXT PRIMARY KEY,    -- on-disk name, e.g. "abc123…def.pdf"
    original_name TEXT NOT NULL DEFAULT '',  -- sanitised original from the upload form
    created_at    TEXT NOT NULL DEFAULT (datetime('now'))
);
```

To reset the database (e.g. during development):

```bash
rm -f data/urls.db
# Restart the server — it will recreate the DB automatically
```

---

## Configuration Reference

```toml
[server]
port          = 8888          # TCP port to listen on
base_url      = "http://localhost:8888"  # Fallback base URL (overridden by Host header)
read_timeout  = "5s"          # HTTP read timeout (uploads extend their own deadline to 120s)
write_timeout = "10s"         # HTTP write timeout (uploads extend their own deadline to 120s)

[admin]
username      = "admin"       # Admin login username
password_hash = "$2a$10$..."  # bcrypt hash — generate with: ./glimmer --hash-password
session_hours = 24            # How long admin sessions last

[mcp]
enabled = false                # Enable the MCP endpoint at POST /mcp
api_key = ""                   # Recommended: a long random bearer token for MCP clients

[database]
path = "./data/urls.db"       # Path to SQLite file (directory auto-created)

[slugs]
length = 3                    # Length of auto-generated slugs (recommended: 3–6)

[upload]
dir          = "./data/uploads"  # Directory for uploaded images & files (auto-created)
max_size_mb  = 50                # Max image upload size in MB; file uploads are hard-capped at 5 MB
```

---

## Security Notes

- **Change the default password.** The default hash in `config.toml` is for the password `admin`. Run `./glimmer --hash-password` immediately.
- **CSRF protection** uses the double-submit cookie pattern. Every admin POST requires a `csrf_token` form field matching the `csrf` cookie value, compared with constant-time equality. On top of that, `crossOriginGuard` (Go's `http.CrossOriginProtection`) rejects any non-GET browser request whose `Sec-Fetch-Site`/`Origin` is not this site — this also covers sibling subdomains, which are same-site and could otherwise plant their own `csrf` cookie. Non-browser clients (curl, MCP, `/api/links`) send neither header and are unaffected.
- **Sessions** are stored in memory. They are lost when the server restarts (acceptable for single-user use). Session IDs are 32 bytes of `crypto/rand`.
- **Paste tokens** are 12-character random strings. Token comparison uses `crypto/subtle.ConstantTimeCompare` to prevent timing attacks.
- **No public shortening.** `POST /shorten` sits behind the admin session; the per-IP rate limits that remain cover login attempts and paste-token guesses.

---

## Development Tips

### Rebuild and restart quickly (Windows)

```bash
export PATH="/c/Program Files/Go/bin:$PATH"
pkill -f glimmer.exe; sleep 1
go build -o glimmer.exe ./ && ./glimmer.exe &
```

### Check logs

```bash
# If started with output redirected:
tail -f /tmp/glimmer.log
```

### Useful one-liners

```bash
# Hash a new password
go run . --hash-password "mynewpassword"

# Check what's listening on 8888 (Windows PowerShell)
Get-NetTCPConnection -LocalPort 8888 | Select-Object OwningProcess

# Kill whatever is on port 8888 (Windows PowerShell)
Get-NetTCPConnection -LocalPort 8888 | ForEach-Object { Stop-Process -Id $_.OwningProcess -Force }
```

---

## Possible Future Improvements

- [ ] Configurable trusted-proxy IP list (for safer `X-Forwarded-For` handling)
- [ ] Optional expiry date per link
- [ ] Bulk delete / bulk import via CSV
- [ ] Syntax highlighting for code pastes
- [ ] Animated GIF resize support
- [ ] WebP encode support for resize (requires an external library)
- [ ] Upload storage quota display in the uploads tab
