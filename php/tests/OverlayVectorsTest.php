<?php

declare(strict_types=1);

namespace HopTop\Aim\Tests;

use HopTop\Aim\Filter;
use HopTop\Aim\ModelsDevSource;
use HopTop\Aim\Overlay;
use HopTop\Aim\OverlayInvalidException;
use HopTop\Aim\OverlayNotFoundException;
use HopTop\Aim\Provider;
use HopTop\Aim\Registry;
use PHPUnit\Framework\TestCase;

final class OverlayVectorsTest extends TestCase
{
    private const FIXTURES = __DIR__ . '/../../spec/fixtures';

    /**
     * The overlay is kept as decoded objects and re-encoded verbatim: PHP
     * arrays cannot tell {} from [].
     *
     * @return iterable<string, array{0: string, 1: array<string, mixed>}>
     */
    public static function vectors(): iterable
    {
        $raw = file_get_contents(self::FIXTURES . '/overlay-vectors.json');
        self::assertIsString($raw);
        $file = json_decode($raw, false, flags: JSON_THROW_ON_ERROR);
        foreach ($file->cases as $case) {
            $expected = json_decode(json_encode($case->expected, JSON_THROW_ON_ERROR), true, flags: JSON_THROW_ON_ERROR);
            yield $case->description => [json_encode($case->overlay, JSON_THROW_ON_ERROR), $expected];
        }
    }

    /** @return array<string, Provider> */
    private static function catalog(): array
    {
        $raw = file_get_contents(self::FIXTURES . '/api-fixture.json');
        self::assertIsString($raw);
        return ModelsDevSource::decode(json_decode($raw, true, flags: JSON_THROW_ON_ERROR));
    }

    /**
     * @param array<string, Provider> $c
     * @return list<string>
     */
    private static function modelKeys(array $c): array
    {
        $out = [];
        foreach ($c as $pid => $p) {
            foreach (array_keys($p->models) as $mid) {
                $out[] = $pid . '/' . $mid;
            }
        }
        sort($out);
        return $out;
    }

    /** @param array<string, mixed> $exp */
    #[\PHPUnit\Framework\Attributes\DataProvider('vectors')]
    public function testVector(string $text, array $exp): void
    {
        if (!$exp['valid']) {
            $this->expectException(OverlayInvalidException::class);
            Overlay::parse($text);
            return;
        }
        $catalog = self::catalog();
        $before = self::modelKeys($catalog);
        [$merged, $res] = Overlay::merge($catalog, Overlay::parse($text));

        $providers = array_map('strval', array_keys($merged));
        sort($providers);
        $wantP = $exp['providers'];
        sort($wantP);
        $this->assertSame($wantP, $providers, 'providers');
        $wantM = $exp['models'];
        sort($wantM);
        $this->assertSame($wantM, self::modelKeys($merged), 'models');
        $wantO = $exp['overlay_models'];
        sort($wantO);
        $this->assertSame($wantO, $res['models'], 'overlay models');
        $this->assertSame($before, self::modelKeys($catalog), 'catalog must not be mutated');

        foreach ($exp['provider_fields'] ?? [] as $pid => $want) {
            $this->assertSame((string) $pid, $merged[$pid]->id);
            if (isset($want['name'])) {
                $this->assertSame($want['name'], $merged[$pid]->name, "$pid name");
            }
            if (isset($want['api'])) {
                $this->assertSame($want['api'], $merged[$pid]->api, "$pid api");
            }
        }
        foreach ($exp['model_fields'] ?? [] as $key => $want) {
            [$pid, $mid] = explode('/', (string) $key, 2);
            $m = $merged[$pid]->models[$mid];
            $this->assertSame($pid, $m->provider);
            $this->assertSame($mid, $m->id);
            if (array_key_exists('name', $want)) {
                $this->assertSame($want['name'], $m->name, "$key name");
            }
            if (array_key_exists('family', $want)) {
                $this->assertSame($want['family'], $m->family, "$key family");
            }
            if (array_key_exists('tool_call', $want)) {
                $this->assertSame($want['tool_call'], $m->toolCall, "$key tool_call");
            }
            if (array_key_exists('limit_context', $want)) {
                $this->assertSame($want['limit_context'], $m->limit->context, "$key context");
            }
        }
    }

    private static function registry(?string $overlay): Registry
    {
        $body = file_get_contents(self::FIXTURES . '/api-fixture.json');
        $mock = new \GuzzleHttp\Handler\MockHandler([new \GuzzleHttp\Psr7\Response(200, [], (string) $body)]);
        $client = new \GuzzleHttp\Client(['handler' => \GuzzleHttp\HandlerStack::create($mock)]);
        return new Registry(new ModelsDevSource(client: $client, url: 'http://fixture/api.json'), $overlay);
    }

    private static function tmpDir(): string
    {
        $d = sys_get_temp_dir() . '/aim-overlay-' . bin2hex(random_bytes(4));
        mkdir($d, 0o700, true);
        return $d;
    }

    public function testRegistryMergesOverlayFile(): void
    {
        $p = self::tmpDir() . '/overlay.json';
        file_put_contents($p, '{"m3":{"api":"http://127.0.0.1:1/v1","models":{"q":{"tool_call":true}}}}');
        $reg = self::registry($p);
        $ids = array_map(fn($m) => "{$m->provider}/{$m->id}", $reg->models(new Filter()));
        $this->assertContains('m3/q', $ids);
        $this->assertSame(['m3/q'], $reg->overlayResult['models'] ?? null);
        $this->assertNull($reg->overlayError);
    }

    public function testInvalidOverlayKeepsCatalog(): void
    {
        $p = self::tmpDir() . '/overlay.json';
        file_put_contents($p, '[]');
        $reg = self::registry($p);
        $this->assertCount(5, $reg->models(new Filter()));
        $this->assertInstanceOf(OverlayInvalidException::class, $reg->overlayError);
    }

    public function testExplicitMissingOverlayThrows(): void
    {
        $this->expectException(OverlayNotFoundException::class);
        self::registry(self::tmpDir() . '/nope.json')->models(new Filter());
    }

    public function testNoOverlayIsPureCatalog(): void
    {
        $this->assertCount(5, self::registry(null)->models(new Filter()));
    }
}
