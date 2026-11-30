// Local model overlay: user-owned providers/models merged over the catalog.
//
// The overlay is a file in the models.dev api.json shape. Merge rules are
// pinned by spec/fixtures/overlay-vectors.json, which every SDK runs:
//
// - an overlay provider id the catalog lacks is added whole;
// - an overlay provider id the catalog has contributes its models only; an
//   overlay model replaces the catalog model of the same id wholesale, and
//   provider-level fields (name, api, npm, doc, env) stay the catalog's;
// - ids default to their map keys, names default to ids, unknown fields are
//   ignored;
// - a structurally invalid overlay is rejected whole, never half-applied.
import type { Model, Provider } from './types.ts'

export const OVERLAY_FILE_NAME = 'overlay.json'
export const OVERLAY_ENV = 'AIM_OVERLAY'
export const OVERLAY_OFF = 'off'
export const OVERLAY_CODE_INVALID = 'AIM_OVERLAY_INVALID'
export const OVERLAY_CODE_NOT_FOUND = 'AIM_OVERLAY_NOT_FOUND'

/** The overlay cannot be read, fetched or validated. */
export class OverlayInvalidError extends Error {
  readonly code = OVERLAY_CODE_INVALID
}

/** An explicitly named overlay file does not exist. */
export class OverlayNotFoundError extends Error {
  readonly code = OVERLAY_CODE_NOT_FOUND
}

/** What an overlay contributed. Models are "provider/model" keys, sorted. */
export interface OverlayResult {
  providers: string[]
  models: string[]
}

type Obj = Record<string, unknown>

function isObj(v: unknown): v is Obj {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

/** parseOverlay decodes and validates an overlay body. */
export function parseOverlay(text: string): Record<string, Provider> {
  let top: unknown
  try {
    top = JSON.parse(text)
  } catch (e) {
    throw new OverlayInvalidError(`aim: overlay is not valid JSON: ${(e as Error).message}`)
  }
  if (!isObj(top)) {
    throw new OverlayInvalidError('aim: overlay top level must be an object keyed by provider id')
  }
  const out: Record<string, Provider> = {}
  for (const [key, pv] of Object.entries(top)) {
    if (pv === null) continue
    if (!isObj(pv)) {
      throw new OverlayInvalidError(`aim: provider "${key}" must be an object`)
    }
    if (typeof pv.id === 'string' && pv.id !== '' && pv.id !== key) {
      throw new OverlayInvalidError(`aim: provider map key "${key}" != provider id "${pv.id}"`)
    }
    const p = pv as unknown as Provider
    p.id = key
    if (!p.name) p.name = key
    const rawModels = pv.models ?? {}
    if (!isObj(rawModels)) {
      throw new OverlayInvalidError(`aim: provider "${key}": models must be an object keyed by model id`)
    }
    const models: Record<string, Model> = {}
    for (const [mkey, mv] of Object.entries(rawModels)) {
      if (mv === null) continue
      if (!isObj(mv)) {
        throw new OverlayInvalidError(`aim: model "${key}/${mkey}" must be an object`)
      }
      if (typeof mv.id === 'string' && mv.id !== '' && mv.id !== mkey) {
        throw new OverlayInvalidError(`aim: model map key "${key}/${mkey}" != model id "${mv.id}"`)
      }
      const m = mv as unknown as Model
      m.id = mkey
      if (!m.name) m.name = mkey
      m.provider = key
      models[mkey] = m
    }
    p.models = models
    out[key] = p
  }
  return out
}

/** mergeOverlay returns catalog with overlay merged in; neither is modified. */
export function mergeOverlay(
  catalog: Record<string, Provider>,
  overlay: Record<string, Provider>,
): { merged: Record<string, Provider>; result: OverlayResult } {
  const merged: Record<string, Provider> = { ...catalog }
  const result: OverlayResult = { providers: [], models: [] }
  for (const [pid, op] of Object.entries(overlay)) {
    result.providers.push(pid)
    const cp = catalog[pid]
    if (!cp) {
      merged[pid] = op
      for (const mid of Object.keys(op.models)) result.models.push(`${pid}/${mid}`)
      continue
    }
    const models = { ...(cp.models ?? {}) }
    for (const [mid, m] of Object.entries(op.models)) {
      models[mid] = m
      result.models.push(`${pid}/${mid}`)
    }
    merged[pid] = { ...cp, models }
  }
  result.providers.sort()
  result.models.sort()
  return { merged, result }
}

/**
 * overlayPath resolves the overlay file for a spec: a path, "default"
 * (honours $AIM_OVERLAY, then <config-home>/hop/aim/overlay.json), or
 * "off". Returns undefined when disabled; explicit tells whether a missing
 * file is an error.
 */
export async function resolveOverlay(
  spec: string | undefined,
): Promise<{ path: string; explicit: boolean } | undefined> {
  if (spec === undefined || spec.toLowerCase() === OVERLAY_OFF) return undefined
  if (spec !== 'default') return { path: spec, explicit: true }
  const env = process.env[OVERLAY_ENV] ?? ''
  if (env !== '') {
    return env.toLowerCase() === OVERLAY_OFF ? undefined : { path: env, explicit: true }
  }
  const { join } = await import('node:path')
  const { homedir } = await import('node:os')
  const xdg = process.env.XDG_CONFIG_HOME
  let base: string
  if (xdg) base = xdg
  else if (process.platform === 'darwin') base = join(homedir(), 'Library', 'Application Support')
  else if (process.platform === 'win32') base = process.env.APPDATA ?? join(homedir(), 'AppData', 'Roaming')
  else base = join(homedir(), '.config')
  return { path: join(base, 'hop', 'aim', OVERLAY_FILE_NAME), explicit: false }
}
