//! Registry: filter operations over a Provider catalog.

use crate::overlay::{
    merge_overlay, parse_overlay, OverlayInvalid, OverlayResult, OVERLAY_ENV, OVERLAY_FILE_NAME,
    OVERLAY_OFF,
};
use crate::source::{ModelsDevSource, SourceError};
use crate::types::{Filter, Model, Provider};
use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::{Mutex, OnceLock};

/// Where a registry reads its local model overlay from.
#[derive(Debug, Clone)]
pub enum OverlaySpec {
    /// An explicit file: missing is an error ([`SourceError::OverlayNotFound`]).
    File(PathBuf),
    /// The default file in the XDG config dir; `$AIM_OVERLAY` overrides
    /// it (and `off` disables it). A missing default file is fine.
    Default,
}

pub struct Registry {
    catalog: OnceLock<HashMap<String, Provider>>,
    base: Option<HashMap<String, Provider>>,
    source: Option<ModelsDevSource>,
    overlay: Option<OverlaySpec>,
    overlay_error: Mutex<Option<OverlayInvalid>>,
    overlay_result: Mutex<Option<OverlayResult>>,
}

fn default_overlay_path() -> Option<PathBuf> {
    let base = match std::env::var_os("XDG_CONFIG_HOME") {
        Some(x) if !x.is_empty() => PathBuf::from(x),
        _ => {
            let home = PathBuf::from(std::env::var_os("HOME")?);
            if cfg!(target_os = "macos") {
                home.join("Library").join("Application Support")
            } else {
                home.join(".config")
            }
        }
    };
    Some(base.join("hop").join("aim").join(OVERLAY_FILE_NAME))
}

impl Registry {
    pub fn from_catalog(catalog: HashMap<String, Provider>) -> Self {
        Self {
            catalog: OnceLock::new(),
            base: Some(catalog),
            source: None,
            overlay: None,
            overlay_error: Mutex::new(None),
            overlay_result: Mutex::new(None),
        }
    }

    pub fn with_source(source: ModelsDevSource) -> Self {
        Self {
            catalog: OnceLock::new(),
            base: None,
            source: Some(source),
            overlay: None,
            overlay_error: Mutex::new(None),
            overlay_result: Mutex::new(None),
        }
    }

    /// Merge a local model overlay over the catalog on load. An invalid
    /// overlay never fails a load; see [`Registry::overlay_error`].
    pub fn with_overlay(mut self, spec: OverlaySpec) -> Self {
        self.overlay = Some(spec);
        self
    }

    /// Why a present overlay did not load, if it did not.
    pub fn overlay_error(&self) -> Option<OverlayInvalid> {
        self.overlay_error.lock().expect("lock").clone()
    }

    /// What the overlay contributed, once loaded.
    pub fn overlay_result(&self) -> Option<OverlayResult> {
        self.overlay_result.lock().expect("lock").clone()
    }

    fn apply_overlay(
        &self,
        catalog: HashMap<String, Provider>,
    ) -> Result<HashMap<String, Provider>, SourceError> {
        let (path, explicit) = match &self.overlay {
            None => return Ok(catalog),
            Some(OverlaySpec::File(p)) => (p.clone(), true),
            Some(OverlaySpec::Default) => match std::env::var(OVERLAY_ENV) {
                Ok(v) if !v.is_empty() => {
                    if v.eq_ignore_ascii_case(OVERLAY_OFF) {
                        return Ok(catalog);
                    }
                    (PathBuf::from(v), true)
                }
                _ => match default_overlay_path() {
                    Some(p) => (p, false),
                    None => return Ok(catalog),
                },
            },
        };
        let body = match std::fs::read_to_string(&path) {
            Ok(b) => b,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                if explicit {
                    return Err(SourceError::OverlayNotFound(path.display().to_string()));
                }
                return Ok(catalog);
            }
            Err(e) => {
                *self.overlay_error.lock().expect("lock") =
                    Some(OverlayInvalid(format!("aim: read {}: {e}", path.display())));
                return Ok(catalog);
            }
        };
        match parse_overlay(&body) {
            Ok(overlay) => {
                let (merged, res) = merge_overlay(&catalog, &overlay);
                *self.overlay_result.lock().expect("lock") = Some(res);
                Ok(merged)
            }
            Err(e) => {
                *self.overlay_error.lock().expect("lock") = Some(e);
                Ok(catalog)
            }
        }
    }

    async fn ensure_loaded(&self) -> Result<&HashMap<String, Provider>, SourceError> {
        if let Some(c) = self.catalog.get() {
            return Ok(c);
        }
        let base = match &self.base {
            Some(b) => b.clone(),
            None => {
                let source = self
                    .source
                    .as_ref()
                    .expect("no source configured and no catalog set");
                source.fetch().await?
            }
        };
        let merged = self.apply_overlay(base)?;
        let _ = self.catalog.set(merged);
        Ok(self.catalog.get().expect("just set"))
    }

    pub async fn models(&self, filter: Filter) -> Result<Vec<Model>, SourceError> {
        let providers = self.ensure_loaded().await?;
        let mut out: Vec<Model> = Vec::new();
        let mut keys: Vec<&String> = providers.keys().collect();
        keys.sort();
        for pid in keys {
            let p = &providers[pid];
            if !filter.provider.is_empty() && filter.provider != p.id {
                continue;
            }
            let mut model_keys: Vec<&String> = p.models.keys().collect();
            model_keys.sort();
            for mid in model_keys {
                let m = &p.models[mid];
                if matches(m, &filter) {
                    out.push(m.clone());
                }
            }
        }
        Ok(out)
    }

    pub async fn providers(&self) -> Result<Vec<Provider>, SourceError> {
        let providers = self.ensure_loaded().await?;
        let mut keys: Vec<&String> = providers.keys().collect();
        keys.sort();
        Ok(keys.into_iter().map(|k| providers[k].clone()).collect())
    }
}

impl Default for Registry {
    fn default() -> Self {
        Self::with_source(ModelsDevSource::default())
    }
}

fn matches(m: &Model, f: &Filter) -> bool {
    if !f.family.is_empty() && f.family != m.family {
        return false;
    }
    if !subset(&f.input, &m.modalities.input) {
        return false;
    }
    if !subset(&f.output, &m.modalities.output) {
        return false;
    }
    if let Some(want) = f.tool_call {
        if want != m.tool_call {
            return false;
        }
    }
    if let Some(want) = f.reasoning {
        if want != m.reasoning {
            return false;
        }
    }
    if let Some(want) = f.open_weights {
        if want != m.open_weights {
            return false;
        }
    }
    if let Some(want) = f.structured_output {
        if want != m.structured_output {
            return false;
        }
    }
    if let Some(want) = f.temperature {
        if want != m.temperature {
            return false;
        }
    }
    if !f.query.is_empty() && !query_match(m, &f.query) {
        return false;
    }
    true
}

fn subset(need: &[String], have: &[String]) -> bool {
    need.iter().all(|n| have.iter().any(|h| h == n))
}

fn query_match(m: &Model, q: &str) -> bool {
    let q = q.to_lowercase();
    m.id.to_lowercase().contains(&q) || m.name.to_lowercase().contains(&q)
}
