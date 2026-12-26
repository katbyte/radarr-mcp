# Configuring and running

The short version is in the [README](../README.md#settings). This page has every setting and the detail of running it as a service.

## Configuration

Every setting is a flag, an environment variable or a line in the settings file. A flag beats the environment, and the environment the file.

| Variable | Flag | Description |
|---|---|---|
| `RADARR_SERVER` | `--server`, `-s` | Radarr's URL, e.g. `https://nas:9898`, with its URL base if it has one |
| `RADARR_TOKEN` | `--token`, `-t` | API key (Radarr: Settings → General → Security → API Key) |
| `RADARR_ALLOW_HTTP` | `--allow-http` | allow a Radarr over plain `http://` that is not on this machine |
| `RADARR_ALLOW_HTTP_FOR` | `--allow-http-for` | allow plain `http://` for these addresses alone, as `http://nas:7878` or `nas:7878`, and refuse it for any other; not with `--allow-http`, which already allows every one |
| `RADARR_ENABLE_WRITE` | `--enable-write` | register the tools that change something; without it every tool only reads |
| `RADARR_ENABLE_DELETE` | `--enable-delete` | register the 14 tools that delete: `movie_delete`, `moviefile_delete` and the `_delete` of each thing Radarr is set up with; needs `--enable-write` |
| `RADARR_ASK` | `--ask` | ask the person at the client before each call of a tool that writes, or deletes with `--enable-delete`; it loads nothing the other flags leave out, so it needs `--enable-write`. A client that cannot ask is refused those tools, and over HTTP so is one older than the 2026-07-28 protocol |
| `RADARR_TOOLSETS` | `--toolsets` | groups of tools to register, default `core`: `all`, `core`, `curation`, `acquire`, `organise`, `setup`, `admin`, or a resource family like `movie` (`core` is always included) |
| `RADARR_ALLOW_TOOLS` | `--allow-tools` | register these tools as well as the toolsets asked for, or only these when no toolset is (names, `movie_*` globs, or `essential`) |
| `RADARR_DENY_TOOLS` | `--deny-tools` | never register these tools, whatever asked for them (names or globs such as `*_delete`) |
| `RADARR_LOG` | `--log` | how much to log: `warn` by default, `info` adds a line for every call of a tool that writes or deletes, then `debug` and `trace`; `error` for less |
| `RADARR_LISTEN` | `--listen` | serve MCP over HTTP on this address (e.g. `:8080`) instead of stdio |
| `RADARR_AUTH_TOKEN` | `--auth-token` | bearer token required on the HTTP endpoint (required with `--listen`) |
| `RADARR_ALLOW_NO_AUTH` | `--allow-no-auth` | serve HTTP with no bearer token at all: anyone who can reach the port can use every tool |
| `RADARR_CONFIG` | `--config` | read settings from this file, in place of `~/.radarr-mcp` |

A plain `http://` address is refused, since the API key would cross the network where anything on the way can read it. One on this machine is fine. For a Radarr reached no other way, `--allow-http-for` (`RADARR_ALLOW_HTTP_FOR=nas:7878`) allows that one alone, and `--allow-http` (`RADARR_ALLOW_HTTP=true`) any.

Paths are always as Radarr sees them. When Radarr runs in a container, a root folder is the path inside that container (`/movies`), not the one on the host.

### Settings file

A `.radarr-mcp` file in your home directory holds settings. Each line is `NAME=value`, named as the environment names it, with or without `RADARR_`, or as the flag is:

```env
SERVER=https://nas:9898
TOKEN=0123456789abcdef0123456789abcdef
```

`--config` (`RADARR_CONFIG`) names another file to read in its place. No file in the current directory is read.

A name in the file that is no setting stops the start, and says which.

## Checking the connection

Quick connectivity check:

```bash
radarr-mcp info
```

## Register with Claude Code

`.mcp.json`:

```json
{
  "mcpServers": {
    "radarr": {
      "command": "radarr-mcp",
      "args": ["serve"],
      "env": {
        "RADARR_SERVER": "https://nas:9898",
        "RADARR_TOKEN": "...",
        "RADARR_TOOLSETS": "curation",
        "RADARR_ENABLE_WRITE": "true"
      }
    }
  }
}
```

Or from the shell:

```bash
claude mcp add radarr -e RADARR_SERVER=https://nas:9898 -e RADARR_TOKEN=... -- radarr-mcp serve
```

## Run as a service (HTTP transport)

`serve --listen :8080` serves the MCP Streamable HTTP transport at `/mcp` (plus `GET /healthz`) instead of stdio. `RADARR_AUTH_TOKEN` is required: clients must send `Authorization: Bearer <token>`, and the server refuses to start without one unless `RADARR_ALLOW_NO_AUTH=true` says that anyone who can reach the port may use every tool. Register it from any machine:

```bash
claude mcp add --transport http radarr http://nas:8080/mcp \
  --header "Authorization: Bearer $RADARR_AUTH_TOKEN"
```

## Docker

Releases publish a multi-arch (amd64, arm64) image to `ghcr.io/katbyte/radarr-mcp`, tagged `vX.Y.Z`, `vX.Y` and `latest`. `docker-compose.yml` is the default always-on deployment: it runs that image and reads secrets from a gitignored `.env` (copy `.env.example`). Adjust `RADARR_SERVER` and `TZ` in the compose file, then:

```bash
cp .env.example .env      # fill in RADARR_TOKEN and RADARR_AUTH_TOKEN
docker compose up -d
```

`make docker` builds the same image from source, tagged `radarr-mcp`, with version info from git. The image is alpine-based (so `docker exec -it radarr-mcp sh` works), runs as a non-root user and has a healthcheck against `/healthz`. The binary is the entrypoint, so `docker run --rm ghcr.io/katbyte/radarr-mcp info` works as a connectivity check with the `RADARR_*` variables passed via `-e`.

Tested against Radarr 6.4; the live suites run the `lscr.io/linuxserver/radarr` image of that version.
