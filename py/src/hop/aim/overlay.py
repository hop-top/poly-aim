"""Local model overlay: user-owned providers/models merged over the catalog.

The overlay is a file in the models.dev api.json shape. Merge rules are
pinned by spec/fixtures/overlay-vectors.json, which every SDK runs:

- an overlay provider id the catalog lacks is added whole;
- an overlay provider id the catalog has contributes its models only; an
  overlay model replaces the catalog model of the same id wholesale, and
  provider-level fields (name, api, npm, doc, env) stay the catalog's;
- ids default to their map keys, names default to ids, unknown fields are
  ignored;
- a structurally invalid overlay is rejected whole, never half-applied.
"""

from __future__ import annotations

import json
import os
from dataclasses import dataclass, field, replace
from typing import Any

from .source import _provider_from_dict
from .types import Provider

OVERLAY_FILE_NAME = "overlay.json"
OVERLAY_ENV = "AIM_OVERLAY"
OVERLAY_OFF = "off"
MAX_OVERLAY_SIZE = 8 << 20  # 8 MiB

CODE_INVALID = "AIM_OVERLAY_INVALID"
CODE_NOT_FOUND = "AIM_OVERLAY_NOT_FOUND"


class OverlayInvalidError(ValueError):
    """The overlay cannot be read, fetched or validated."""

    code = CODE_INVALID


class OverlayNotFoundError(FileNotFoundError):
    """An explicitly named overlay file does not exist."""

    code = CODE_NOT_FOUND


@dataclass
class OverlayResult:
    """What an overlay contributed. Models are "provider/model" keys."""

    providers: list[str] = field(default_factory=list)
    models: list[str] = field(default_factory=list)


def default_overlay_path() -> str | None:
    """<config-home>/hop/aim/overlay.json (spec/xdg.md), or None."""
    xdg = os.environ.get("XDG_CONFIG_HOME")
    if xdg:
        return os.path.join(xdg, "hop", "aim", OVERLAY_FILE_NAME)
    try:
        from platformdirs import user_config_dir
    except ImportError:
        return None
    return os.path.join(
        user_config_dir("hop", appauthor=False), "aim", OVERLAY_FILE_NAME
    )


def _validate_shape(obj: dict) -> None:
    for key, p in obj.items():
        if p is None:
            continue
        if not isinstance(p, dict):
            raise OverlayInvalidError(f'aim: provider "{key}" must be an object')
        pid = p.get("id")
        if isinstance(pid, str) and pid and pid != key:
            raise OverlayInvalidError(
                f'aim: provider map key "{key}" != provider id "{pid}"'
            )
        models = p.get("models")
        if models is None:
            continue
        if not isinstance(models, dict):
            raise OverlayInvalidError(
                f'aim: provider "{key}": models must be an object keyed by model id'
            )
        for mkey, m in models.items():
            if m is None:
                continue
            if not isinstance(m, dict):
                raise OverlayInvalidError(
                    f'aim: model "{key}/{mkey}" must be an object'
                )
            mid = m.get("id")
            if isinstance(mid, str) and mid and mid != mkey:
                raise OverlayInvalidError(
                    f'aim: model map key "{key}/{mkey}" != model id "{mid}"'
                )


def parse_overlay(text: str | bytes) -> dict[str, Provider]:
    """Decode and validate an overlay body; raises OverlayInvalidError."""
    try:
        top: Any = json.loads(text)
    except (ValueError, UnicodeDecodeError) as e:
        raise OverlayInvalidError(f"aim: overlay is not valid JSON: {e}") from e
    if not isinstance(top, dict):
        raise OverlayInvalidError(
            "aim: overlay top level must be an object keyed by provider id"
        )
    _validate_shape(top)
    out: dict[str, Provider] = {}
    for key, pdata in top.items():
        if pdata is None:
            continue
        pdata = {k: v for k, v in pdata.items() if v is not None}
        if "models" in pdata:
            pdata["models"] = {
                mk: {k: v for k, v in md.items() if v is not None}
                for mk, md in pdata["models"].items()
                if md is not None
            }
        try:
            p = _provider_from_dict(pdata, key)
        except (TypeError, ValueError, AttributeError) as e:
            raise OverlayInvalidError(f'aim: provider "{key}": {e}') from e
        if not p.name:
            p.name = p.id
        for mkey in list(p.models):
            m = p.models[mkey]
            if m is None:
                del p.models[mkey]
                continue
            if not m.id:
                m.id = mkey
            if not m.name:
                m.name = m.id
            m.provider = p.id
        out[key] = p
    return out


def merge_overlay(
    catalog: dict[str, Provider], overlay: dict[str, Provider]
) -> tuple[dict[str, Provider], OverlayResult]:
    """Return catalog with overlay merged in; neither input is modified."""
    merged = dict(catalog)
    res = OverlayResult()
    for pid, op in overlay.items():
        res.providers.append(pid)
        cp = catalog.get(pid)
        if cp is None:
            merged[pid] = op
            res.models.extend(f"{pid}/{mid}" for mid in op.models)
            continue
        models = dict(cp.models)
        for mid, m in op.models.items():
            models[mid] = m
            res.models.append(f"{pid}/{mid}")
        merged[pid] = replace(cp, models=models)
    res.providers.sort()
    res.models.sort()
    return merged, res
