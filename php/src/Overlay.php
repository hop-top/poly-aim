<?php

declare(strict_types=1);

namespace HopTop\Aim;

/**
 * Local model overlay: user-owned providers/models merged over the catalog.
 *
 * The overlay is a file in the models.dev api.json shape. Merge rules are
 * pinned by spec/fixtures/overlay-vectors.json, which every SDK runs:
 *
 * - an overlay provider id the catalog lacks is added whole;
 * - an overlay provider id the catalog has contributes its models only; an
 *   overlay model replaces the catalog model of the same id wholesale, and
 *   provider-level fields (name, api, npm, doc, env) stay the catalog's;
 * - ids default to their map keys, names default to ids, unknown fields are
 *   ignored;
 * - a structurally invalid overlay is rejected whole, never half-applied.
 */
final class Overlay
{
    public const FILE_NAME = 'overlay.json';
    public const ENV = 'AIM_OVERLAY';
    public const OFF = 'off';
    public const CODE_INVALID = 'AIM_OVERLAY_INVALID';
    public const CODE_NOT_FOUND = 'AIM_OVERLAY_NOT_FOUND';

    /**
     * Decode and validate an overlay body.
     *
     * @return array<string, Provider>
     * @throws OverlayInvalidException
     */
    public static function parse(string $text): array
    {
        try {
            // Decode twice: as objects to tell {} from [], as arrays for data.
            $probe = json_decode($text, false, flags: JSON_THROW_ON_ERROR);
            $top = json_decode($text, true, flags: JSON_THROW_ON_ERROR);
        } catch (\JsonException $e) {
            throw new OverlayInvalidException('aim: overlay is not valid JSON: ' . $e->getMessage(), 0, $e);
        }
        if (!($probe instanceof \stdClass) || !is_array($top)) {
            throw new OverlayInvalidException('aim: overlay top level must be an object keyed by provider id');
        }
        $raw = [];
        foreach ($top as $key => $p) {
            $key = (string) $key;
            $pp = ((array) $probe)[$key] ?? null;
            if ($p === null) {
                continue;
            }
            if (!($pp instanceof \stdClass) || !is_array($p)) {
                throw new OverlayInvalidException("aim: provider \"$key\" must be an object");
            }
            if (isset($p['id']) && is_string($p['id']) && $p['id'] !== '' && $p['id'] !== $key) {
                throw new OverlayInvalidException("aim: provider map key \"$key\" != provider id \"{$p['id']}\"");
            }
            $models = $p['models'] ?? null;
            if ($models !== null) {
                $mp = ((array) $pp)['models'] ?? null;
                if (!($mp instanceof \stdClass) || !is_array($models)) {
                    throw new OverlayInvalidException("aim: provider \"$key\": models must be an object keyed by model id");
                }
                $kept = [];
                foreach ($models as $mkey => $m) {
                    $mkey = (string) $mkey;
                    if ($m === null) {
                        continue;
                    }
                    $mm = ((array) $mp)[$mkey] ?? null;
                    if (!($mm instanceof \stdClass) || !is_array($m)) {
                        throw new OverlayInvalidException("aim: model \"$key/$mkey\" must be an object");
                    }
                    if (isset($m['id']) && is_string($m['id']) && $m['id'] !== '' && $m['id'] !== $mkey) {
                        throw new OverlayInvalidException("aim: model map key \"$key/$mkey\" != model id \"{$m['id']}\"");
                    }
                    $kept[$mkey] = $m;
                }
                $p['models'] = $kept;
            }
            $raw[$key] = $p;
        }
        $out = ModelsDevSource::decode($raw);
        foreach ($out as $pid => $provider) {
            if ($provider->name === '') {
                $provider->name = (string) $pid;
            }
            foreach ($provider->models as $mid => $model) {
                if ($model->name === '') {
                    $model->name = (string) $mid;
                }
            }
        }
        return $out;
    }

    /**
     * Return the catalog with the overlay merged in; neither input is
     * modified.
     *
     * @param array<string, Provider> $catalog
     * @param array<string, Provider> $overlay
     * @return array{0: array<string, Provider>, 1: array{providers: list<string>, models: list<string>}}
     */
    public static function merge(array $catalog, array $overlay): array
    {
        $merged = $catalog;
        $providers = [];
        $models = [];
        foreach ($overlay as $pid => $op) {
            $pid = (string) $pid;
            $providers[] = $pid;
            foreach (array_keys($op->models) as $mid) {
                $models[] = $pid . '/' . $mid;
            }
            if (!isset($catalog[$pid])) {
                $merged[$pid] = $op;
                continue;
            }
            $cp = $catalog[$pid];
            $next = new Provider(
                id: $cp->id,
                name: $cp->name,
                doc: $cp->doc,
                api: $cp->api,
                npm: $cp->npm,
                env: $cp->env,
                models: $cp->models,
            );
            foreach ($op->models as $mid => $m) {
                $next->models[$mid] = $m;
            }
            $merged[$pid] = $next;
        }
        sort($providers);
        sort($models);
        return [$merged, ['providers' => $providers, 'models' => $models]];
    }
}
