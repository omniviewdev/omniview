import { PLACEMENTS, PLACEMENTS_BY_KIND } from '@omniviewdev/runtime/internal/extensions-v1';
import { describe, expect, it, vi } from 'vitest';
import { readItem, refusal, sameFace, type BarFace, type ItemPlacement } from './itemResult';

// What an item may emit is the `result` of its placement in the catalogue, so these hold every member of every item placement to what it says, with a value of each type and vocabulary the catalogue names: a type or a vocabulary
// that the catalogue gains, and this file or the reader does not know, fails here.

type Member = { readonly type?: string; readonly vocabulary?: string; readonly min?: number; readonly max?: number; readonly optional?: true };
const membersOf = (placement: ItemPlacement): ReadonlyArray<readonly [string, Member]> => Object.entries<Member>(PLACEMENTS[placement].result.members);
const nothing = () => undefined;

type Samples = { readonly good: unknown; readonly bad: readonly unknown[] };
const SAMPLES: Readonly<Partial<Record<string, (name: string, member: Member) => Samples>>> = {
  text: (name, { max = 0 }) => ({ good: `${name} text`, bad: ['x'.repeat(max + 1), 7, { toString: () => 'text' }, null] }),
  flag: () => ({ good: true, bad: ['true', 1, null] }),
  whole: (_name, { min = 0, max = 0 }) => ({ good: min, bad: [max + 1, min - 1, 1.5, '3', Number.NaN] }),
};

/** A value of the member's type, and values that are not. */
function samples(name: string, member: Member): Samples {
  if (member.vocabulary === 'icon') {
    return { good: 'box', bad: ['not-a-glyph', '', 7, null] };
  }

  if (member.vocabulary === 'tone') {
    return { good: 'orange', bad: ['danger', '', 'Orange', 7] };
  }

  const make = SAMPLES[member.type ?? ''];
  if (make === undefined) {
    throw new Error(`no sample for member ${name}: ${JSON.stringify(member)}`);
  }

  return make(name, member);
}

const full = (placement: ItemPlacement): Record<string, unknown> => Object.fromEntries(membersOf(placement).map(([name, member]) => [name, samples(name, member).good]));
const read = (placement: ItemPlacement, value: unknown) => readItem(placement, value, nothing);

describe.each(PLACEMENTS_BY_KIND.item)('an item emitted at %s', (placement) => {
  it('is drawn when it gives every member the catalogue lists, each of its type, and its face is that value, frozen', () => {
    const answer = read(placement, full(placement));
    expect(answer).toStrictEqual({ face: full(placement) });
    const { face } = answer as { readonly face: BarFace };
    expect(Object.isFrozen(face)).toBe(true);
    expect(sameFace(face, full(placement) as BarFace)).toBe(true);
  });

  it('is hidden by `undefined`', () => {
    expect(read(placement, undefined)).toStrictEqual({ face: undefined });
  });

  it('is drawn without the members that are optional, and refused without one that is not, naming it', () => {
    for (const [name, member] of membersOf(placement)) {
      const value = Object.fromEntries(Object.entries(full(placement)).filter(([key]) => key !== name));
      const expected = member.optional === true ? { face: value } : { refused: name };
      expect(read(placement, value), name).toStrictEqual(expected);
      // An explicit `undefined` is as good as leaving it out, as TypeScript writes an optional member.
      expect(read(placement, { ...value, [name]: undefined }), name).toStrictEqual(expected);
    }
  });

  it('is refused, naming the member, for a value that is not of the type, the bound or the vocabulary of the member', () => {
    for (const [name, member] of membersOf(placement)) {
      for (const bad of samples(name, member).bad) {
        expect(read(placement, { ...full(placement), [name]: bad }), `${name}: ${String(bad)}`).toStrictEqual({ refused: name });
      }
    }
  });

  it('accepts a text of exactly its bound, a whole number at both ends of its range, and every tone and role of the kit', () => {
    for (const [name, member] of membersOf(placement)) {
      if (member.type === 'text') {
        expect(read(placement, { ...full(placement), [name]: 'x'.repeat(member.max!) }), name).toMatchObject({ face: { [name]: 'x'.repeat(member.max!) } });
      }

      if (member.type === 'whole') {
        for (const edge of [member.min, member.max]) {
          expect(read(placement, { ...full(placement), [name]: edge }), name).toMatchObject({ face: { [name]: edge } });
        }
      }

      if (member.vocabulary === 'tone') {
        for (const tone of ['neutral', 'orange', 'green', 'blue', 'purple', 'pink', 'red', 'teal', 'healthy', 'running', 'progress', 'attention', 'error', 'stopped', 'info']) {
          expect(read(placement, { ...full(placement), [name]: tone }), tone).toMatchObject({ face: { [name]: tone } });
        }
      }
    }
  });

  it('is refused for a member the catalogue does not list, naming it through the text gate', () => {
    expect(read(placement, { ...full(placement), extra: 1 })).toStrictEqual({ refused: 'extra' });
    expect(read(placement, { ...full(placement), 'ex\u202etra\u001b[31m': 1 })).toStrictEqual({ refused: 'extra' });
    expect(read(placement, { ...full(placement), [Symbol('mark')]: 1 })).toStrictEqual({ refused: 'a symbol' });
  });

  it('is read as own data only: no getter, proxy or toString of the contributor runs, and a value that is not a plain object is refused', () => {
    const getter = vi.fn(() => 'text');
    const accessor = Object.defineProperty({ ...full(placement) }, membersOf(placement)[0][0], { enumerable: true, get: getter });
    expect(read(placement, accessor)).toStrictEqual({ refused: membersOf(placement)[0][0] });
    expect(getter).not.toHaveBeenCalled();
    const inherited = Object.create(full(placement)) as unknown;
    const trap = vi.fn();
    const proxy = new Proxy(full(placement), { get: (target, key) => {
      trap();
      return Reflect.get(target, key);
    } });
    read(placement, proxy);
    expect(trap).not.toHaveBeenCalled();
    for (const value of [inherited, [], 'text', 7, true, null, new Map(), new Date()]) {
      expect(read(placement, value), String(value)).toStrictEqual({ refused: 'not an object' });
    }
  });

  it('lets what the check throws through, so a read that was withdrawn is not mistaken for a refusal', () => {
    const withdrawn = new Error('withdrawn');
    expect(() => readItem(placement, full(placement), () => {
      throw withdrawn;
    })).toThrow(withdrawn);
  });
});

