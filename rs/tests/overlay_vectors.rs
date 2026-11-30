//! Overlay merge driven by the shared spec/fixtures/overlay-vectors.json.

use hop_top_aim::{
    merge_overlay, parse_overlay, Filter, OverlaySpec, Provider, Registry, SourceError,
};
use serde::Deserialize;
use std::collections::HashMap;
use std::fs;
use std::path::PathBuf;

#[derive(Deserialize)]
struct File {
    catalog: String,
    cases: Vec<Case>,
}

#[derive(Deserialize)]
struct Case {
    description: String,
    overlay: serde_json::Value,
    expected: Expected,
}

#[derive(Deserialize, Default)]
struct ModelFields {
    name: Option<String>,
    family: Option<String>,
    tool_call: Option<bool>,
    limit_context: Option<i64>,
}

#[derive(Deserialize, Default)]
struct ProviderFields {
    name: Option<String>,
    api: Option<String>,
}

#[derive(Deserialize)]
struct Expected {
    valid: bool,
    #[serde(default)]
    providers: Vec<String>,
    #[serde(default)]
    models: Vec<String>,
    #[serde(default)]
    overlay_models: Vec<String>,
    #[serde(default)]
    provider_fields: HashMap<String, ProviderFields>,
    #[serde(default)]
    model_fields: HashMap<String, ModelFields>,
}

fn fixtures() -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .parent()
        .unwrap()
        .join("spec/fixtures")
}

fn load_catalog(name: &str) -> HashMap<String, Provider> {
    let raw = fs::read_to_string(fixtures().join(name)).expect("read catalog");
    let mut providers: HashMap<String, Provider> = serde_json::from_str(&raw).expect("parse");
    for (id, p) in providers.iter_mut() {
        p.id = id.clone();
        for m in p.models.values_mut() {
            m.provider = id.clone();
        }
    }
    providers
}

fn model_keys(c: &HashMap<String, Provider>) -> Vec<String> {
    let mut out: Vec<String> = c
        .iter()
        .flat_map(|(pid, p)| p.models.keys().map(move |mid| format!("{pid}/{mid}")))
        .collect();
    out.sort();
    out
}

fn sorted(mut v: Vec<String>) -> Vec<String> {
    v.sort();
    v
}

#[test]
fn overlay_vectors_all() {
    let raw = fs::read_to_string(fixtures().join("overlay-vectors.json")).expect("read vectors");
    let file: File = serde_json::from_str(&raw).expect("parse vectors");
    for c in file.cases {
        let text = serde_json::to_string(&c.overlay).unwrap();
        let parsed = parse_overlay(&text);
        if !c.expected.valid {
            assert!(parsed.is_err(), "case: {}", c.description);
            continue;
        }
        let overlay = parsed.unwrap_or_else(|e| panic!("case {}: {e}", c.description));
        let catalog = load_catalog(&file.catalog);
        let before = model_keys(&catalog);
        let (merged, res) = merge_overlay(&catalog, &overlay);

        let mut got_p: Vec<String> = merged.keys().cloned().collect();
        got_p.sort();
        assert_eq!(
            got_p,
            sorted(c.expected.providers.clone()),
            "providers: {}",
            c.description
        );
        assert_eq!(
            model_keys(&merged),
            sorted(c.expected.models.clone()),
            "models: {}",
            c.description
        );
        assert_eq!(
            res.models,
            sorted(c.expected.overlay_models.clone()),
            "overlay: {}",
            c.description
        );
        assert_eq!(
            model_keys(&catalog),
            before,
            "catalog mutated: {}",
            c.description
        );

        for (pid, want) in &c.expected.provider_fields {
            let p = &merged[pid];
            assert_eq!(&p.id, pid);
            if let Some(n) = &want.name {
                assert_eq!(&p.name, n, "{}: {pid} name", c.description);
            }
            if let Some(a) = &want.api {
                assert_eq!(&p.api, a, "{}: {pid} api", c.description);
            }
        }
        for (key, want) in &c.expected.model_fields {
            let (pid, mid) = key.split_once('/').unwrap();
            let m = &merged[pid].models[mid];
            assert_eq!(m.provider, pid);
            assert_eq!(m.id, mid);
            if let Some(n) = &want.name {
                assert_eq!(&m.name, n, "{}: {key} name", c.description);
            }
            if let Some(f) = &want.family {
                assert_eq!(&m.family, f, "{}: {key} family", c.description);
            }
            if let Some(t) = want.tool_call {
                assert_eq!(m.tool_call, t, "{}: {key} tool_call", c.description);
            }
            if let Some(l) = want.limit_context {
                assert_eq!(m.limit.context, l, "{}: {key} context", c.description);
            }
        }
    }
}

fn tmp(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!("aim-overlay-{}-{name}", std::process::id()));
    fs::create_dir_all(&d).unwrap();
    d
}

#[tokio::test]
async fn registry_merges_overlay_file() {
    let p = tmp("merge").join("overlay.json");
    fs::write(
        &p,
        r#"{"m3":{"api":"http://127.0.0.1:1/v1","models":{"q":{"tool_call":true}}}}"#,
    )
    .unwrap();
    let reg =
        Registry::from_catalog(load_catalog("api-fixture.json")).with_overlay(OverlaySpec::File(p));
    let got = reg.models(Filter::default()).await.unwrap();
    assert!(got.iter().any(|m| m.provider == "m3" && m.id == "q"));
    assert_eq!(
        reg.overlay_result().unwrap().models,
        vec!["m3/q".to_string()]
    );
    assert!(reg.overlay_error().is_none());
}

#[tokio::test]
async fn registry_invalid_overlay_keeps_catalog() {
    let p = tmp("invalid").join("overlay.json");
    fs::write(&p, "[]").unwrap();
    let reg =
        Registry::from_catalog(load_catalog("api-fixture.json")).with_overlay(OverlaySpec::File(p));
    assert_eq!(reg.models(Filter::default()).await.unwrap().len(), 5);
    assert!(reg.overlay_error().is_some());
}

#[tokio::test]
async fn registry_explicit_missing_overlay_errors() {
    let p = tmp("missing").join("nope.json");
    let reg =
        Registry::from_catalog(load_catalog("api-fixture.json")).with_overlay(OverlaySpec::File(p));
    let err = reg.models(Filter::default()).await.unwrap_err();
    assert!(matches!(err, SourceError::OverlayNotFound(_)));
}

#[tokio::test]
async fn registry_without_overlay_is_pure_catalog() {
    let reg = Registry::from_catalog(load_catalog("api-fixture.json"));
    assert_eq!(reg.models(Filter::default()).await.unwrap().len(), 5);
}
