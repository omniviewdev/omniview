import { describe, expect, it } from 'vitest';
import type { DetailSection } from '@omniviewdev/runtime/ui/pages/v1';
import { limitSections, SECTION_LIMITS } from './sectionLimits';

// What a view may draw is the page's own bound on a plugin's rows: counted in the cells a row can mount, so that a row of three cells is not charged as one.

const list = (id: string): DetailSection => ({
  id,
  kind: 'list',
  title: id,
  rows: Array.from({ length: SECTION_LIMITS.listRows }, (_, i) => ({
    id: `r${String(i)}`,
    lead: { kind: 'status', label: 'Up', role: 'healthy' },
    title: { kind: 'text', text: 't' },
    meta: { kind: 'text', text: 'm' },
  })),
});

describe('limitSections', () => {
  it('charges a list row for the three cells it can mount: its state, its title and its trailing value', () => {
    const sections = Array.from({ length: 20 }, (_, i) => list(`l${String(i)}`));
    const { cuts, sections: kept } = limitSections(sections);

    // 16 lists of 200 rows are 9,600 cells; the 17th gets what is left of 10,000: 133 rows of three.
    expect(kept.slice(0, 16).every((section) => !cuts.has(section))).toBe(true);
    const seventeenth = kept[16];
    expect(seventeenth && cuts.get(seventeenth)).toMatchObject({ hiddenRows: 67 });
    expect(seventeenth?.kind === 'list' ? seventeenth.rows : []).toHaveLength(133);
    // Nothing is left for the 18th: it is not drawn, rather than drawn with no row.
    expect(kept).toHaveLength(17);
  });

  it("builds the page's own value of a section from what it can read as data, and never spreads the plugin's: what the page reads is this value", () => {
    const given = list('only');
    const { sections, cuts } = limitSections([given]);

    expect(sections[0]).not.toBe(given);
    expect(sections[0]).toMatchObject({ kind: 'list', id: 'only', title: 'only' });
    expect(cuts.size).toBe(0);
  });

  it('reads the kind of a section once, as own data: an accessor, an inherited kind and a kind that changes between reads are no section, and none of them is passed on', () => {
    const rows = Array.from({ length: 1000 }, (_, i) => ({
      id: `r${String(i)}`,
      title: { kind: 'text', text: 't' },
    }));
    const throwing = { id: 'a', title: 'A', rows } as unknown as DetailSection;
    Object.defineProperty(throwing, 'kind', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the kind of the plugin');
      },
    });
    const inherited = Object.create(
      { kind: 'list' },
      {
        id: { value: 'b', enumerable: true },
        title: { value: 'B', enumerable: true },
        rows: { value: rows, enumerable: true },
      },
    ) as DetailSection;
    let reads = 0;
    const changing = { id: 'c', title: 'C', rows } as unknown as DetailSection;
    Object.defineProperty(changing, 'kind', {
      enumerable: true,
      get: () => {
        reads += 1;
        return reads === 1 ? 'tags' : 'list';
      },
    });
    const own = list('own');
    const { sections } = limitSections([throwing, inherited, changing, own]);

    expect(sections.map((section) => section.id)).toEqual(['own']);
    expect(reads).toBe(0);
  });

  it('reads the sections of a view once, as own data: a getter that throws and a value that is no list are no sections', () => {
    const throwing = {};
    Object.defineProperty(throwing, 'sections', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the sections of the plugin');
      },
    });

    expect(limitSections(throwing).sections).toEqual([]);
    expect(limitSections({ length: 3 }).sections).toEqual([]);
    expect(limitSections(undefined).sections).toEqual([]);
  });

  it("builds the page's own value of every kind of section, so that nothing after it reads the plugin's object", () => {
    const tags = {
      id: 't',
      kind: 'tags',
      title: 'T',
      items: [{ key: 'a' }],
    } as unknown as DetailSection;
    Object.defineProperty(tags, 'priority', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the priority of the plugin');
      },
    });
    const { sections } = limitSections([tags]);

    expect(sections[0] === tags).toBe(false);
    expect(sections[0]).toMatchObject({ id: 't', kind: 'tags', items: [{ key: 'a' }] });
  });

  it('fails closed: rows that cannot be read as a bounded list are no rows, and are never passed on', () => {
    const unreadable = { id: 'a', kind: 'kv', title: 'A', rows: [] } as unknown as DetailSection;
    Object.defineProperty(unreadable, 'rows', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the getter of the plugin');
      },
    });
    const rows = Array.from({ length: 500 }, (_, i) => i);
    Object.defineProperty(rows, 'slice', {
      value: () => {
        throw new Error('SECRET slice');
      },
    });
    const sliced = { id: 'b', kind: 'kv', title: 'B', rows } as unknown as DetailSection;
    const objectRows = {
      id: 'c',
      kind: 'list',
      title: 'C',
      rows: { length: 1_000_000 },
    } as unknown as DetailSection;
    const { sections } = limitSections([unreadable, sliced, objectRows]);

    expect(
      sections.map((section) =>
        section.kind === 'kv' || section.kind === 'list' ? section.rows : 'other',
      ),
    ).toEqual([undefined, Array.prototype.slice.call(rows, 0, SECTION_LIMITS.pairs), undefined]);
  });
});

