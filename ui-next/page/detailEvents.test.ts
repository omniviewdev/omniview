import { describe, expect, it, vi } from 'vitest';
import { readEvents } from './detailEvents';

const start = Date.UTC(2026, 11, 14, 9);
const release = { id: 'release', label: 'Release 42', startMs: start };
const read = { ...release, endMs: undefined, tone: 'info' };

describe('the events a view gives', () => {
  const revoked = (target: Record<string, unknown> | unknown[]) => {
    const { proxy, revoke } = Proxy.revocable(target, {});
    revoke();
    return proxy;
  };

  it.each([
    ['no id', { ...release, id: ' ' }],
    ['an id that is not text', { ...release, id: 7 }],
    ['no label', { ...release, label: '  ' }],
    ['a label that is not text', { ...release, label: { secret: true } }],
    ['no time', { ...release, startMs: undefined }],
    ['a time that no calendar holds', { ...release, startMs: 9e15 }],
    ['an end before its start', { ...release, endMs: start - 1 }],
    ['an end that is not a time', { ...release, endMs: Infinity }],
    ['nothing at all', null],
    ['data that throws when it is read', revoked({})],
  ])('leaves out one with %s, and keeps the good ones', (_name, bad) => {
    expect(readEvents([bad, { ...release, id: 'good' }])).toEqual([{ ...read, id: 'good' }]);
  });

  it('keeps the first of two with one id, and never runs a getter', () => {
    const getter = vi.fn(() => 'late');
    expect(
      readEvents([
        release,
        { ...release, label: 'Again' },
        Object.defineProperty({ ...release, id: 'got' }, 'label', {
          get: getter,
          enumerable: true,
        }),
      ]),
    ).toEqual([read]);
    expect(getter).not.toHaveBeenCalled();
  });

  it('is none for what is no list', () => {
    expect([undefined, null, 'events', { length: 1 }, revoked([])].map(readEvents)).toEqual([
      [],
      [],
      [],
      [],
      [],
    ]);
  });

  it('is info unless it says a tone the page knows, a moment when it ends as it starts, and has its words on one line of a bounded length', () => {
    const [warned, odd] = readEvents([
      { ...release, tone: 'warning', endMs: start + 1 },
      { ...release, id: 'b', tone: 'pink', endMs: start, label: `\n a\n b${'x'.repeat(5000)}` },
    ]);
    expect(warned).toEqual({ ...release, tone: 'warning', endMs: start + 1 });
    expect(odd).toMatchObject({
      tone: 'info',
      endMs: undefined,
      label: expect.stringMatching(/^a bx{124}…$/),
    });
  });
});
