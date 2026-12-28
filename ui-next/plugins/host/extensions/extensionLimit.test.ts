import { describe, expect, it } from 'vitest';
import { crowdOf, namesOf, type Offered } from './extensionLimit';

const offered = (id: string, when: Offered['when'] = undefined, sure = true): Offered => ({
  id,
  label: id,
  when,
  sure,
});
const kind = (equals: string) => ({ field: 'kind', equals });
const tagged = (includes: string) => ({ field: 'tags', includes });
const ids = (rows: readonly Offered[] | undefined) => rows?.map((row) => row.id);

describe("what a contributor's limit can leave out", () => {
  it('reads no test of a label as a test of a fact: two labels are two things, and a label like another is not the same test', () => {
    const tier = [{ label: 'tier', equals: 'web' }];
    const zone = [{ label: 'zone', equals: 'north' }];
    // Both can be true, so the first can crowd out the second.
    expect(crowdOf(1, [offered('a', tier)], offered('b', zone))).toMatchObject({ always: false });
    // And the first does not apply wherever the second does.
    expect(
      crowdOf(
        1,
        [offered('a', [{ label: 'tier', equals: 'web' }])],
        offered('b', [{ label: 'zone', equals: 'web' }]),
      ),
    ).toMatchObject({ always: false });
  });

  it("takes a link to a type of another plugin as another test than a link to the contributor's own of the same name", () => {
    const lent = [{ linked: 'widgets', of: 'acme' }];
    expect(crowdOf(1, [offered('a', lent)], offered('b', [{ linked: 'widgets' }]))).toMatchObject({
      always: false,
    });
    expect(crowdOf(1, [offered('a', lent)], offered('b', lent))).toMatchObject({ always: true });
  });

  it('leaves nothing out of the offers that fewer than the limit come before: they cannot be crowded', () => {
    expect(crowdOf(3, [], offered('a'))).toBeUndefined();
    expect(crowdOf(3, [offered('a'), offered('b')], offered('c'))).toBeUndefined();
  });

  it('leaves out, wherever it applies, an offer that as many as the limit come before and apply wherever it does, whatever its own condition: the first of them are the ones named', () => {
    const before = [offered('a'), offered('b'), offered('c'), offered('d')];
    expect(ids(crowdOf(3, before, offered('e'))?.among)).toEqual(['a', 'b', 'c']);
    expect(crowdOf(3, before, offered('e'))?.always).toBe(true);
    expect(crowdOf(3, before, offered('e', [kind('x')]))?.always).toBe(true);
    // An offer whose condition is a part of the other's applies wherever the other does.
    const same = [
      offered('a', [kind('x')]),
      offered('b', [kind('x')]),
      offered('c', [tagged('on')]),
    ];
    expect(crowdOf(3, same, offered('d', [kind('x'), tagged('on')]))?.always).toBe(true);
    expect(crowdOf(3, same, offered('d', [kind('x')]))?.always).toBe(false);
  });

  it('does not count, among those that always apply, an offer that its surface may not offer: one that opens a view needs a place to open it in', () => {
    const before = [offered('a'), offered('b'), offered('c', undefined, false)];
    expect(crowdOf(3, before, offered('d'))).toMatchObject({ always: false });
    expect(ids(crowdOf(3, before, offered('d'))?.among)).toEqual(['a', 'b', 'c']);
  });

  it('leaves out, where the offers before it apply, an offer that as many as the limit could apply beside, and names all of them', () => {
    const before = [
      offered('a', [kind('x')]),
      offered('b', [tagged('on')]),
      offered('c'),
      offered('d', [{ field: 'phase', equals: 'up' }]),
    ];
    const crowd = crowdOf(3, before, offered('e', [{ field: 'phase', equals: 'down' }]));
    expect(crowd?.always).toBe(false);
    expect(ids(crowd?.among)).toEqual(['a', 'b', 'c']); // `d` tests the one fact that `e` tests for another value: it never applies where `e` does.
  });

  it('leaves out nothing that too few of the offers before it could apply beside: facts that two offers test for other values are never both true', () => {
    const before = [
      offered('a', [kind('A')]),
      offered('b', [kind('B')]),
      offered('c', [kind('C')]),
      offered('d', [kind('D')]),
    ];
    expect(crowdOf(3, before, offered('e', [kind('E')]))).toBeUndefined();
    // A list holds any number of members, so two tests of it can both be true.
    const lists = [
      offered('a', [tagged('A')]),
      offered('b', [tagged('B')]),
      offered('c', [tagged('C')]),
    ];
    expect(crowdOf(3, lists, offered('d', [tagged('D')]))?.always).toBe(false);
  });
});

describe('the offers a sentence names', () => {
  it('names up to three by their labels, with their IDs where two share one, and says how many more', () => {
    expect(namesOf([offered('a')])).toBe('a');
    expect(namesOf([offered('a'), offered('b')])).toBe('a and b');
    expect(namesOf([offered('a'), offered('b'), offered('c')])).toBe('a, b and c');
    expect(namesOf([offered('a'), offered('b'), offered('c'), offered('d'), offered('e')])).toBe(
      'a, b, c and 2 more',
    );
    expect(
      namesOf([
        { ...offered('a'), label: 'Same' },
        { ...offered('b'), label: 'Same' },
      ]),
    ).toBe('Same (a) and Same (b)');
  });
});
