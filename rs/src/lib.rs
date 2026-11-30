//! AI model registry client backed by models.dev.
//!
//! Mirrors the Go library `hop.top/aim`.

mod overlay;
mod query;
mod registry;
mod source;
mod types;

pub use overlay::{
    merge_overlay, parse_overlay, OverlayInvalid, OverlayResult, OVERLAY_CODE_INVALID,
    OVERLAY_CODE_NOT_FOUND, OVERLAY_ENV, OVERLAY_FILE_NAME, OVERLAY_OFF,
};
pub use query::{parse_query, ParseError};
pub use registry::{OverlaySpec, Registry};
pub use source::{
    ModelsDevSource, ModelsDevSourceBuilder, SourceError, DEFAULT_MAX_RESPONSE_SIZE,
    DEFAULT_SOURCE_URL,
};
pub use types::{Cost, Filter, Limits, Modalities, Model, Provider};
