# SUPERMEO Deployment Notes

This checkout runs upstream CLIProxyAPI in local Docker, plus one self-contained extension: the Access Portal.

## Branches

- `main`: mirrors `origin/main`, which tracks upstream `router-for-me/CLIProxyAPI`. Do not commit local work here.
- `develop`: `main` plus the local deployment files listed below.
- `feature/001-access-portal`: `develop` plus the Access Portal, until it is merged.

## Local Files

| File | In git | Purpose |
|---|---|---|
| `PROJECT.md` | Trackable | This document |
| `Dockerfile.supermeo` | Trackable | Upstream `Dockerfile` plus the portal frontend build, a narrower source copy and `TZ=Asia/Ho_Chi_Minh` |
| `docker-compose.portal.yml` | Trackable | Compose overlay that adds the portal and its PostgreSQL |
| `docker-compose.override.yml` | Ignored | Builds `cli-proxy-api:local` from `Dockerfile.supermeo` and publishes only port `8317` |
| `config.yaml` | Ignored | Runtime config; contains secrets |
| `auths/` | Ignored | Credentials; contains secrets |

## Runtime Configuration

`config.yaml` holds the tuned non-secret settings (session affinity, cooldown, retry and Codex buffering). Settings not listed there use the built-in defaults. API keys, the management secret, the server ID and credentials are specific to this server and must never be committed.

## Deploy

```bash
VERSION=<tag> COMMIT=$(git rev-parse --short HEAD) BUILD_DATE=$(date -u +%FT%TZ) docker compose up -d --build
curl http://127.0.0.1:8317/healthz
```

- Management UI: `http://<LAN or Tailscale IP>:8317/management.html`. The public domain returns 404 for the management page and API.
- Only port `8317` is published. For Codex OAuth, the browser ends on an unreachable `http://localhost:1455/...` page; paste that full URL into the management UI to finish signing in.

## Access Portal

Accounts, `sk-sm-` API tokens, quotas and usage reports at `/access`. It is off unless `ACCESS_PORTAL_DSN` is set. API keys in `config.yaml` keep working either way.

| Path | Purpose |
|---|---|
| `extensions/accessportal/` | Backend; registers through the SDK access, usage and server-option hooks |
| `web/access/` | React frontend; `npm run build` writes to `extensions/accessportal/webui/dist` (not in git) |
| `cmd/server/main.go` | The only upstream file changed: one import and two `accessportal.Bootstrap` calls |

Run it with the overlay after setting these in `.env`:

```bash
ACCESS_PORTAL_DB_PASSWORD=<URL-safe random value, for example hex>
ACCESS_PORTAL_ADMIN_USERNAME=<name>
ACCESS_PORTAL_ADMIN_EMAIL=<email>
ACCESS_PORTAL_ADMIN_PASSWORD=<8-72 bytes>
ACCESS_PORTAL_BASE_URL=https://<public host>

docker compose -f docker-compose.yml -f docker-compose.override.yml -f docker-compose.portal.yml up -d --build
```

Behavior to know:

- Only the environment variables create the first admin. They are required until it exists and can be removed afterwards. Public registration always creates members.
- New databases start with invite-only registration and a daily quota of 5,000,000 tokens per user. Cached input counts toward quotas. Admins can change both in the portal.
- A model limit set on a user applies to all of that user's tokens. Limited users cannot use the Responses WebSocket, because it selects the model after authentication; plain HTTP works.
- Invalid portal settings stop the server from starting. If the database is down at startup, portal tokens get 503 until a restart while `config.yaml` keys keep working.
- Quotas are checked before each request, so parallel requests can slightly exceed them. Per-minute limits are kept in memory.
- `ACCESS_PORTAL_TRUSTED_PROXIES` defaults to Docker's bridge range. Anyone who can reach the container port directly can therefore spoof their IP, so do not rely on token IP allowlists for LAN clients.
- Usage and accounts live in the `portal-db` volume. Back it up with `docker compose exec portal-db pg_dump -U portal portal`.

Test with `go test ./extensions/...`. Set `ACCESS_PORTAL_TEST_DSN` to include the PostgreSQL tests.

## Update From Upstream

Sync the fork on GitHub first, then:

```bash
git fetch origin
git fetch . origin/main:main
git checkout develop
git merge main
```

Rebuild with the deploy command. If upstream changed `Dockerfile`, apply the same change to `Dockerfile.supermeo`. If `cmd/server/main.go` conflicts, keep upstream's version and add the `accessportal.Bootstrap` call before each call that starts the service. After a major version change, update the module path in the extension's imports.
