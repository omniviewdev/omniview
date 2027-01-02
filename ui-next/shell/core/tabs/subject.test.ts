import { describe, expect, it } from 'vitest';
import { faceOf, keepSaid, savedFace } from './face';
import { normaliseSubject, SUBJECT_LIMITS, sameSubject } from './subject';
import { restoreTabs, serialise } from './persist';
import { identities } from './identity';
import { boot, dest, doneId, type FixturePlugin } from './testing';
import type { Route, VisualSubject } from './types';

// What a tab or a session is about, for its glyph: data from a plugin's description or from a saved session, so it is bounded, one line, closed and frozen. A member that is not valid costs the subject that member and no more:
// the tab then draws its own glyph, which is what a surface with no key always drew.

const ROUTE: Route = { plugin: 'acme', contribution: 'item', params: { name: 'worker' } };
const KEY =
  'res:["omniview.address.v1","acme","north","acme:/items",[["scope","default"]],"orders-api"]';

describe('normaliseSubject', () => {
  it('keeps the three members it knows, trimmed, frozen and in one order, and nothing else', () => {
    const subject = normaliseSubject({
      fallback: ' box ',
      type: 'type:acme/acme:/items',
      visual: 'res:a',
      extra: 'leaks',
    });
    expect(subject).toEqual({ visual: 'res:a', type: 'type:acme/acme:/items', fallback: 'box' });
    expect(Object.keys(subject ?? {})).toEqual(['visual', 'type', 'fallback']);
    expect(Object.isFrozen(subject)).toBe(true);
  });

  it('keeps the identity of a connection, checked and frozen, and tells two apart by it', () => {
    const identity = { visual: ' conn:acme/north ', name: 'north', extra: 'leaks' };
    const subject = normaliseSubject({ identity });
    expect(subject).toEqual({ identity: { visual: 'conn:acme/north', name: 'north' } });
    expect(Object.isFrozen(subject?.identity)).toBe(true);
    for (const wrong of [
      'conn:acme/north',
      { visual: 'conn:acme/north' },
      { visual: 'conn:a\nb', name: 'north' },
      { visual: 'conn:acme/north', name: 7 },
    ]) {
      expect(normaliseSubject({ identity: wrong, type: 'type:p/t' })).toEqual({ type: 'type:p/t' });
    }

    expect(sameSubject(subject, normaliseSubject({ identity }))).toBe(true);
    for (const other of [
      { visual: 'conn:acme/south', name: 'north' },
      { visual: 'conn:acme/north', name: 'South' },
    ]) {
      expect(sameSubject(subject, normaliseSubject({ identity: other }))).toBe(false);
    }

    expect(sameSubject(subject, normaliseSubject({ visual: 'conn:acme/north' }))).toBe(false);
  });

  it('drops a member that is not a line within its bound and keeps the others', () => {
    const subject = normaliseSubject({
      visual: `res:${'x'.repeat(SUBJECT_LIMITS.key)}`,
      type: 'type:p/t',
      fallback: 'bo\nx',
    });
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
    for (const input of [
      undefined,
      null,
      'res:a',
      4,
      ['res:a'],
      {},
      { visual: '  ', type: null },
    ]) {
      expect(normaliseSubject(input)).toBeUndefined();
    }
  });

  it('compares by member, so a face described again with the same subject is the face it was', () => {
    expect(
      sameSubject(normaliseSubject({ visual: 'res:a' }), normaliseSubject({ visual: 'res:a' })),
    ).toBe(true);
    expect(
      sameSubject(normaliseSubject({ visual: 'res:a' }), normaliseSubject({ visual: 'res:b' })),
    ).toBe(false);
    expect(sameSubject(undefined, normaliseSubject({ fallback: 'box' }))).toBe(false);
    expect(sameSubject(undefined, undefined)).toBe(true);
  });
});

describe('a face with a subject', () => {
  it('carries what the plugin said the page is about, and none when it said nothing or said it badly', () => {
    expect(
      faceOf(ROUTE, {
        title: 'worker',
        icon: 'box',
        subject: { visual: 'res:a', fallback: 'server' },
      }).subject,
    ).toEqual({ visual: 'res:a', fallback: 'server' });
    expect(faceOf(ROUTE, { title: 'worker', icon: 'box' })).not.toHaveProperty('subject');
    const hostile: unknown = { visual: 3 };
    expect(
      faceOf(ROUTE, { title: 'worker', icon: 'box', subject: hostile as VisualSubject }),
    ).not.toHaveProperty('subject');
  });

  it('is saved with the tab and comes back with it, repaired the same way', () => {
    const face = faceOf(ROUTE, {
      title: 'worker',
      icon: 'box',
      subject: { visual: 'res:a', type: 'type:p/t' },
    });
    const back = savedFace(JSON.parse(JSON.stringify(face)) as unknown, ROUTE);
    expect(back.subject).toEqual({ visual: 'res:a', type: 'type:p/t' });
    expect(savedFace({ ...face, subject: { visual: 'a\u0000b' } }, ROUTE)).not.toHaveProperty(
      'subject',
    );
  });
});

