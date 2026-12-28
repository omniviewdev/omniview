import { describe, expect, it } from 'vitest';
import { DEFAULT_SELECTION, type LogSourceSelection } from './catalog';
import type { LogSourceListing } from './feed';
import {
  fixedSelection,
  grownKnown,
  hiddenIds,
  KNOWN_MAX,
  shownIds,
  type KnownSources,
  type ViewInput,
} from './shown';

// Which sources of a session the view shows, and whose lines it does not draw, as plain functions (LOGS-MS S4b): what the view remembers of the sources the feed listed, the sources the strip shows as on, and the ones the view
// hides. A feed that has calls to choose its sources with has the selection decide; the view's own filter, for a feed that has none and for a session that is over, is a selection of its own. No word of what a source is.

const listed = (id: string, patch: Partial<LogSourceListing> = {}): LogSourceListing => ({
  id,
  label: id,
  labels: { part: id.split('/')[1] ?? '' },
  state: 'streaming',
  selected: true,
  ...patch,
});
const remembered = (...ids: string[]): KnownSources =>
  new Map(
    ids.map((id) => [id, { label: id, labels: { part: id.split('/')[1] ?? '' }, removed: false }]),
  );

const input = (patch: Partial<ViewInput> = {}): ViewInput => ({
  listing: [],
  known: new Map(),
  live: true,
  selection: DEFAULT_SELECTION,
  overlay: new Map(),
  reader: new Set(),
  view: DEFAULT_SELECTION,
  ...patch,
});
const hiddenOf = (given: ViewInput): string[] => [...hiddenIds(given, shownIds(given))].sort();
const shownOf = (given: ViewInput): string[] => [...shownIds(given)].sort();

describe('what the view remembers of the sources the feed listed', () => {
  it('is each source with the name the feed gave it and its values of the dimensions, and the same map while the listing adds and changes nothing', () => {
    const first = grownKnown(new Map(), [listed('a/app'), listed('b/app', { label: '' })]);
    expect([...first]).toEqual([
      ['a/app', { label: 'a/app', labels: { part: 'app' }, removed: false }],
      ['b/app', { label: 'b/app', labels: { part: 'app' }, removed: false }],
    ]);
    expect(grownKnown(first, [listed('b/app', { label: '' }), listed('a/app')])).toBe(first);
    expect(grownKnown(first, [])).toBe(first);
  });

  it('keeps the name of a source the feed does not name as its id, and follows a name and values that change, as one new map in which the source keeps its place', () => {
    const first = grownKnown(new Map(), [listed('a/app'), listed('b/app')]);
    const next = grownKnown(first, [
      listed('a/app', { label: 'the app', labels: { part: 'main' } }),
    ]);
    expect(next).not.toBe(first);
    expect([...next.keys()]).toEqual(['a/app', 'b/app']);
    expect(next.get('a/app')).toEqual({
      label: 'the app',
      labels: { part: 'main' },
      removed: false,
    });
    expect(first.get('a/app')).toEqual({ label: 'a/app', labels: { part: 'app' }, removed: false });
  });

  it('notes that a source is gone from the catalog, and that it came back', () => {
    const first = grownKnown(new Map(), [listed('a/app', { state: 'removed', selected: false })]);
    expect(first.get('a/app')?.removed).toBe(true);
    const back = grownKnown(first, [listed('a/app')]);
    expect(back.get('a/app')?.removed).toBe(false);
  });

  it('is bounded: past a thousand sources it forgets the oldest of the ones the feed does not list, and never one that it lists', () => {
    const ids = Array.from({ length: KNOWN_MAX }, (_, index) => `s${String(index)}/app`);
    const full = grownKnown(
      new Map(),
      ids.map((id) => listed(id)),
    );
    expect(full.size).toBe(KNOWN_MAX);
    const next = grownKnown(full, [listed('new-1/app'), listed('new-2/app'), listed('s999/app')]);
    expect(next.size).toBe(KNOWN_MAX);
    expect(next.has('s0/app')).toBe(false);
    expect(next.has('s1/app')).toBe(false);
    expect(next.has('s2/app')).toBe(true);
    expect(next.has('s999/app')).toBe(true);
    expect(next.has('new-1/app')).toBe(true);
    expect(next.has('new-2/app')).toBe(true);
    const beyond = grownKnown(
      new Map(),
      Array.from({ length: KNOWN_MAX + 5 }, (_, index) => listed(`t${String(index)}/app`)),
    );
    expect(beyond.size).toBe(KNOWN_MAX + 5);
  });
});

