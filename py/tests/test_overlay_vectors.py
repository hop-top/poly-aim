"""Overlay merge driven by the shared spec/fixtures/overlay-vectors.json."""

import asyncio
import json
from pathlib import Path

import pytest

from hop.aim import Registry
from hop.aim.overlay import (
    OverlayInvalidError,
    OverlayNotFoundError,
    merge_overlay,
    parse_overlay,
)
from hop.aim.source import _provider_from_dict

_FIXTURES = Path(__file__).parents[2] / "spec" / "fixtures"
_FILE = json.loads((_FIXTURES / "overlay-vectors.json").read_text())
_CASES = _FILE["cases"]


def _catalog():
    raw = json.loads((_FIXTURES / _FILE["catalog"]).read_text())
    return {k: _provider_from_dict(v, k) for k, v in raw.items()}


def _model_keys(providers):
    return sorted(f"{pid}/{mid}" for pid, p in providers.items() for mid in p.models)


@pytest.mark.parametrize("v", _CASES, ids=[v["description"] for v in _CASES])
def test_vector(v):
    exp = v["expected"]
    text = json.dumps(v["overlay"])
    if not exp["valid"]:
        with pytest.raises(OverlayInvalidError):
            parse_overlay(text)
        return

    catalog = _catalog()
    before = _model_keys(catalog)
    merged, res = merge_overlay(catalog, parse_overlay(text))

    assert sorted(merged) == sorted(exp["providers"])
    assert _model_keys(merged) == sorted(exp["models"])
    assert res.models == sorted(exp["overlay_models"])
    assert _model_keys(catalog) == before, "catalog must not be mutated"

    for pid, want in exp.get("provider_fields", {}).items():
        assert merged[pid].id == pid
        if "name" in want:
            assert merged[pid].name == want["name"], pid
        if "api" in want:
            assert merged[pid].api == want["api"], pid
    for key, want in exp.get("model_fields", {}).items():
        pid, mid = key.split("/", 1)
        m = merged[pid].models[mid]
        assert m.provider == pid
        assert m.id == mid
        if "name" in want:
            assert m.name == want["name"], key
        if "family" in want:
            assert (m.family or "") == want["family"], key
        if "tool_call" in want:
            assert m.tool_call == want["tool_call"], key
        if "limit_context" in want:
            assert m.limit.context == want["limit_context"], key


class _StubSource:
    def __init__(self, catalog):
        self._catalog = catalog

    async def fetch(self):
        return self._catalog


def _registry(overlay):
    reg = Registry(overlay=overlay)
    reg._source = _StubSource(_catalog())
    return reg


def test_registry_merges_overlay_file(tmp_path):
    p = tmp_path / "overlay.json"
    p.write_text(json.dumps({"m3": {"api": "http://127.0.0.1:1/v1",
                                    "models": {"q": {"tool_call": True}}}}))
    reg = _registry(str(p))
    got = asyncio.run(reg.models())
    assert any(m.provider == "m3" and m.id == "q" for m in got)
    assert reg.overlay_result.models == ["m3/q"]
    assert reg.overlay_error is None


def test_registry_invalid_overlay_keeps_catalog(tmp_path):
    p = tmp_path / "overlay.json"
    p.write_text("[]")
    reg = _registry(str(p))
    assert len(asyncio.run(reg.models())) == 5
    assert isinstance(reg.overlay_error, OverlayInvalidError)
    assert reg.overlay_error.code == "AIM_OVERLAY_INVALID"


def test_registry_explicit_missing_overlay_raises(tmp_path):
    reg = _registry(str(tmp_path / "nope.json"))
    with pytest.raises(OverlayNotFoundError):
        asyncio.run(reg.models())


def test_registry_default_overlay_honours_env_and_xdg(tmp_path, monkeypatch):
    monkeypatch.delenv("AIM_OVERLAY", raising=False)
    monkeypatch.setenv("XDG_CONFIG_HOME", str(tmp_path))
    # default file absent: quiet
    assert len(asyncio.run(_registry("default").models())) == 5

    d = tmp_path / "hop" / "aim"
    d.mkdir(parents=True)
    (d / "overlay.json").write_text(json.dumps({"x": {"models": {"a": {}}}}))
    assert len(asyncio.run(_registry("default").models())) == 6

    monkeypatch.setenv("AIM_OVERLAY", "off")
    assert len(asyncio.run(_registry("default").models())) == 5


def test_registry_without_overlay_is_pure_catalog():
    assert len(asyncio.run(_registry(None).models())) == 5
