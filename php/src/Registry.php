<?php

declare(strict_types=1);

namespace HopTop\Aim;

final class Registry
{
    /** @var array<string, Provider>|null */
    private ?array $catalog = null;

    /** Set after a load when an overlay file was found but is invalid. */
    public ?OverlayInvalidException $overlayError = null;

    /** @var array{providers: list<string>, models: list<string>}|null */
    public ?array $overlayResult = null;

    /**
     * @param string|null $overlay Local model overlay merged over the
     *   catalog: a file path, "default" (the XDG config file, honouring
     *   AIM_OVERLAY) or "off"/null. A missing explicit file throws
     *   OverlayNotFoundException on load; an invalid overlay never fails a
     *   load (see $overlayError).
     */
    public function __construct(
        private ?ModelsDevSource $source = null,
        private ?string $overlay = null,
    ) {
        $this->source ??= new ModelsDevSource();
    }

    /** @return list<Model> */
    public function models(Filter $filter): array
    {
        $catalog = $this->ensureLoaded();
        $out = [];
        $pids = array_keys($catalog);
        sort($pids);
        foreach ($pids as $pid) {
            if ($filter->provider !== '' && $filter->provider !== $pid) continue;
            $p = $catalog[$pid];
            $mids = array_keys($p->models);
            sort($mids);
            foreach ($mids as $mid) {
                $m = $p->models[$mid];
                if (self::matches($m, $filter)) $out[] = $m;
            }
        }
        return $out;
    }

    /** @return list<Provider> */
    public function providers(): array
    {
        $catalog = $this->ensureLoaded();
        $pids = array_keys($catalog);
        sort($pids);
        return array_map(fn($k) => $catalog[$k], $pids);
    }

    /** @return array<string, Provider> */
    private function ensureLoaded(): array
    {
        if ($this->catalog !== null) return $this->catalog;
        assert($this->source !== null);
        $this->catalog = $this->applyOverlay($this->source->fetch());
        return $this->catalog;
    }

    /**
     * @param array<string, Provider> $catalog
     * @return array<string, Provider>
     */
    private function applyOverlay(array $catalog): array
    {
        $this->overlayError = null;
        $this->overlayResult = null;
        $spec = $this->overlay;
        if ($spec === null || strtolower($spec) === Overlay::OFF) {
            return $catalog;
        }
        $explicit = true;
        if ($spec === 'default') {
            $env = getenv(Overlay::ENV);
            if (is_string($env) && $env !== '') {
                if (strtolower($env) === Overlay::OFF) {
                    return $catalog;
                }
                $spec = $env;
            } else {
                $spec = self::defaultOverlayPath();
                $explicit = false;
            }
        }
        if (!is_file($spec)) {
            if ($explicit) {
                throw new OverlayNotFoundException("aim: overlay not found: $spec");
            }
            return $catalog;
        }
        $body = @file_get_contents($spec);
        if ($body === false) {
            $this->overlayError = new OverlayInvalidException("aim: read $spec failed");
            return $catalog;
        }
        try {
            [$merged, $result] = Overlay::merge($catalog, Overlay::parse($body));
        } catch (OverlayInvalidException $e) {
            $this->overlayError = $e;
            return $catalog;
        }
        $this->overlayResult = $result;
        return $merged;
    }

    /** <config-home>/hop/aim/overlay.json (spec/xdg.md). */
    public static function defaultOverlayPath(): string
    {
        $xdg = getenv('XDG_CONFIG_HOME');
        if (is_string($xdg) && $xdg !== '') {
            $base = $xdg;
        } else {
            $home = (string) getenv('HOME');
            $base = PHP_OS_FAMILY === 'Darwin'
                ? $home . '/Library/Application Support'
                : (PHP_OS_FAMILY === 'Windows'
                    ? (string) (getenv('APPDATA') ?: $home . '\\AppData\\Roaming')
                    : $home . '/.config');
        }
        return $base . '/hop/aim/' . Overlay::FILE_NAME;
    }

    private static function matches(Model $m, Filter $f): bool
    {
        if ($f->family !== '' && $f->family !== $m->family) return false;
        if (!self::subset($f->input,  $m->modalities->input))  return false;
        if (!self::subset($f->output, $m->modalities->output)) return false;
        if ($f->toolCall         !== null && $f->toolCall         !== $m->toolCall)         return false;
        if ($f->reasoning        !== null && $f->reasoning        !== $m->reasoning)        return false;
        if ($f->openWeights      !== null && $f->openWeights      !== $m->openWeights)      return false;
        if ($f->structuredOutput !== null && $f->structuredOutput !== $m->structuredOutput) return false;
        if ($f->temperature      !== null && $f->temperature      !== $m->temperature)      return false;
        if ($f->query !== '' && !self::queryMatch($m, $f->query)) return false;
        return true;
    }

    /**
     * @param list<string> $need
     * @param list<string> $have
     */
    private static function subset(array $need, array $have): bool
    {
        foreach ($need as $n) {
            if (!in_array($n, $have, true)) return false;
        }
        return true;
    }

    private static function queryMatch(Model $m, string $q): bool
    {
        $q = strtolower($q);
        return str_contains(strtolower($m->id), $q) || str_contains(strtolower($m->name), $q);
    }
}