describe('a fixed selection of the sources a view shows', () => {
  it('names them and nothing else: no rule, no exclusion', () => {
    expect(fixedSelection(['a', 'b'])).toEqual({ rules: [], include: ['a', 'b'], exclude: [] });
    expect(fixedSelection([])).toEqual({ rules: [], include: [], exclude: [] });
  });
});

describe('the sources the strip shows as on, for a feed that chooses its sources with calls', () => {
  it('are the ones the feed says the selection takes, and a source that is only known is not one of them', () => {
    const given = input({
      listing: [
        listed('a/app'),
        listed('b/app', { state: 'available', selected: false }),
        listed('c/app', { state: 'waiting', selected: true }),
      ],
    });
    expect(shownOf(given)).toEqual(['a/app', 'c/app']);
  });

  it('show what the person turned on and off before they show what the feed says', () => {
    const given = input({
      listing: [listed('a/app'), listed('b/app', { state: 'available', selected: false })],
      overlay: new Map([
        ['a/app', false],
        ['b/app', true],
      ]),
    });
    expect(shownOf(given)).toEqual(['b/app']);
  });

  it('are on for a source that is gone from the catalog until the reader hides it: what it wrote is still in the log', () => {
    const gone = listed('b/app', { state: 'removed', selected: false });
    expect(shownOf(input({ listing: [listed('a/app'), gone] }))).toEqual(['a/app', 'b/app']);
    expect(
      shownOf(input({ listing: [listed('a/app'), gone], reader: new Set(['b/app']) })),
    ).toEqual(['a/app']);
  });
});

describe('the sources whose lines the view does not draw, for a feed that chooses its sources with calls', () => {
  it('are the listed sources that are not on, and a source that is gone from the catalog that the reader hid', () => {
    const given = input({
      listing: [
        listed('a/app'),
        listed('b/app', { state: 'available', selected: false }),
        listed('c/app', { state: 'removed', selected: false }),
        listed('d/app', { state: 'removed', selected: false }),
      ],
      reader: new Set(['c/app']),
    });
    expect(hiddenOf(given)).toEqual(['b/app', 'c/app']);
  });

  it('does not hide a source that the feed does not list any more while the selection still takes it: a catalog of four hundred lists a window, and a source that left it is not turned off', () => {
    const given = input({
      listing: [listed('w1/app'), listed('w3/app')],
      known: remembered('w1/app', 'w2/app', 'w3/app'),
    });
    expect(hiddenOf(given)).toEqual([]);
  });

  it('hides it when the selection leaves it out: it is in the exclusions, or the selection is fixed and does not name it', () => {
    const known = remembered('w1/app', 'w2/app', 'w3/app');
    const listing = [listed('w1/app'), listed('w3/app')];
    expect(
      hiddenOf(
        input({
          listing,
          known,
          selection: { rules: [{ defaultsOnly: true }], include: [], exclude: ['w2/app'] },
        }),
      ),
    ).toEqual(['w2/app']);
    expect(
      hiddenOf(
        input({
          listing,
          known,
          selection: { rules: [], include: ['w1/app', 'w3/app'], exclude: [] },
        }),
      ),
    ).toEqual(['w2/app']);
    expect(
      hiddenOf(
        input({
          listing,
          known,
          selection: { rules: [], include: ['w1/app', 'w2/app', 'w3/app'], exclude: [] },
        }),
      ),
    ).toEqual([]);
    expect(
      hiddenOf(input({ listing, known, selection: { rules: [], include: [], exclude: [] } })),
    ).toEqual(['w2/app']);
  });

  it('hides it when a rule of the selection that is not the default does not match what the view remembers of it: a search that was applied leaves the sources it does not match out', () => {
    const known: KnownSources = new Map([
      ['w1/app', { label: 'worker one', labels: { part: 'app' }, removed: false }],
      ['w2/proxy', { label: 'worker two', labels: { part: 'proxy' }, removed: false }],
    ]);
    const text: LogSourceSelection = { rules: [{ text: 'one' }], include: [], exclude: [] };
    expect(hiddenOf(input({ listing: [], known, selection: text }))).toEqual(['w2/proxy']);
    const where: LogSourceSelection = {
      rules: [{ where: [{ key: 'part', values: ['app'] }] }],
      include: [],
      exclude: [],
    };
    expect(hiddenOf(input({ listing: [], known, selection: where }))).toEqual(['w2/proxy']);
    const pinned: LogSourceSelection = {
      rules: [{ text: 'one' }],
      include: ['w2/proxy'],
      exclude: [],
    };
    expect(hiddenOf(input({ listing: [], known, selection: pinned }))).toEqual([]);
  });

  it('keeps the lines of a source that was gone from the catalog and is forgotten: the feed forgets removed sources past a thousand, and what they wrote is still in the log', () => {
    const known: KnownSources = new Map([
      ['w2/app', { label: 'w2/app', labels: undefined, removed: true }],
    ]);
    expect(
      hiddenOf(
        input({
          listing: [listed('w1/app')],
          known,
          selection: { rules: [], include: ['w1/app'], exclude: [] },
        }),
      ),
    ).toEqual([]);
    expect(
      hiddenOf(input({ listing: [listed('w1/app')], known, reader: new Set(['w2/app']) })),
    ).toEqual(['w2/app']);
  });

  it('is shown or not as the selection says for a source that the reader hid while it was gone and that came back to the catalog: it is not gone any more', () => {
    const back = listed('b/app');
    expect(
      hiddenOf(
        input({
          listing: [listed('a/app'), back],
          known: remembered('a/app', 'b/app'),
          reader: new Set(['b/app']),
        }),
      ),
    ).toEqual([]);
    const off = listed('b/app', { state: 'available', selected: false });
    expect(
      hiddenOf(
        input({
          listing: [listed('a/app'), off],
          known: remembered('a/app', 'b/app'),
          reader: new Set(['b/app']),
        }),
      ),
    ).toEqual(['b/app']);
  });

  it('hides a source that the person turned off and that is on its way to being left out: what is shown on trust wins over what the feed lists', () => {
    const given = input({
      listing: [listed('a/app'), listed('b/app')],
      overlay: new Map([['b/app', false]]),
    });
    expect(hiddenOf(given)).toEqual(['b/app']);
  });
});

