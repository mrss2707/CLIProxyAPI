# SUPERMEO Deployment Notes

This checkout runs unmodified upstream CLIProxyAPI in local Docker. There are no custom source changes.

## Branches

- `main`: mirrors `origin/main`, which tracks upstream `router-for-me/CLIProxyAPI`. Do not commit local work here.
- `develop`: `main` plus the local deployment files listed below.

## Local Files

| File | In git | Purpose |
|---|---|---|
| `PROJECT.md` | Trackable | This document |
| `Dockerfile.supermeo` | Trackable | Upstream `Dockerfile` with a narrower source copy and `TZ=Asia/Ho_Chi_Minh` |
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

## Update From Upstream

Sync the fork on GitHub first, then:

```bash
git fetch origin
git fetch . origin/main:main
git checkout develop
git merge main
```

Rebuild with the deploy command. If upstream changed `Dockerfile`, apply the same change to `Dockerfile.supermeo`.
