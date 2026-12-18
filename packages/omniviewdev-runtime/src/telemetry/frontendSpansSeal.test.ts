import { beforeEach, describe, expect, it, vi } from 'vitest';

// The seal cannot be undone, so each test loads a fresh copy of the module.
async function fresh() {
  vi.resetModules();
  return import('./frontendSpans');
}

describe('sealed frontend span recorder', () => {
  beforeEach(() => {
    vi.resetModules();
  });

  it('keeps the host recorder when a plugin clears or replaces it after the seal, and counts each attempt', async () => {
    const m = await fresh();
    const seen: string[] = [];
    const attempts: string[] = [];
    m.setFrontendSpanRecorder((name) => seen.push(name));
    m.sealFrontendSpanRecorder((a) => attempts.push(a));

    m.setFrontendSpanRecorder(null);
    m.setFrontendSpanRecorder(() => seen.push('stolen'));
    m.recordFrontendSpan('frontend.resource.call', { operation: 'get' }, 0, 1, false);

    expect(seen).toEqual(['frontend.resource.call']);
    expect(attempts).toEqual(['clear', 'replace']);
  });

  it('lets the host change the recorder before the seal and ignores a second seal', async () => {
    const m = await fresh();
    const seen: string[] = [];
    const first: string[] = [];
    const second: string[] = [];
    m.setFrontendSpanRecorder(() => seen.push('a'));
    m.setFrontendSpanRecorder((name) => seen.push(name));
    m.sealFrontendSpanRecorder((a) => first.push(a));
    m.sealFrontendSpanRecorder((a) => second.push(a));
    m.setFrontendSpanRecorder(null);
    m.recordFrontendSpan('frontend.resource.call', {}, 0, 1, false);
    expect(seen).toEqual(['frontend.resource.call']);
    expect(first).toEqual(['clear']);
    expect(second).toEqual([]);
  });

  it('never throws at a plugin whose attempt the hook cannot take', async () => {
    const m = await fresh();
    m.sealFrontendSpanRecorder(() => {
      throw new Error('hook');
    });
    expect(() => {
      m.setFrontendSpanRecorder(null);
    }).not.toThrow();
  });

  it('counts the attempt of the plugin-facing stub through the same hook', async () => {
    const m = await fresh();
    const attempts: string[] = [];
    m.sealFrontendSpanRecorder((a) => attempts.push(a));
    m.reportFrontendRecorderAttempt('clear');
    expect(attempts).toEqual(['clear']);
  });
});
