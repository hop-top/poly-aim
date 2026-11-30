// Overlay merge driven by spec/fixtures/overlay-vectors.json.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs'
import { readFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'
import {
  OverlayInvalidError,
  OverlayNotFoundError,
  mergeOverlay,
  parseOverlay,
} from './overlay.ts'
import { Registry } from './registry.ts'
import type { Provider } from './types.ts'

const here = dirname(fileURLToPath(import.meta.url))
const fixtures = join(here, '..', '..', 'spec', 'fixtures')

interface Vector {
  description: string
  overlay: unknown
  expected: {
    valid: boolean
    providers?: string[]
    models?: string[]
    overlay_models?: string[]
    provider_fields?: Record<string, { name?: string; api?: string }>
    model_fields?: Record<
      string,
      { name?: string; family?: string; tool_call?: boolean; limit_context?: number }
    >
  }
}

const file = JSON.parse(readFileSync(join(fixtures, 'overlay-vectors.json'), 'utf8')) as {
  catalog: string
  cases: Vector[]
}

function catalog(): Record<string, Provider> {
  const raw = JSON.parse(readFileSync(join(fixtures, file.catalog), 'utf8')) as Record<string, Provider>
  for (const [id, p] of Object.entries(raw)) {
    p.id = id
    for (const m of Object.values(p.models)) m.provider = id
  }
  return raw
}

function modelKeys(c: Record<string, Provider>): string[] {
  return Object.entries(c)
    .flatMap(([pid, p]) => Object.keys(p.models).map((mid) => `${pid}/${mid}`))
    .sort()
}

for (const v of file.cases) {
  test(v.description, () => {
    const text = JSON.stringify(v.overlay)
    if (!v.expected.valid) {
      assert.throws(() => parseOverlay(text), (e) => e instanceof OverlayInvalidError)
      return
    }
    const cat = catalog()
    const before = modelKeys(cat)
    const { merged, result } = mergeOverlay(cat, parseOverlay(text))
    assert.deepStrictEqual(Object.keys(merged).sort(), [...(v.expected.providers ?? [])].sort())
    assert.deepStrictEqual(modelKeys(merged), [...(v.expected.models ?? [])].sort())
    assert.deepStrictEqual(result.models, [...(v.expected.overlay_models ?? [])].sort())
    assert.deepStrictEqual(modelKeys(cat), before, 'catalog must not be mutated')

    for (const [pid, want] of Object.entries(v.expected.provider_fields ?? {})) {
      assert.equal(merged[pid].id, pid)
      if (want.name !== undefined) assert.equal(merged[pid].name, want.name, `${pid} name`)
      if (want.api !== undefined) assert.equal(merged[pid].api, want.api, `${pid} api`)
    }
    for (const [key, want] of Object.entries(v.expected.model_fields ?? {})) {
      const i = key.indexOf('/')
      const pid = key.slice(0, i)
      const mid = key.slice(i + 1)
      const m = merged[pid].models[mid]
      assert.equal(m.provider, pid)
      assert.equal(m.id, mid)
      if (want.name !== undefined) assert.equal(m.name, want.name, `${key} name`)
      if (want.family !== undefined) assert.equal(m.family ?? '', want.family, `${key} family`)
      if (want.tool_call !== undefined) assert.equal(!!m.tool_call, want.tool_call, `${key} tool_call`)
      if (want.limit_context !== undefined) assert.equal(m.limit.context, want.limit_context, `${key} context`)
    }
  })
}

function stubbed(overlay: string | undefined): Registry {
  const reg = new Registry({ overlay })
  ;(reg as unknown as { source: { fetch(): Promise<Record<string, Provider>> } }).source = {
    fetch: async () => catalog(),
  }
  return reg
}

test('registry merges an overlay file', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'aim-overlay-'))
  const path = join(dir, 'overlay.json')
  writeFileSync(path, JSON.stringify({ m3: { api: 'http://127.0.0.1:1/v1', models: { q: { tool_call: true } } } }))
  const reg = stubbed(path)
  const got = await reg.models()
  assert.ok(got.some((m) => m.provider === 'm3' && m.id === 'q'))
  assert.deepStrictEqual(reg.overlayResult?.models, ['m3/q'])
})

test('registry keeps the catalog when the overlay is invalid', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'aim-overlay-'))
  const path = join(dir, 'overlay.json')
  writeFileSync(path, '[]')
  const reg = stubbed(path)
  assert.equal((await reg.models()).length, 5)
  assert.ok(reg.overlayError instanceof OverlayInvalidError)
  assert.equal(reg.overlayError?.code, 'AIM_OVERLAY_INVALID')
})

test('registry rejects an explicit missing overlay', async () => {
  const reg = stubbed(join(tmpdir(), 'aim-overlay-nope', 'x.json'))
  await assert.rejects(() => reg.models(), (e) => e instanceof OverlayNotFoundError)
})

test('registry default overlay honours XDG_CONFIG_HOME and AIM_OVERLAY', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'aim-overlay-'))
  const prevX = process.env.XDG_CONFIG_HOME
  const prevO = process.env.AIM_OVERLAY
  try {
    delete process.env.AIM_OVERLAY
    process.env.XDG_CONFIG_HOME = dir
    assert.equal((await stubbed('default').models()).length, 5)
    mkdirSync(join(dir, 'hop', 'aim'), { recursive: true })
    writeFileSync(join(dir, 'hop', 'aim', 'overlay.json'), JSON.stringify({ x: { models: { a: {} } } }))
    assert.equal((await stubbed('default').models()).length, 6)
    process.env.AIM_OVERLAY = 'off'
    assert.equal((await stubbed('default').models()).length, 5)
  } finally {
    if (prevX === undefined) delete process.env.XDG_CONFIG_HOME
    else process.env.XDG_CONFIG_HOME = prevX
    if (prevO === undefined) delete process.env.AIM_OVERLAY
    else process.env.AIM_OVERLAY = prevO
  }
})

test('registry without overlay is the pure catalog', async () => {
  assert.equal((await stubbed(undefined).models()).length, 5)
})
