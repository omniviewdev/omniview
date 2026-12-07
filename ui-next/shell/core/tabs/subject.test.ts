import { describe, expect, it } from 'vitest';
import { faceOf, keepVisual, savedFace } from './face';
import { normaliseSubject, SUBJECT_LIMITS, sameSubject } from './subject';
import { boot, dest, doneId, type FixturePlugin } from './testing';
import type { Route, VisualSubject } from './types';

// What a tab or a session is about, for its glyph: data from a plugin's description or from a saved session, so it is bounded, one line, closed and frozen. A member that is not valid costs the subject that member and no more:
// the tab then draws its own glyph, which is what a surface with no key always drew.

const ROUTE: Route = { plugin: 'acme', contribution: 'item', params: { name: 'worker' } };
const KEY = 'res:["omniview.address.v1","acme","north","acme:/items",[["scope","default"]],"orders-api"]';

describe('normaliseSubject', () => {
  it('keeps the three members it knows, trimmed, frozen and in one order, and nothing else', () => {
    const subject = normaliseSubject({ fallback: ' box ', type: 'type:acme/acme:/items', visual: 'res:a', extra: 'leaks' });
    expect(subject).toEqual({ visual: 'res:a', type: 'type:acme/acme:/items', fallback: 'box' });
    expect(Object.keys(subject ?? {})).toEqual(['visual', 'type', 'fallback']);
    expect(Object.isFrozen(subject)).toBe(true);
  });

  it('drops a member that is not a line within its bound and keeps the others', () => {
    const subject = normaliseSubject({ visual: `res:${'x'.repeat(SUBJECT_LIMITS.key)}`, type: 'type:p/t', fallback: 'bo\nx' });
    expect(subject).toEqual({ type: 'type:p/t' });
    expect(normaliseSubject({ visual: KEY, type: 7, fallback: '' })).toEqual({ visual: KEY });
  });

  it('cuts a key at 4096 bytes of UTF-8, as the host does, and not at 4096 characters: a key of wide characters is over it with far fewer', () => {
    const visual = (text: string) => normaliseSubject({ visual: `res:${text}` })?.visual;
    // 4 bytes of `res:` and 2,046 two-byte characters are exactly 4096 bytes; one more character is over.
    expect(visual('é'.repeat(2046))).toHaveLength(2050);
    expect(visual('é'.repeat(2047))).toBeUndefined();
    // Three-byte characters and four-byte ones (a surrogate pair is one character of four bytes).
    expect(visual('日'.repeat(1364))).toBeDefined();
    expect(visual('日'.repeat(1365))).toBeUndefined();
    expect(visual('😀'.repeat(1023))).toBeDefined();
    expect(visual('😀'.repeat(1024))).toBeUndefined();
    expect(visual('x'.repeat(4092))).toHaveLength(4096);
    expect(visual('x'.repeat(4093))).toBeUndefined();
  });

  it('is nothing for what is not an object and for a subject that holds nothing', () => {
    for (const input of [undefined, null, 'res:a', 4, ['res:a'], {}, { visual: '  ', type: null }]) {
      expect(normaliseSubject(input)).toBeUndefined();
    }
  });

  it('compares by member, so a face described again with the same subject is the face it was', () => {
    expect(sameSubject(normaliseSubject({ visual: 'res:a' }), normaliseSubject({ visual: 'res:a' }))).toBe(true);
    expect(sameSubject(normaliseSubject({ visual: 'res:a' }), normaliseSubject({ visual: 'res:b' }))).toBe(false);
    expect(sameSubject(undefined, normaliseSubject({ fallback: 'box' }))).toBe(false);
    expect(sameSubject(undefined, undefined)).toBe(true);
  });
});

describe('a face with a subject', () => {
  it('carries what the plugin said the page is about, and none when it said nothing or said it badly', () => {
    expect(faceOf(ROUTE, { title: 'worker', icon: 'box', subject: { visual: 'res:a', fallback: 'server' } }).subject).toEqual({ visual: 'res:a', fallback: 'server' });
    expect(faceOf(ROUTE, { title: 'worker', icon: 'box' })).not.toHaveProperty('subject');
    const hostile: unknown = { visual: 3 };
    expect(faceOf(ROUTE, { title: 'worker', icon: 'box', subject: hostile as VisualSubject })).not.toHaveProperty('subject');
  });

  it('is saved with the tab and comes back with it, repaired the same way', () => {
    const face = faceOf(ROUTE, { title: 'worker', icon: 'box', subject: { visual: 'res:a', type: 'type:p/t' } });
    const back = savedFace(JSON.parse(JSON.stringify(face)) as unknown, ROUTE);
    expect(back.subject).toEqual({ visual: 'res:a', type: 'type:p/t' });
    expect(savedFace({ ...face, subject: { visual: 'a\u0000b' } }, ROUTE)).not.toHaveProperty('subject');
  });
});

describe('a face described again for the same place', () => {
  const described = (subject: VisualSubject | undefined) => faceOf(ROUTE, { title: 'worker', icon: 'box', subject });

  it('keeps the resource\'s own key the tab had when the description carries the type alone, and takes the type and the glyph the plugin says now', () => {
    const now = keepVisual(described({ type: 'type:acme/items', fallback: 'box' }), described({ visual: 'res:a', type: 'type:acme/old', fallback: 'server' }));
    expect(now.subject).toEqual({ visual: 'res:a', type: 'type:acme/items', fallback: 'box' });
    expect(Object.isFrozen(now)).toBe(true);
  });

  it('says what the plugin says when it carries a key or no subject, or when the tab had no key to keep', () => {
    const held = described({ visual: 'res:a' });
    const withKey = described({ visual: 'res:b', type: 'type:acme/items' });
    expect(keepVisual(withKey, held)).toBe(withKey);
    const none = described(undefined);
    expect(keepVisual(none, held)).toBe(none);
    const typeOnly = described({ type: 'type:acme/items' });
    expect(keepVisual(typeOnly, described({ type: 'type:acme/old' }))).toBe(typeOnly);
  });
});

describe('a tab whose plugin describes its place again', () => {
  const plugin = (subject: VisualSubject): FixturePlugin => ({ id: 'acme', name: 'Acme', describe: () => ({ title: 'orders-api', icon: 'box', subject }) });

  it('keeps the resource\'s own key through the refresh: a page publishes it with its frame, and a frame is not saved with the tab', () => {
    const h = boot({ home: false });
    h.world.install(plugin({ visual: 'res:a', type: 'type:acme/old' }));
    const id = doneId(h.store.open(dest('acme', 'item'), { how: 'new' }));
    expect(h.state().tabs[id]?.face.subject).toEqual({ visual: 'res:a', type: 'type:acme/old' });

    h.world.install(plugin({ type: 'type:acme/items' }));
    h.world.changed();
    expect(h.state().tabs[id]?.face.subject).toEqual({ visual: 'res:a', type: 'type:acme/items' });
  });
});
