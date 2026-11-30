# XDG Cache Directory Resolution

Algorithm used by all `aim` ports for locating the cache directory.

## Precedence

1. `XDG_CACHE_HOME` env var (if set and non-empty) → `$XDG_CACHE_HOME/hop/aim/`
2. Platform default:
   - **macOS** → `~/Library/Caches/hop/aim/`
   - **Windows** → `%LOCALAPPDATA%\hop\aim\`
   - **Linux** → `~/.cache/hop/aim/`
3. Fallback → `~/.cache/hop/aim/`

## Files written

```text
<cache-dir>/
  models-dev.json   — cached api.json payload
  meta.json         — {"last_fetch": <RFC3339>, "etag": "<string>", "ttl_seconds": 86400}
  .lock             — sentinel lockfile (covers full fetch+write cycle)
```

## Config directory (overlay file)

The local model overlay is the only file aim reads from the config dir:

1. `XDG_CONFIG_HOME` env var (if set and non-empty) → `$XDG_CONFIG_HOME/hop/aim/overlay.json`
2. Platform default:
   - **macOS** → `~/Library/Application Support/hop/aim/overlay.json`
   - **Windows** → `%APPDATA%\hop\aim\overlay.json`
   - **Linux** → `~/.config/hop/aim/overlay.json`

`AIM_OVERLAY` (file path, URL, or `off`) and the CLI `--overlay` flag
override this default. aim never writes the config dir.

## Port implementation notes

| Language | Cache dir function |
|----------|--------------------|
| Go       | `hop.top/kit/xdg.CacheDir("hop")` → append `/aim`; config: `xdg.RawConfigDir("hop")` → `aim/overlay.json` |
| TS       | `os.homedir()` + platform check or `$XDG_CACHE_HOME` |
| Python   | `platformdirs.user_cache_dir("hop", appauthor=False)` + `/aim` |