describe('the series and points of a chart', () => {
  const line = (id: number, count: number) => ({
    id: String(id),
    label: `s${String(id)}`,
    tone: 'blue' as const,
    points: Array.from({ length: count }, (_, i) => ({ timeMs: i, value: i })),
  });
  const lines = (count: number, points: number) =>
    Array.from({ length: count }, (_, id) => line(id, points));
  const chart = (series: ReturnType<typeof lines>, id = 'c'): DetailSection => ({
    id,
    kind: 'chart',
    title: id,
    series,
  });
  const buckets = (series: ReturnType<typeof lines>): DetailSection => ({
    id: 'b',
    kind: 'buckets',
    title: 'b',
    bucketMs: 1,
    series,
  });
  const one = (section: DetailSection) => {
    const { sections, cuts } = limitSections([section]);
    const kept = sections[0];
    if (kept?.kind !== 'chart' && kept?.kind !== 'buckets') {
      throw new Error('no chart');
    }

    return { series: kept.series, cut: cuts.get(kept) };
  };

  it("hands on the plugin's own series while they are within the limits, so that a chart is not prepared again", () => {
    const series = lines(SECTION_LIMITS.series, 3);
    expect(one(chart(series))).toEqual({ series, cut: undefined });
    expect(one(chart(series)).series).toBe(series);
  });

  it('keeps the first lines, and says how many it left out', () => {
    const { series, cut } = one(chart(lines(SECTION_LIMITS.series + 3, 1)));
    expect(series.map(({ id }) => id)).toEqual(
      Array.from({ length: SECTION_LIMITS.series }, (_, id) => String(id)),
    );
    expect(cut).toMatchObject({ hiddenSeries: 3 });
  });

  it('keeps the latest points of a long series and every point of a short one, as the same lists each time', () => {
    const given = [line(0, SECTION_LIMITS.points + 5), line(1, 2)];
    const { series, cut } = one(chart(given));
    expect(series[0]?.points).toHaveLength(SECTION_LIMITS.points);
    expect(series[0]?.points[0]?.timeMs).toBe(5);
    expect(series[1]?.points).toEqual(given[1]?.points);
    expect(series[0]).toMatchObject({ id: '0', label: 's0', tone: 'blue' });
    expect(cut).toMatchObject({ earlier: true });
    expect(one(chart(given)).series).toBe(series);
  });

  it('does not draw a stack without some of its parts: a bar would be shorter than its amount', () => {
    expect(one(buckets(lines(SECTION_LIMITS.series + 1, 1))).cut).toMatchObject({
      unstackable: SECTION_LIMITS.series + 1,
    });
    expect(one(buckets(lines(SECTION_LIMITS.series, 1))).cut).toBeUndefined();
  });

  it('shares one number of points among the charts of a view: a later chart keeps fewer of its latest', () => {
    const full = lines(5, SECTION_LIMITS.points);
    const { sections, cuts } = limitSections(
      Array.from({ length: 7 }, (_, i) => chart(full, String(i))),
    );
    // Five are whole. Nothing is left for the others, which stay to say so.
    expect(sections.map((section) => cuts.get(section)?.spent)).toEqual([
      undefined,
      undefined,
      undefined,
      undefined,
      undefined,
      true,
      true,
    ]);
    const { sections: some, cuts: cut } = limitSections([
      ...Array.from({ length: 4 }, (_, i) => chart(full, String(i))),
      chart(lines(3, 100), 'small'),
      chart(full, 'last'),
    ]);
    expect(some.map(({ id }) => id)).toEqual(['0', '1', '2', '3', 'small', 'last']);
    expect(cut.get(some[4])).toBeUndefined();
    const last = some[5];
    expect(last && cut.get(last)).toMatchObject({ earlier: true });
    expect(last?.kind === 'chart' && last.series[0]?.points.length).toBe(
      Math.floor((SECTION_LIMITS.viewPoints - 4 * 5 * SECTION_LIMITS.points - 300) / 5),
    );
  });

  it('cuts every part of a stack at one time, so that no bar is without a part', () => {
    const dense = line(0, SECTION_LIMITS.points + 100);
    const sparse = {
      ...line(1, 0),
      points: Array.from({ length: 102 }, (_, i) => ({ timeMs: i * 100 - 0.4, value: 1 })),
    };
    const { series, cut } = one(buckets([dense, sparse]));
    expect(series.map(({ points }) => points[0]?.timeMs)).toEqual([100, 99.6]);
    expect(cut).toMatchObject({ earlier: true });
    // Lines are each true on their own.
    expect(one(chart([dense, sparse])).series[1]).toBe(sparse);
  });

  it('counts what the series hold and not how many they are, and gives the same lists to two charts of one list', () => {
    const uneven = [line(0, SECTION_LIMITS.points), ...lines(SECTION_LIMITS.series - 1, 1)];
    const { cuts } = limitSections([
      chart(lines(15, SECTION_LIMITS.points), 'first'),
      chart(uneven, 'second'),
    ]);
    expect(cuts.size).toBe(0);
    const shared = lines(20, SECTION_LIMITS.points);
    const seriesOf = () =>
      limitSections([chart(shared, 'a'), chart(shared, 'b')]).sections.map((section) =>
        section.kind === 'chart' ? section.series : undefined,
      );
    const [, second] = seriesOf();
    expect(second?.[0]?.points).toHaveLength(2500);
    expect(seriesOf()[1]).toBe(second);
  });

  it("gives no series for a list that cannot be read, and never runs the list's own functions", () => {
    const revoked = Proxy.revocable({}, {});
    revoked.revoke();
    const throwing = [line(0, 1)];
    Object.defineProperty(throwing, 0, {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the series of the plugin');
      },
    });
    const mapped = lines(2, 1);
    Object.defineProperty(mapped, 'map', {
      value: () => {
        throw new Error('SECRET map');
      },
    });
    const given = [[revoked.proxy], throwing, mapped].map(
      (series, i) =>
        ({ id: String(i), kind: 'chart', title: 't', series }) as unknown as DetailSection,
    );
    const { sections } = limitSections([...given, list('fine')]);
    expect(sections.map((section) => section.id)).toEqual(['0', '1', '2', 'fine']);
    expect(
      sections
        .slice(0, 3)
        .map((section) => (section.kind === 'chart' ? section.series : section.id)),
    ).toEqual([undefined, undefined, mapped]);
  });

  it('leaves series and points that are not lists to the card, which says that it failed', () => {
    expect(
      one({
        id: 'c',
        kind: 'chart',
        title: 'c',
        series: { length: 90 },
      } as unknown as DetailSection).series,
    ).toEqual({ length: 90 });
    const odd = [null, { id: 'a', label: 'a', tone: 'blue', points: 'x' }];
    expect(
      one({ id: 'c', kind: 'chart', title: 'c', series: odd } as unknown as DetailSection).series,
    ).toBe(odd);
  });
});
