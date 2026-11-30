# Add local models

List the models you run yourself (Ollama, llama.cpp, mlx, vLLM, any
OpenAI-compatible server) in one file and aim shows them next to the
models.dev catalog: `aim list`, `aim show`, `aim query`, `aim providers`
and `aim status` all see them.

## Use this page when

- A local server is missing from `aim list`.
- A selector or router needs `local:true tool_call:true` style queries
  over both hosted and local models.
- You keep a private model list that models.dev does not carry.

## Result

After this guide:

- `aim list --provider <your-id>` lists your local models.
- `aim overlay show` reports the file that was read and what it added.
- `_meta.overlay` in every JSON response names the entries that came
  from your file.

## Quick version

```sh
mkdir -p "${XDG_CONFIG_HOME:-$HOME/.config}/hop/aim"
$EDITOR "${XDG_CONFIG_HOME:-$HOME/.config}/hop/aim/overlay.json"   # see below
aim overlay show
aim list --provider local-ollama
```

## Steps

### 1. Write the overlay file

The overlay uses the models.dev `api.json` shape: an object keyed by
provider id, each provider holding a `models` object keyed by model id.

```json
{
  "local-ollama": {
    "name": "Local Ollama",
    "api": "http://127.0.0.1:11434/v1",
    "npm": "@ai-sdk/openai-compatible",
    "models": {
      "qwen3:8b": {
        "name": "Qwen3 8B",
        "tool_call": true,
        "reasoning": true,
        "open_weights": true,
        "modalities": { "input": ["text"], "output": ["text"] },
        "limit": { "context": 32768, "output": 8192 },
        "cost": { "input": 0, "output": 0 }
      }
    }
  },
  "local-llamacpp": {
    "name": "llama.cpp server",
    "api": "http://127.0.0.1:8080/v1",
    "npm": "@ai-sdk/openai-compatible",
    "models": {
      "gemma-3-12b-it-q4": {
        "name": "Gemma 3 12B (q4)",
        "modalities": { "input": ["text", "image"], "output": ["text"] },
        "limit": { "context": 16384 }
      }
    }
  },
  "local-mlx": {
    "name": "mlx-lm server",
    "api": "http://127.0.0.1:12000/v1",
    "npm": "@ai-sdk/openai-compatible",
    "models": {
      "mlx-community/Qwen3-4B-4bit": {
        "name": "Qwen3 4B (mlx 4-bit)",
        "tool_call": true,
        "modalities": { "input": ["text"], "output": ["text"] }
      }
    }
  }
}
```

Rules:

- Only the shape matters. Fields aim does not know (a server `status`,
  a `quantization`, a launch label) are ignored, so you can annotate
  entries for your own tooling.
- `id` is optional: it defaults to the map key. If you give one it must
  equal the key. `name` defaults to the id.
- `modalities`, `tool_call`, `limit` and the rest are yours to declare;
  aim does not probe the server. Omit what you do not know.
- `cost: {}` or zeros mean free; omit `cost` for "unknown".

### 2. Say where the file lives

aim resolves the overlay in this order and uses the first that applies:

| Order | Source | Example |
|-------|--------|---------|
| 1 | `--overlay <path\|url>` | `aim list --overlay ./local-models.json` |
| 2 | `AIM_OVERLAY` | `export AIM_OVERLAY=./local-models.json` |
| 3 | default file | `<config-home>/hop/aim/overlay.json` |

`<config-home>` is `$XDG_CONFIG_HOME`, else `~/.config` on Linux,
`~/Library/Application Support` on macOS, `%APPDATA%` on Windows (see
[spec/xdg.md](../../spec/xdg.md)). Use `--overlay off` (or
`AIM_OVERLAY=off`) to skip the overlay for one run.

A URL (`http://` or `https://`) works too; it is fetched on every run
and not cached.

### 3. Check it

```sh
aim overlay show
```

```text
overlay: loaded
  Path:      /home/you/.config/hop/aim/overlay.json
  Origin:    default
  Providers: local-llamacpp, local-mlx, local-ollama
  Models:    3
    local-llamacpp/gemma-3-12b-it-q4
    ...
```

`aim overlay show` fails (exit 2, `AIM_OVERLAY_INVALID`) when the file
is wrong. Every other command only warns and keeps working on the
catalog.

### 4. Use it

```sh
aim list --provider local-ollama
aim query "provider:local-ollama tool_call:true" --format json
aim show local-ollama "qwen3:8b"
aim providers
aim status --format json | jq '.sections[] | select(.title == "overlay")'
```

## How the merge works

| Overlay entry | Result |
|---------------|--------|
| provider id not in the catalog | the provider is added with its models |
| provider id already in the catalog | its models are merged into the catalog provider; an overlay model replaces the catalog model with the same id, whole (no field-level merge); the provider's own fields (`name`, `api`, `npm`, `doc`, `env`) stay the catalog's, and aim warns if the overlay set different ones |
| invalid anywhere | the whole overlay is rejected; the catalog is used as is |

To change a catalog provider's fields (for example to point `ollama` at
another host), give the overlay provider a new id instead.

The merge happens on load. The cache file stays a pure copy of
models.dev, so `aim refresh` never touches your overlay and editing the
overlay needs no refresh.

## Provenance

Responses in `json`/`yaml` carry the overlay under `_meta`:

```json
"_meta": {
  "source": "https://models.dev/api.json",
  "method": "http_get_cached",
  "overlay": {
    "path": "/home/you/.config/hop/aim/overlay.json",
    "origin": "default",
    "loaded": true,
    "models": ["local-ollama/qwen3:8b"]
  }
}
```

`models` and `providers` list only the overlay entries present in that
response. `loaded: false` with `error_code` and `error` appears when the
file exists but could not be used. With no overlay file, `_meta` has no
`overlay` key. Table output prints the same as an `Overlay:` footer line
on stderr.

## Local or hosted

`aim` decides "local" from the provider's `api` host, as for catalog
providers (`Provider.IsLocal()` in Go): `localhost`, `*.localhost` and
loopback IPs are local. An overlay provider on `127.0.0.1` is local; one
without `api`, or on a remote host, is not.

Ollama cloud models (the `:cloud` / `-cloud` tags) run on Ollama's
servers even when you reach them through your local daemon. Do not list
them under a loopback provider: aim would call them local. Put them
under a provider whose `api` is the remote endpoint, or use the
catalog's `ollama-cloud` provider. aim warns when a model id ends in
`:cloud` or `-cloud` under a loopback provider.

## Libraries

Every SDK reads the same file and runs the same merge vectors
(`spec/fixtures/overlay-vectors.json`). See
[library.md](library.md#local-model-overlay).

## Related

- [Commands reference](commands.md#overlay-show--aim-overlay-show) — `aim overlay show`, `--overlay`.
- [Configuration](configuration.md) — `AIM_OVERLAY`, paths.
- [Troubleshooting](troubleshooting.md#fix-a-local-model-overlay-that-does-not-load) — overlay errors.
