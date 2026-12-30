import { test } from 'vitest';
import assert from 'node:assert/strict';
import {
  ContextManager,
  IdGenerator,
  formatTraceparent,
  parseTraceparent,
  ratioSampler,
} from '../traceContext';
import { FakeTime, seqRandom } from './fakes';

const SPEC = '00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01';

test('parses the spec example and round-trips', () => {
  const ctx = parseTraceparent(SPEC);
  assert.deepEqual(ctx, {
    traceId: '4bf92f3577b34da6a3ce929d0e0e4736',
    spanId: '00f067aa0ba902b7',
    sampled: true,
  });
  assert.equal(formatTraceparent(ctx), SPEC);
  assert.equal(parseTraceparent(SPEC.replace(/-01$/, '-00'))!.sampled, false);
  assert.equal(
    parseTraceparent(SPEC.replace(/-01$/, '-03'))!.sampled,
    true,
    'other flag bits ignored, sampled bit read',
  );
});

test('rejects what the spec says to ignore', () => {
  const bad = [
    undefined,
    42,
    '',
    SPEC.replace(/^00/, 'ff'), // forbidden version
    SPEC.replace('4bf92f3577b34da6a3ce929d0e0e4736', '0'.repeat(32)), // zero trace id
    SPEC.replace('00f067aa0ba902b7', '0'.repeat(16)), // zero span id
    SPEC.toUpperCase(), // uppercase hex
    SPEC + '-extra', // version 00 with a fifth field
    '00-4bf92f3577b34da6a3ce929d0e0e473-00f067aa0ba902b7-01', // short trace id
    '00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b-01', // short span id
    '00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-0g', // bad flags
  ];
  for (const b of bad) {
    assert.equal(parseTraceparent(b), undefined, String(b));
  }
});

test('accepts a future version with extra fields', () => {
  assert.ok(parseTraceparent(SPEC.replace(/^00/, '01') + '-whatever'));
});

test('ids are lowercase hex of the right length and never all zero', () => {
  let calls = 0;
  const zerosFirst = (out: Uint8Array) => {
    calls++;
    if (calls <= 2) {
      out.fill(0);
    } else {
      seqRandom(calls)(out);
    }
  };

  const ids = new IdGenerator(zerosFirst);
  const t = ids.traceId();
  assert.match(t, /^[0-9a-f]{32}$/);
  assert.notEqual(t, '0'.repeat(32));
  assert.ok(calls >= 3, 'regenerated after zero draws');
  const real = new IdGenerator();
  const seen = new Set<string>();
  for (let i = 0; i < 1000; i++) {
    seen.add(real.spanId());
  }

  assert.equal(seen.size, 1000);
  for (const s of seen) {
    assert.match(s, /^[0-9a-f]{16}$/);
  }
});

test('explicit stack nests and unwinds even on throw', () => {
  const time = new FakeTime();
  const cm = new ContextManager(() => time.now());
  const a = { traceId: 'a'.repeat(32), spanId: 'a'.repeat(16), sampled: true };
  const b = { traceId: 'a'.repeat(32), spanId: 'b'.repeat(16), sampled: true };
  assert.equal(cm.active(), undefined);
  cm.with(a, () => {
    assert.equal(cm.active()!.ctx, a);
    cm.with(b, () => {
      assert.equal(cm.active()!.ctx, b);
    });
    assert.equal(cm.active()!.ctx, a);
    assert.throws(() =>
      cm.with(b, () => {
        throw new Error('x');
      }),
    );
    assert.equal(cm.active()!.ctx, a);
  });
  assert.equal(cm.depth(), 0);
});

test('ambient context lasts for its window and yields to the stack', () => {
  const time = new FakeTime();
  const cm = new ContextManager(() => time.now());
  const amb = { traceId: 'c'.repeat(32), spanId: 'c'.repeat(16), sampled: true };
  const exp = { traceId: 'd'.repeat(32), spanId: 'd'.repeat(16), sampled: false };
  cm.setAmbient(amb, 1000);
  assert.deepEqual(cm.active(), { ctx: amb, via: 'ambient' });
  cm.with(exp, () => {
    assert.deepEqual(cm.active(), { ctx: exp, via: 'stack' });
  });
  time.advance(999);
  assert.ok(cm.active());
  time.advance(1);
  assert.equal(cm.active(), undefined, 'expired at the deadline');
});

test('bind carries the context across an async gap', async () => {
  const time = new FakeTime();
  const cm = new ContextManager(() => time.now());
  const a = { traceId: 'e'.repeat(32), spanId: 'e'.repeat(16), sampled: true };
  const seen = await cm.with(a, async () => {
    const later = cm.bind(() => cm.active()?.ctx);
    return new Promise((r) =>
      setImmediate(() => {
        r(later());
      }),
    );
  });
  assert.equal(seen, a);
});

test('ratio sampler bounds', () => {
  assert.equal(ratioSampler(1)(), true);
  assert.equal(ratioSampler(0)(), false);
  const s = ratioSampler(
    0.25,
    (() => {
      let i = 0;
      return () => (i++ % 4) / 4;
    })(),
  );
  const draws = Array.from({ length: 8 }, s);
  assert.equal(draws.filter(Boolean).length, 2);
});
