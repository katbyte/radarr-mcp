# radarr-mcp - a Radarr MCP server, CLI and Go SDK

[![GitHub release](https://img.shields.io/github/v/release/katbyte/radarr-mcp?color=blueviolet)](https://github.com/katbyte/radarr-mcp/releases/latest)
[![Go Version](https://img.shields.io/github/go-mod/go-version/katbyte/radarr-mcp?color=00ADD8)](https://github.com/katbyte/radarr-mcp/blob/main/go.mod)
![build](https://github.com/katbyte/radarr-mcp/actions/workflows/build.yaml/badge.svg)
![tests](https://github.com/katbyte/radarr-mcp/actions/workflows/pr-acceptance.yaml/badge.svg)
![lint](https://github.com/katbyte/radarr-mcp/actions/workflows/pr-golangci-lint.yaml/badge.svg)
[![coverage](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/katbyte/radarr-mcp/badges/coverage.json)](https://github.com/katbyte/radarr-mcp/actions/workflows/coverage.yaml)

Lets a model look after a [Radarr](https://radarr.video) film library from any [MCP](https://modelcontextprotocol.io) client: find what is wrong with it, and fix it.

**Detection is code, correction is judgment.** The server runs 21 audits, each a cheap, exact sweep of the whole library for one kind of problem. The model only has to think about what they turn up.

## Install

Take a binary from [the releases](https://github.com/katbyte/radarr-mcp/releases), run the image `ghcr.io/katbyte/radarr-mcp`, or `go install github.com/katbyte/radarr-mcp@latest`. It is tested against Radarr 6.4.

Every release from the next one on is signed with cosign and carries a record of how it was built. To check a download, or the image:

```bash
gh attestation verify radarr-mcp_*_linux_amd64.tar.gz --repo katbyte/radarr-mcp
gh attestation verify oci://ghcr.io/katbyte/radarr-mcp:latest --repo katbyte/radarr-mcp
```

## Quick start

Radarr's API key is under Settings, General, Security.

```bash
printf 'SERVER=https://nas:9898\nTOKEN=<your Radarr API key>\n' > ~/.radarr-mcp
radarr-mcp info
```

Register it with Claude Code, then ask it to run `audit_all`. It only reads unless `--enable-write` is given, which fixing needs, and `--ask` beside it asks you before each change.

```bash
claude mcp add radarr -e RADARR_TOOLSETS=curation -e RADARR_ENABLE_WRITE=true -- radarr-mcp serve
```

## What is here

| | |
|---|---|
| `sdk/radarr` | a typed client with a method for every one of Radarr's 231 operations, generated from Radarr's own description of its API |
| `tools` | the MCP tools, and which of them a session gets |
| `radarr-mcp serve` | the MCP server, over stdio or HTTP |
| `radarr-mcp tools` | lists the tools the flags would load, with no server |
| `radarr-mcp info` | checks the address and key, and lists the root folders with their free space |

## Toolsets

There are 140 tools: everything Radarr's own web interface can do. A session loads `core` unless `--toolsets` names others, or `all`. It only reads until `--enable-write` is given, and deletes nothing until `--enable-delete` is given as well. A delete, a restart or a restore only says what it would do until called again with `confirm`, and no tool shows a password or key it was given. [Toolsets](docs/toolsets.md) has what each set costs a client, and [Tools](docs/tools.md) lists every tool.

| toolset | what it covers | tools |
|---|---|---|
| `core` | finding and reading films; always loaded | 6 |
| `organise` | tags, root folders and quality profiles | 15 |
| `acquire` | searching, grabbing and following downloads | 19 |
| `admin` | health, logs, backups and tasks | 23 |
| `curation` | the audits and everything that fixes what they find | 49 |
| `setup` | indexers, download clients, lists, notifications and settings | 58 |

The counts include `core`, and the tools that write and delete.

## Audits

Each audit only reports, and each finding names the tool that fixes it. [Audits](docs/audits.md) has every audit with its fix and its rules, and [Curation](docs/curation.md) walks through a whole session.

| audits | what they catch |
|---|---|
| `audit_all` | every audit at once, with a count for each: where to start |
| `audit_runtime`, `audit_size`, `audit_resolution_mismatch`, `audit_dynamic_range`, `audit_quality` | a file that is not what it claims to be, or not good enough |
| `audit_language`, `audit_subtitles` | audio or subtitles in the wrong languages |
| `audit_missing_files`, `audit_unmonitored`, `audit_cutoff_unmet`, `audit_profile_mismatch` | a film Radarr is not getting, or not upgrading |
| `audit_year_mismatch`, `audit_naming`, `audit_missing_folders`, `audit_unmapped_folders`, `audit_untracked_files`, `audit_disk_space` | folders and files on disk out of step with Radarr, and root folders low on space |
| `audit_missing_metadata`, `audit_removed`, `audit_collection_gaps` | gaps in what TMDB says of a film, and in a collection |
| `audit_queue` | downloads that will not finish on their own |

## Settings

| flag | environment | what it is |
|---|---|---|
| `--server` | `RADARR_SERVER` | Radarr's address, such as `https://nas:9898` |
| `--token` | `RADARR_TOKEN` | Radarr's API key |
| `--allow-http` | `RADARR_ALLOW_HTTP` | allow a Radarr over plain http, which sends the key where anyone on the way can read it |
| `--allow-http-for` | `RADARR_ALLOW_HTTP_FOR` | allow plain http for these addresses alone, as `nas:7878`; not with `--allow-http` |
| `--enable-write` | `RADARR_ENABLE_WRITE` | load the tools that change something |
| `--enable-delete` | `RADARR_ENABLE_DELETE` | load the tools that delete too; needs `--enable-write` |
| `--ask` | `RADARR_ASK` | ask you before each call of a tool the two above load; needs `--enable-write` |
| `--toolsets` | `RADARR_TOOLSETS` | which groups of tools to load; `core` by default, `all` for every one |
| `--allow-tools`, `--deny-tools` | `RADARR_ALLOW_TOOLS`, `RADARR_DENY_TOOLS` | add or take away tools by name |
| `--listen` | `RADARR_LISTEN` | serve over HTTP on this address, in place of stdio |
| `--auth-token` | `RADARR_AUTH_TOKEN` | the token an HTTP client must send |
| `--allow-no-auth` | `RADARR_ALLOW_NO_AUTH` | serve over HTTP with no token |
| `--config` | `RADARR_CONFIG` | read settings from this file, in place of `~/.radarr-mcp` |
| `--log` | `RADARR_LOG` | how much to log: `warn` (default), `info`, `debug` or `trace` |

The server and key can go in `~/.radarr-mcp` as `SERVER=...` and `TOKEN=...` lines, or in the file `--config` names. [Running it](docs/running.md) covers `.mcp.json`, HTTP, Docker and paths in a container.

## Use it from Go

```go
c, err := radarr.New("https://nas:9898", os.Getenv("RADARR_TOKEN"))
if err != nil {
	return err
}

films, err := c.GetMovie(ctx)
```

[The Go client](docs/go-client.md) covers paging, commands, errors and how it is generated.

## How this is built

- I set the design, the scope and the rules, and decide what stays.
- The client is generated with [pandorest](https://github.com/katbyte/pandorest) from Radarr's own OpenAPI document. Where Radarr answers otherwise, [api-defs](api-defs/README.md) says so.
- The SDK and the tools are each tested against a real Radarr in Docker, started clean for every run, with a fake indexer and a download client, so grabs really download and import. Every tool must answer in that run or it fails.
- Every operation of Radarr's API is called by a tool, or listed with the reason none calls it.
- CI runs build, unit tests, the live tests, golangci-lint, CodeQL, govulncheck, a Trivy scan of the binary, zizmor, actionlint, yamllint, shellcheck, typos, markdownlint, and a check of the vendored dependencies.

## More

- [Running it](docs/running.md), [Toolsets](docs/toolsets.md), [Tools](docs/tools.md), [Audits](docs/audits.md), [Curation](docs/curation.md), [The Go client](docs/go-client.md)
- [Development](docs/development.md): the checks, and the live tests against a real Radarr
- [What is planned](docs/ROADMAP.md), and [what Radarr's API description gets wrong](api-defs/README.md)
- [Contributing](CONTRIBUTING.md) and [the changelog](CHANGELOG.md)