describe('a face described again for the same place', () => {
  const described = (subject: VisualSubject | undefined) =>
    faceOf(ROUTE, { title: 'worker', icon: 'box', subject });

  it("keeps the resource's own key the tab had when the description carries the type alone, and takes the type and the glyph the plugin says now", () => {
    const now = keepSaid(
      described({ type: 'type:acme/items', fallback: 'box' }),
      described({ visual: 'res:a', type: 'type:acme/old', fallback: 'server' }),
    );
    expect(now.subject).toEqual({ visual: 'res:a', type: 'type:acme/items', fallback: 'box' });
    expect(Object.isFrozen(now)).toBe(true);
  });

  it('keeps the name its page gave the object, until the page says that it gives none', () => {
    const at = (named: string | undefined, title = 'z-0f1e · Zone', leaf = 'z-0f1e') =>
      faceOf(ROUTE, {
        title,
        icon: 'globe',
        path: ['Acme', leaf],
        facets: ['north'],
        named,
        context: { resource: { kind: 'Zone', name: leaf } },
      });
    const held = at('acme.example', 'acme.example · Zone', 'acme.example');

    const now = keepSaid(at(undefined), savedFace(JSON.parse(JSON.stringify(held)), ROUTE));
    expect(now).toMatchObject({ title: 'acme.example · Zone', named: 'acme.example' });
    expect(now.path.at(-1)?.label).toBe('acme.example');
    expect(now.facets).toEqual(['z-0f1e', 'north']);

    const failed = faceOf(ROUTE, { title: 'Acme', icon: 'status-error', path: ['Acme'] });
    expect(keepSaid(failed, held)).toBe(failed);
    expect(keepSaid(at(undefined, 'z-0f1e · Domain'), held).title).toBe('acme.example · Domain');

    const none = at('');
    expect(keepSaid(none, held)).toBe(none);
    expect(keepSaid(at(undefined), none).title).toBe('z-0f1e · Zone');
  });

  it('says what the plugin says when it carries a key or no subject, or when the tab had no key to keep', () => {
    const held = described({ visual: 'res:a' });
    const withKey = described({ visual: 'res:b', type: 'type:acme/items' });
    expect(keepSaid(withKey, held)).toBe(withKey);
    const none = described(undefined);
    expect(keepSaid(none, held)).toBe(none);
    const typeOnly = described({ type: 'type:acme/items' });
    expect(keepSaid(typeOnly, described({ type: 'type:acme/old' }))).toBe(typeOnly);
  });
});

describe('a tab whose plugin describes its place again', () => {
  const plugin = (subject: VisualSubject): FixturePlugin => ({
    id: 'acme',
    name: 'Acme',
    describe: () => ({ title: 'orders-api', icon: 'box', subject }),
  });

  it("keeps the resource's own key through the refresh: a page publishes it with its frame, and a frame is not saved with the tab", () => {
    const h = boot({ home: false });
    h.world.install(plugin({ visual: 'res:a', type: 'type:acme/old' }));
    const id = doneId(h.store.open(dest('acme', 'item'), { how: 'new' }));
    expect(h.state().tabs[id]?.face.subject).toEqual({ visual: 'res:a', type: 'type:acme/old' });

    h.world.install(plugin({ type: 'type:acme/items' }));
    h.world.changed();
    expect(h.state().tabs[id]?.face.subject).toEqual({ visual: 'res:a', type: 'type:acme/items' });
  });
});