describe('the sources the view shows, for its own filter: a feed with no calls to choose with, and a session that is over', () => {
  const own = (patch: Partial<ViewInput> = {}): ViewInput => input({ live: false, ...patch });

  it("are the listed sources the reader's selection takes: every one while it is the default, and the ones it names or its rules cover after", () => {
    const listing = [listed('a/app'), listed('b/proxy'), listed('c/proxy')];
    expect(shownOf(own({ listing }))).toEqual(['a/app', 'b/proxy', 'c/proxy']);
    expect(shownOf(own({ listing, view: fixedSelection(['a/app']) }))).toEqual(['a/app']);
    expect(
      shownOf(
        own({
          listing,
          view: {
            rules: [{ where: [{ key: 'part', values: ['proxy'] }] }],
            include: [],
            exclude: [],
          },
        }),
      ),
    ).toEqual(['b/proxy', 'c/proxy']);
    expect(
      shownOf(
        own({
          listing,
          view: { rules: [{ defaultsOnly: true }], include: [], exclude: ['b/proxy'] },
        }),
      ),
    ).toEqual(['a/app', 'c/proxy']);
  });

  it('do not depend on what the feed says of whether it selects a source: the reader chose', () => {
    const listing = [
      listed('a/app', { state: 'available', selected: false }),
      listed('b/app', { state: 'removed', selected: false }),
    ];
    expect(shownOf(own({ listing }))).toEqual(['a/app', 'b/app']);
  });

  it('are judged by the same selection when a source is listed later: a rule the reader chose covers it, and a fixed selection does not', () => {
    const rule: LogSourceSelection = { rules: [{ text: 'worker-1' }], include: [], exclude: [] };
    const later = [listed('worker-1/extra'), listed('worker-2/extra')];
    expect(shownOf(own({ listing: later, view: rule }))).toEqual(['worker-1/extra']);
    expect(shownOf(own({ listing: later, view: fixedSelection(['worker-1/app']) }))).toEqual([]);
  });

  it('hide every listed source that is not shown, and the sources that are not listed any more that the selection does not cover, judged by what the view remembers of them', () => {
    const known: KnownSources = new Map([
      ['worker-1/old', { label: 'worker-1/old', labels: undefined, removed: false }],
      ['worker-2/old', { label: 'worker-2/old', labels: undefined, removed: true }],
    ]);
    const rule: LogSourceSelection = { rules: [{ text: 'worker-1' }], include: [], exclude: [] };
    expect(
      hiddenOf(
        own({ listing: [listed('worker-1/app'), listed('worker-2/app')], known, view: rule }),
      ),
    ).toEqual(['worker-2/app', 'worker-2/old']);
    expect(
      hiddenOf(own({ listing: [listed('worker-1/app')], known, view: DEFAULT_SELECTION })),
    ).toEqual([]);
  });
});
