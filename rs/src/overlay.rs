//! Local model overlay: user-owned providers/models merged over the catalog.
//!
//! The overlay is a file in the models.dev api.json shape. Merge rules are
//! pinned by spec/fixtures/overlay-vectors.json, which every SDK runs:
//!
//! - an overlay provider id the catalog lacks is added whole;
//! - an overlay provider id the catalog has contributes its models only; an
//!   overlay model replaces the catalog model of the same id wholesale, and
//!   provider-level fields (name, api, npm, doc, env) stay the catalog's;
//! - ids default to their map keys, names default to ids, unknown fields are
//!   ignored;
//! - a structurally invalid overlay is rejected whole, never half-applied.

use crate::types::{Model, Provider};
use serde_json::{Map, Value};
use std::collections::HashMap;

pub const OVERLAY_FILE_NAME: &str = "overlay.json";
pub const OVERLAY_ENV: &str = "AIM_OVERLAY";
pub const OVERLAY_OFF: &str = "off";
pub const OVERLAY_CODE_INVALID: &str = "AIM_OVERLAY_INVALID";
pub const OVERLAY_CODE_NOT_FOUND: &str = "AIM_OVERLAY_NOT_FOUND";

/// The overlay cannot be read, fetched or validated (code
/// `AIM_OVERLAY_INVALID`).
#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
#[error("{0}")]
pub struct OverlayInvalid(pub String);

/// What an overlay contributed. Models are "provider/model" keys, sorted.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct OverlayResult {
    pub providers: Vec<String>,
    pub models: Vec<String>,
}

fn invalid<T>(msg: String) -> Result<T, OverlayInvalid> {
    Err(OverlayInvalid(msg))
}

/// Decode and validate an overlay body.
pub fn parse_overlay(text: &str) -> Result<HashMap<String, Provider>, OverlayInvalid> {
    let top: Value = serde_json::from_str(text)
        .map_err(|e| OverlayInvalid(format!("aim: overlay is not valid JSON: {e}")))?;
    let Value::Object(top) = top else {
        return invalid("aim: overlay top level must be an object keyed by provider id".into());
    };
    let mut out = HashMap::new();
    for (key, pv) in top {
        let Value::Object(mut p) = pv else {
            if pv.is_null() {
                continue;
            }
            return invalid(format!("aim: provider \"{key}\" must be an object"));
        };
        if let Some(Value::String(id)) = p.get("id") {
            if !id.is_empty() && id != &key {
                return invalid(format!(
                    "aim: provider map key \"{key}\" != provider id \"{id}\""
                ));
            }
        }
        p.insert("id".into(), Value::String(key.clone()));
        if !matches!(p.get("name"), Some(Value::String(n)) if !n.is_empty()) {
            p.insert("name".into(), Value::String(key.clone()));
        }
        let models = match p.remove("models") {
            None | Some(Value::Null) => Map::new(),
            Some(Value::Object(m)) => m,
            Some(_) => {
                return invalid(format!(
                    "aim: provider \"{key}\": models must be an object keyed by model id"
                ))
            }
        };
        let mut fixed = Map::new();
        for (mkey, mv) in models {
            let Value::Object(mut m) = mv else {
                if mv.is_null() {
                    continue;
                }
                return invalid(format!("aim: model \"{key}/{mkey}\" must be an object"));
            };
            if let Some(Value::String(id)) = m.get("id") {
                if !id.is_empty() && id != &mkey {
                    return invalid(format!(
                        "aim: model map key \"{key}/{mkey}\" != model id \"{id}\""
                    ));
                }
            }
            m.insert("id".into(), Value::String(mkey.clone()));
            if !matches!(m.get("name"), Some(Value::String(n)) if !n.is_empty()) {
                m.insert("name".into(), Value::String(mkey.clone()));
            }
            fixed.insert(mkey, Value::Object(m));
        }
        p.insert("models".into(), Value::Object(fixed));
        let mut provider: Provider = serde_json::from_value(Value::Object(p))
            .map_err(|e| OverlayInvalid(format!("aim: provider \"{key}\": {e}")))?;
        for m in provider.models.values_mut() {
            m.provider = key.clone();
        }
        out.insert(key, provider);
    }
    Ok(out)
}

/// Return catalog with overlay merged in; neither input is modified.
pub fn merge_overlay(
    catalog: &HashMap<String, Provider>,
    overlay: &HashMap<String, Provider>,
) -> (HashMap<String, Provider>, OverlayResult) {
    let mut merged = catalog.clone();
    let mut res = OverlayResult::default();
    for (pid, op) in overlay {
        res.providers.push(pid.clone());
        for mid in op.models.keys() {
            res.models.push(format!("{pid}/{mid}"));
        }
        match merged.get_mut(pid) {
            None => {
                merged.insert(pid.clone(), op.clone());
            }
            Some(cp) => {
                for (mid, m) in &op.models {
                    let m: Model = m.clone();
                    cp.models.insert(mid.clone(), m);
                }
            }
        }
    }
    res.providers.sort();
    res.models.sort();
    (merged, res)
}
