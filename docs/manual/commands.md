# Commands reference

Every aim subcommand, its flags, side effects, and the envelope it
returns. This is the canonical CLI reference — the README points here.

## Use this page when

- Looking up a flag.
- Confirming which commands are write-effecting vs read-only.
- Picking the right verb (`list` vs `query` vs `show`).

## Global flags

aim inherits kit's persistent flags. Most are hidden under `--help-all`.

| Flag | Purpose |
|------|---------|
| `--format <table\|json\|yaml>` | Output format. Default: `table` on TTY, `json` otherwise |
| `--no-color` | Disable ANSI color |
| `--no-hints` | Suppress next-step hint output |
| `--quiet` | Suppress non-essential output |
| `-V` / `--verbose` | Increase log verbosity (repeatable) |
| `--api-version <X.Y>` | Negotiate schema version (rejects unsupported) |
| `--overlay <path\|url\|off>` | Merge a [local model overlay](local-models.md) over the catalog (env: `AIM_OVERLAY`). Default: `<config-home>/hop/aim/overlay.json` when it exists |
| `--dry-run` | Preview side effects without applying (where supported) |

`--overlay` applies to `list`, `show`, `providers`, `query`, `overlay show`
and `status`. A missing explicit overlay file is an `AIM_OVERLAY_NOT_FOUND`
error (exit 3); an invalid overlay only adds a warning and the catalog
is used unchanged.

Run `aim --help` for the visible set, `aim --help-all` for everything.

**Agents**: use `aim spec --format json` for the capability schema —
`--help` is for humans. The two surfaces never disagree, but only
`aim spec` is contract-stable. See [agent.md](agent.md).

## Reads

### List models — `aim list`

```sh
aim list                                      # all models, table
aim list --provider openai                    # flag-built filter
aim list --tool-call --reasoning --format json
```

Read-only, idempotent. Returns the standard envelope with provenance.

> [!NOTE]
> **Positional arg is deprecated.** `aim list <expr>` still works but
> emits a deprecation warning in `envelope.warnings[]`. Use
> `aim query <expr>` for DSL syntax or the equivalent flag
> (e.g. `--family`) for flag filters.

| Flag | Type | Notes |
|------|------|-------|
| `--input` | string slice | input modalities |
| `--output` | string slice | output modalities |
| `--provider` | string | provider ID |
| `--family` | string | model family |
| `--tool-call` | bool | require tool-call support |
| `--reasoning` | bool | require reasoning support |
| `--open-weights` | bool | require open weights |
| `--format` | string | `table`, `json`, `yaml` |

### Show one model — `aim show <provider> <model>`

```sh
aim show openai gpt-4o
aim show --provider openai --model gpt-4o
aim show anthropic claude-3-5-sonnet --format json
```

Read-only, idempotent. Accepts positional args or the `--provider`/
`--model` aliases. When both forms are supplied the positional values
win and a warning surfaces.

| Flag | Type | Notes |
|------|------|-------|
| `--provider` | string | provider ID (alias for first positional) |
| `--model` | string | model ID (alias for second positional) |
| `--format` | string | `table`, `json`, `yaml` |

### List providers — `aim providers`

```sh
aim providers
aim providers --format yaml
```

Read-only, idempotent. Returns provider ID, name, model count.

### Run a query — `aim query <expr>`

```sh
aim query 'in:image tool_call:true'
aim query 'provider:openai "gpt"'
aim query --explain 'provider:openai tool_call:true' --format json
```

Read-only, idempotent. Full grammar in [query-syntax.md](query-syntax.md).

`--explain` parses the expression and emits the parsed AST without
running the query — no cache read, no network call. Useful for
agents that want to validate DSL shape before executing. Invalid
expressions still flow through the `INVALID_QUERY` envelope.

### Check the local overlay — `aim overlay show`

```sh
aim overlay show
aim overlay show --overlay ./local-models.json --format json
```