// Two pages of one name from two places: their addresses tell them apart by an id, and the page says it in words.
describe('what a page says to tell it from another', () => {
  const textOf = (value: unknown) => (typeof value === 'string' ? value : '');
  type Words = Readonly<Record<string, string | undefined>>;
  const plugin = (words: Words): FixturePlugin => ({
    id: 'acme',
    name: 'Acme',
    describe: ({ params }) => {
      const from = textOf(params.from);
      return { title: 'redis', icon: 'box', facets: [from], qualifier: words[from] };
    },
  });
  const labels = (state: Parameters<typeof identities>[0]) =>
    state.order.map((id) => identities(state, undefined).get(id)?.identity.label);
  const said: Words = { 'repo:one': 'Bitnami', 'repo:two': 'Mine' };

  function two(words: Words = said) {
    const h = boot({ home: false });
    h.world.install(plugin(words));
    const ids = ['repo:one', 'repo:two'].map((from) =>
      doneId(h.store.open(dest('acme', 'item', { from }), { how: 'new' })),
    );
    return { ...h, ids };
  }

  it('stands in the qualifier and never in the title, and the id of the address where a page says nothing or the same', () => {
    const h = two();
    expect(labels(h.state())).toEqual(['redis · Bitnami', 'redis · Mine']);
    expect(h.titles()).toEqual(['redis', 'redis']);
    expect(labels(two({}).state())).toEqual(['redis · repo:one', 'redis · repo:two']);
    // The words of one are never compared with an id of the other: they differ also where both are from one place.
    expect(labels(two({ 'repo:one': 'Bitnami' }).state())).toEqual([
      'redis · repo:one',
      'redis · repo:two',
    ]);
    expect(labels(two({ 'repo:one': 'Bitnami', 'repo:two': 'Bitnami' }).state())).toEqual([
      'redis · repo:one',
      'redis · repo:two',
    ]);
  });

  it('is kept while the page has not said it again: described again, restored, reopened, copied and moved to another window', () => {
    const h = two();
    h.world.install(plugin({}));
    h.world.changed();
    expect(labels(h.state())).toEqual(['redis · Bitnami', 'redis · Mine']);

    const saved = JSON.parse(JSON.stringify(serialise(h.state()))) as ReturnType<typeof serialise>;
    const back = restoreTabs(saved, { contributions: h.world.contributions });
    expect(back.ok && labels(back.state)).toEqual(['redis · Bitnami', 'redis · Mine']);

    h.store.close(h.ids[0] ?? '');
    h.store.reopen();
    expect(labels(h.state())).toEqual(['redis · Bitnami', 'redis · Mine']);
    h.store.duplicate(h.ids[0] ?? '');
    expect(labels(h.state())).toEqual(['redis · Bitnami', 'redis · Bitnami', 'redis · Mine']);

    const other = boot({ home: false });
    other.world.install(plugin({}));
    saved.tabs.forEach((tab) => {
      other.store.adopt(tab);
    });
    expect(labels(other.state())).toEqual(['redis · Bitnami', 'redis · Mine']);
  });

  it('tells two pages of one place apart by where they are open, also while one has not said its words', () => {
    const h = boot({ home: false });
    let quiet = 'staging';
    h.world.install({
      id: 'acme',
      name: 'Acme',
      describe: ({ params }) => ({
        title: 'redis',
        icon: 'box',
        scope: { id: textOf(params.at), label: textOf(params.at) },
        facets: ['repo:one', textOf(params.at)],
        qualifier: params.at === quiet ? undefined : 'production mirror',
      }),
    });
    ['prod', 'staging'].forEach((at) => h.store.open(dest('acme', 'item', { at }), { how: 'new' }));
    expect(labels(h.state())).toEqual(['redis · prod', 'redis · staging']);
    quiet = '';
    h.world.changed();
    expect(labels(h.state())).toEqual(['redis · prod', 'redis · staging']);
  });

  it('joins the words with where the tab is open, without the id between them that tells nothing more', () => {
    const h = boot({ home: false });
    h.world.install({
      id: 'acme',
      name: 'Acme',
      describe: ({ params }) => ({
        title: 'redis',
        icon: 'box',
        facets: [`repo:${textOf(params.from)}`, textOf(params.at)],
        qualifier: textOf(params.from),
      }),
    });
    [
      ['lab', 'prod'],
      ['lab', 'staging'],
      ['mine', 'prod'],
    ].forEach(([from = '', at = '']) =>
      h.store.open(dest('acme', 'item', { from, at }), { how: 'new' }),
    );
    expect(labels(h.state())).toEqual([
      'redis · lab · prod',
      'redis · lab · staging',
      'redis · mine · prod',
    ]);
  });

  it('does not take the place of the scope in the accessible name', () => {
    const h = boot({ home: false });
    h.world.install({
      id: 'acme',
      name: 'Acme',
      describe: ({ params }) => ({
        title: 'redis',
        icon: 'box',
        scope: { id: 'prod', label: 'prod' },
        facets: [],
        qualifier: textOf(params.from),
      }),
    });
    ['production mirror', 'Mine'].forEach((from) =>
      h.store.open(dest('acme', 'item', { from }), { how: 'new' }),
    );
    expect(
      h.state().order.map((id) => identities(h.state(), undefined).get(id)?.identity.name),
    ).toEqual(['redis, prod, production mirror', 'redis, prod, Mine']);
  });

  it('goes when the page says that it has none, and is bounded', () => {
    const h = two();
    h.world.install(plugin({ ...said, 'repo:one': '' }));
    h.world.changed();
    expect(labels(h.state())).toEqual(['redis · repo:one', 'redis · repo:two']);
    expect(faceOf(ROUTE, { title: 'redis', qualifier: 'x'.repeat(500) }).qualifier).toHaveLength(
      80,
    );
  });
});
