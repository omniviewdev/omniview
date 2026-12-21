import { describe, expect, it } from 'vitest';
import type { DetailSection } from '@omniviewdev/runtime/ui/pages/v1';
import { limitSections, SECTION_LIMITS } from './sectionLimits';

// What a view may draw is the page's own bound on a plugin's rows: counted in the cells a row can mount, so that a row of three cells is not charged as one.

const list = (id: string): DetailSection => ({
  id,
  kind: 'list',
  title: id,
  rows: Array.from({ length: SECTION_LIMITS.listRows }, (_, i) => ({ id: `r${String(i)}`, lead: { kind: 'status', label: 'Up', role: 'healthy' }, title: { kind: 'text', text: 't' }, meta: { kind: 'text', text: 'm' } })),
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

  it('builds the page\'s own value of a section from what it can read as data, and never spreads the plugin\'s: what the page reads is this value', () => {
    const given = list('only');
    const { sections, cuts } = limitSections([given]);

    expect(sections[0]).not.toBe(given);
    expect(sections[0]).toMatchObject({ kind: 'list', id: 'only', title: 'only' });
    expect(cuts.size).toBe(0);
  });

  it('reads the kind of a section once, as own data: an accessor, an inherited kind and a kind that changes between reads are no section, and none of them is passed on', () => {
    const rows = Array.from({ length: 1000 }, (_, i) => ({ id: `r${String(i)}`, title: { kind: 'text', text: 't' } }));
    const throwing = { id: 'a', title: 'A', rows } as unknown as DetailSection;
    Object.defineProperty(throwing, 'kind', { enumerable: true, get: () => {
      throw new Error('SECRET the kind of the plugin');
    } });
    const inherited = Object.create({ kind: 'list' }, { id: { value: 'b', enumerable: true }, title: { value: 'B', enumerable: true }, rows: { value: rows, enumerable: true } }) as DetailSection;
    let reads = 0;
    const changing = { id: 'c', title: 'C', rows } as unknown as DetailSection;
    Object.defineProperty(changing, 'kind', { enumerable: true, get: () => {
      reads += 1;
      return reads === 1 ? 'tags' : 'list';
    } });
    const own = list('own');
    const { sections } = limitSections([throwing, inherited, changing, own]);

    expect(sections.map((section) => section.id)).toEqual(['own']);
    expect(reads).toBe(0);
  });

  it('reads the sections of a view once, as own data: a getter that throws and a value that is no list are no sections', () => {
    const throwing = {};
    Object.defineProperty(throwing, 'sections', { enumerable: true, get: () => {
      throw new Error('SECRET the sections of the plugin');
    } });

    expect(limitSections(throwing).sections).toEqual([]);
    expect(limitSections({ length: 3 }).sections).toEqual([]);
    expect(limitSections(undefined).sections).toEqual([]);
  });

  it('builds the page\'s own value of every kind of section, so that nothing after it reads the plugin\'s object', () => {
    const tags = { id: 't', kind: 'tags', title: 'T', items: [{ key: 'a' }] } as unknown as DetailSection;
    Object.defineProperty(tags, 'priority', { enumerable: true, get: () => {
      throw new Error('SECRET the priority of the plugin');
    } });
    const { sections } = limitSections([tags]);

    expect(sections[0] === tags).toBe(false);
    expect(sections[0]).toMatchObject({ id: 't', kind: 'tags', items: [{ key: 'a' }] });
  });

  it('fails closed: rows that cannot be read as a bounded list are no rows, and are never passed on', () => {
    const unreadable = { id: 'a', kind: 'kv', title: 'A', rows: [] } as unknown as DetailSection;
    Object.defineProperty(unreadable, 'rows', { enumerable: true, get: () => {
      throw new Error('SECRET the getter of the plugin');
    } });
    const rows = Array.from({ length: 500 }, (_, i) => i);
    Object.defineProperty(rows, 'slice', { value: () => {
      throw new Error('SECRET slice');
    } });
    const sliced = { id: 'b', kind: 'kv', title: 'B', rows } as unknown as DetailSection;
    const objectRows = { id: 'c', kind: 'list', title: 'C', rows: { length: 1_000_000 } } as unknown as DetailSection;
    const { sections } = limitSections([unreadable, sliced, objectRows]);

    expect(sections.map((section) => (section.kind === 'kv' || section.kind === 'list' ? section.rows : 'other'))).toEqual([undefined, Array.prototype.slice.call(rows, 0, SECTION_LIMITS.pairs), undefined]);
  });
});