Read-only, idempotent. Resolves the overlay (`--overlay`, then
`AIM_OVERLAY`, then the default file), reads it (a URL is fetched),
validates it and lists the providers and models it adds. Unlike the
read commands it fails on an invalid overlay (`AIM_OVERLAY_INVALID`,
exit 2) and on a missing explicit file (`AIM_OVERLAY_NOT_FOUND`, exit
3); with the default file absent it reports `loaded: false` and exits 0.
Guide: [local-models.md](local-models.md).

## Writes

### Refresh the cache — `aim refresh`

```sh
aim refresh             # skip if within TTL
aim refresh --force     # bypass TTL; always re-fetch
aim refresh --dry-run   # report what would happen; no fetch, no writes
```

Write-local (XDG cache dir only), idempotent.

`--dry-run` returns a `RefreshPreview` payload describing the intended
action — `status` (`would_refresh` or `would_skip`), `reason`,
`would_fetch_url`, `would_write_paths`, current ETag, last fetch, and
TTL remaining. The dry-run path makes zero network calls and never
writes; it exits 0 regardless of cache state. Combine with `--force`
to preview a forced re-fetch.

## Introspection

### Capability manifest — `aim spec`

```sh
aim spec --format json
aim spec --version       # just {"schema_version":"1.0"}
```

Read-only, idempotent. The clispec/v1 manifest agents use to discover
the full CLI surface. See [agent.md](agent.md) for the full agent
workflow.

### Runtime state — `aim status`

```sh
aim status --format json
aim status --show-sensitive    # include redacted env values
```

Read-only, idempotent. Returns kit-shipped sections (`profile`, `env`,
`workspace`, `auth`, `effective-config`, `kit-annotations`) and
aim-shipped sections (`cache`, `source`, `source-breaker`, `overlay`,
`identity`, `paths`, `environment`).

Honors the env-key allowlist documented in [12-factor conformance](../12-factor-conformance.md).

## Side effects + idempotency

| Command | Side effect | Idempotent |
|---------|-------------|-----------|
| `aim spec` | none | yes |
| `aim status` | none | yes |
| `aim list` | read | yes |
| `aim show` | read | yes |
| `aim providers` | read | yes |
| `aim query` | read | yes |
| `aim overlay show` | read | yes |
| `aim refresh` | write (cache dir) | yes |

aim never writes outside its XDG cache directory; it only reads the
overlay file. Per-leaf annotations
are exposed in `aim spec --format json`.

## Error envelope

Every error returns a structured payload on stderr:

```json
{
  "code": "NOT_FOUND",
  "message": "provider not found: nope",
  "suggested_fix": "run `aim providers` to list valid provider IDs",
  "alternatives": ["aim providers", "aim list", "aim refresh"],
  "exit_code": 3
}
```

Stable code catalog: see [agent.md](agent.md#error-envelope). Source
of truth: [`internal/errs/errs.go`](../../go/internal/errs/errs.go).

The process exits with the envelope's `exit_code`:

| Exit | Class | aim codes |
|------|-------|-----------|
| 0 | success | — |
| 1 | general | `AIM_CACHE_CORRUPT`, unclassified errors |
| 2 | usage | `INVALID_QUERY`, `AIM_INVALID_FLAG`, `AIM_OVERLAY_INVALID` |
| 3 | not-found | `NOT_FOUND`, `AIM_OVERLAY_NOT_FOUND` |
| 4 | conflict | `AIM_CACHE_LOCKED` |
| 6 | transient (retry) | `AIM_NETWORK`, `AIM_SOURCE_UNAVAILABLE` |

## Related

- [Get started](getting-started.md) — first-run walkthrough.
- [Query syntax](query-syntax.md) — DSL grammar.
- [Add local models](local-models.md) — the overlay file.
- [Drive aim from an agent](agent.md) — schema pinning, error codes.
- [Embed aim as a library](library.md) — programmatic API.
- [Configuration](configuration.md) — env vars and flag overrides.
- [Troubleshooting](troubleshooting.md) — recovery for common failures.