describe('the status bar\'s item', () => {
  const read = (value: unknown) => readItem('status-bar', value, nothing);

  it('goes through the host\'s text gate: escapes and format characters are gone, white space is one space', () => {
    expect(read({ text: 'a\u202eb\u200bc \n  d', tip: '\u001b[31mred\u001b[0m' })).toStrictEqual({ face: { text: 'abc d', tip: 'red' } });
  });

  it('must give text or a glyph: a glyph alone is drawn with empty text, and neither is refused', () => {
    expect(read({ text: '', icon: 'box' })).toStrictEqual({ face: { text: '', icon: 'box' } });
    expect(read({ text: '' })).toStrictEqual({ refused: 'text' });
    expect(read({ text: ' \u200b ', busy: true })).toStrictEqual({ refused: 'text' });
    expect(read({ icon: 'box' })).toStrictEqual({ refused: 'text' });
    expect(read({})).toStrictEqual({ refused: 'text' });
  });
});

describe('the top bar\'s item', () => {
  const read = (value: unknown) => readItem('top-bar', value, nothing);

  it('needs a glyph and a tip, takes a count from 0 to 99, and takes no text', () => {
    expect(read({ icon: 'bell', tip: 'Alerts', count: 0 })).toStrictEqual({ face: { icon: 'bell', tip: 'Alerts', count: 0 } });
    expect(read({ icon: 'bell', tip: 'Alerts', count: 99, tone: 'error' })).toStrictEqual({ face: { icon: 'bell', tip: 'Alerts', tone: 'error', count: 99 } });
    expect(read({ icon: 'bell', tip: 'Alerts', count: 100 })).toStrictEqual({ refused: 'count' });
    expect(read({ icon: 'bell', tip: 'Alerts', text: 'x' })).toStrictEqual({ refused: 'text' });
    expect(read({ tip: 'Alerts' })).toStrictEqual({ refused: 'icon' });
    expect(read({ icon: 'bell' })).toStrictEqual({ refused: 'tip' });
  });
});

describe('the sentence of a refusal', () => {
  it('names the member, in the host\'s words', () => {
    expect(refusal('tone')).toBe('It emitted a value the bar cannot draw: tone.');
  });
});

describe('faces', () => {
  it('are the same when they say the same, in whatever order they came, and not when one member differs', () => {
    expect(sameFace({ text: 'a', icon: 'box' }, { icon: 'box', text: 'a' })).toBe(true);
    expect(sameFace(undefined, undefined)).toBe(true);
    expect(sameFace({ text: 'a' }, undefined)).toBe(false);
    expect(sameFace({ text: 'a' }, { text: 'b' })).toBe(false);
    expect(sameFace({ text: 'a' }, { text: 'a', busy: true })).toBe(false);
    expect(sameFace({ text: 'a', busy: true }, { text: 'a', icon: 'box' })).toBe(false);
  });
});
