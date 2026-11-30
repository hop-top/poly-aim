# Configuration reference

aim has no settings file: there is no `aim.yaml`. State lives in the XDG
cache (managed by aim), environment variables and flags (honored at
runtime), and one optional user-owned file, the
[local model overlay](local-models.md), read from the XDG config dir.

## Use this page when

- Inspecting the resolved configuration on a machine.
- Overriding the cache location via XDG.
- Suppressing color, hints, or sensitive values in output.

## Inspect resolved state

```sh
aim status --format json
```

The single source of truth — it reports the active cache dir, TTL,
source URL, environment, and identity.

## Environment variables

| Variable | Effect |
|----------|--------|
| `XDG_CACHE_HOME` | Override cache root (default: platform-specific) |
| `XDG_CONFIG_HOME` | Override config root; the default overlay file is `$XDG_CONFIG_HOME/hop/aim/overlay.json` |
| `AIM_OVERLAY` | Overlay file path or URL, or `off`; overridden by `--overlay` |
| `XDG_DATA_HOME` | Override data root (currently unused by aim) |
| `NO_COLOR` | Disable ANSI color output |
| `AIM_*` | Other names reserved for future aim-owned flags |

Sensitive name patterns are redacted from `aim status` output:
`TOKEN`, `SECRET`, `KEY`, `PASSWORD` (case-insensitive substring).
Use `--show-sensitive` to override.

## CLI flags

Configuration that would normally live in a config file is expressed
as flags at invocation time.

| Flag | Purpose |
|------|---------|
| `--format <table\|json\|yaml>` | Output format |
| `-V` / `--verbose` | Log verbosity (repeatable) |
| `--no-color` | Disable color |
| `--no-hints` | Suppress next-step hints |
| `--overlay <path\|url\|off>` | Local model overlay (env: `AIM_OVERLAY`) |
| `--api-version <X.Y>` | Negotiate schema version |
| `--dry-run` | Preview side effects (refresh only) |

## Local model overlay

`aim status` reports the resolved overlay path, where it came from
(`flag`, `env`, `default`) and its state:

```sh
aim status --format json | jq '.sections[] | select(.title == "overlay")'
```

| State | Meaning |
|-------|---------|
| `loaded` | file read and merged |
| `absent` | default file not there (not an error) |
| `invalid` | file present but unusable; section carries `error_code` and `fix` |
| `off` | disabled with `--overlay off` / `AIM_OVERLAY=off` |
| `remote` | a URL; `aim status` never touches the network, so it is not fetched |

Resolution order, file format and merge rules: [local-models.md](local-models.md).

## Cache TTL

Default TTL is 24 hours. To check active TTL and remaining time:

```sh
aim status --format json | jq '.sections[] | select(.title == "cache")'
```

The cache library accepts custom TTL when used programmatically — see
[library.md](library.md). The CLI uses the default.

## Precedence

Overlay location: `--overlay`, then `AIM_OVERLAY`, then the default
file. Everything else is set by CLI flags only; there is no
file-based config and no environment hierarchy beyond the XDG path
overrides above. State is whatever the cache, source URL and overlay
report.

## For agents

`aim spec --format json` returns the full capability manifest
including which flags each command supports and their valid values.
See [agent.md](agent.md) for the agent-driving workflow.

## Related

- [Get started](getting-started.md) — initial cache refresh.
- [Library reference](library.md) — programmatic cache options.
- [Troubleshooting](troubleshooting.md) — when state is wrong.
