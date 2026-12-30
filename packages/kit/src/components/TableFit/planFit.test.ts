// The fit planner is pure: columns with their widths in, one width per column out. Its rules are the mock's (design chapter 13, T3 to T7,
// `fitSolve` and `fitPin` in the mock's core.js); the numbers below are the mock's own for the first list the new UI builds, measured in
// docs/ui-next/slices/ (the slice 1a plan, 1.1): the identity column takes the remainder (678 at 1440 wide, 268 at 1030 wide, 282 with the
// two metric columns), and clips down to its floor before the table scrolls.
import { describe, expect, it } from 'vitest';
import { planFit, type FitInput } from './planFit';

const fixed = (id: string, width: number, utility = false): FitInput => ({
  id,
  kind: 'fixed',
  natural: width,
  min: width,
  read: width,
  full: width,
  floor: width,
  utility,
});
// A name column of 400 px natural width: 48 px before the text (inset, tile, gap), 160 px of text at the least, 22 px after it.
const identity = (natural = 400): FitInput => ({
  id: 'name',
  kind: 'id',
  natural,
  min: 160,
  read: Math.min(natural, 48 + 160 + 22),
  full: 48 + 160 + 22,
  floor: 160,
});
const text = (id: string, natural: number, min = 72, read = 100): FitInput => ({
  id,
  kind: 'flex',
  natural,
  min,
  read,
  full: read,
  floor: 72,
});

const narrow = [
  fixed('select', 46, true),
  identity(),
  fixed('ready', 59),
  fixed('status', 157),
  fixed('restarts', 72),
  fixed('age', 59),
  fixed('inspect', 46),
];
const sum = (values: readonly number[]) => values.reduce((total, value) => total + value, 0);

describe('the identity column takes the remainder', () => {
  it('1440 wide: 640, and what is over goes to the name and the numbers by their widths, never to the end of the row', () => {
    const plan = planFit(narrow, 1117);
    expect(plan.widths).toEqual([46, 660, 62, 165, 76, 62, 46]);
    expect(plan.scroll).toBe(false);
    expect(plan.total).toBe(1117);
  });

  it('1030 wide: 268, clipped from its natural 400 to fit (the readable floor holds)', () => {
    const plan = planFit(narrow, 707);
    expect(plan.widths).toEqual([46, 268, 59, 157, 72, 59, 46]);
    expect(plan.floor).toBe('read');
    expect(plan.scroll).toBe(false);
  });

  it('the wide set with CPU and Memory at 198 px each: 282', () => {
    const wide = [
      fixed('select', 46, true),
      identity(),
      fixed('ready', 59),
      fixed('status', 157),
      fixed('restarts', 72),
      fixed('cpu', 198),
      fixed('memory', 198),
      fixed('age', 59),
      fixed('inspect', 46),
    ];
    expect(planFit(wide, 1117).widths).toEqual([46, 282, 59, 157, 72, 198, 198, 59, 46]);
  });

  it('fixed columns never move while the identity takes the room', () => {
    for (const available of [400, 620, 707, 900, 1079]) {
      const widths = planFit(narrow, available).widths;
      expect([widths[0], widths[2], widths[3], widths[4], widths[5], widths[6]]).toEqual([
        46, 59, 157, 72, 59, 46,
      ]);
    }
  });
});

describe('floors', () => {
  it('between the readable floor and the compact floor the table still fits, with the name clipped further', () => {
    const plan = planFit(narrow, 620);
    expect(plan.floor).toBe('min');
    expect(plan.scroll).toBe(false);
    expect(plan.widths[1]).toBe(181);
    expect(plan.total).toBe(620);
  });

  it('below the compact floors the table scrolls sideways and the identity keeps its full floor', () => {
    const plan = planFit(narrow, 500);
    expect(plan.scroll).toBe(true);
    expect(plan.widths[1]).toBe(48 + 160 + 22);
    expect(plan.total).toBeGreaterThan(500);
  });

  it('a floor never exceeds the natural width: a short name is not padded', () => {
    const plan = planFit(
      [
        fixed('select', 46, true),
        { id: 'name', kind: 'id', natural: 120, min: 120, read: 120, full: 120, floor: 160 },
        fixed('age', 59),
      ],
      1000,
      { stretch: false },
    );
    expect(plan.widths).toEqual([46, 120, 59]);
  });

  it('without stretch the columns keep their natural widths when there is room', () => {
    expect(planFit(narrow, 1600, { stretch: false }).widths[1]).toBe(400);
  });
});

describe('deficit and extra width', () => {
  it('extra width goes to the name first, then to the other columns of words', () => {
    const columns = [fixed('select', 46, true), text('node', 100), identity(300), fixed('age', 59)];
    // natural 46 + 100 + 300 + 59 = 505; 395 px extra: 340 to the identity, which is full at 640, and the rest to the node column.
    const plan = planFit(columns, 900);
    expect(plan.widths).toEqual([46, 155, 640, 59]);
    expect(plan.total).toBe(900);
    // Both are full, and share what is over evenly.
    expect(planFit(columns, 1600).widths).toEqual([46, 748, 747, 59]);
    // One whose names need more has what it needs.
    expect(planFit([identity(800), fixed('age', 59)], 1000).widths).toEqual([941, 59]);
  });

  it('a deficit comes from the text columns first, then from the identity column', () => {
    const columns = [fixed('select', 46, true), identity(300), text('node', 200), fixed('age', 59)];
    // natural 605. At 455 the table is 150 short: the text column gives 100 (200 down to its readable floor 100), the identity 50.
    const plan = planFit(columns, 455);
    expect(plan.widths).toEqual([46, 250, 100, 59]);
    expect(plan.total).toBe(455);
  });

  it('widths are whole pixels that add up to the width given', () => {
    const columns = [
      fixed('select', 46, true),
      text('a', 97),
      text('b', 131),
      identity(263),
      fixed('age', 59),
    ];
    for (const available of [701, 777, 1013, 1333, 1917]) {
      const plan = planFit(columns, available);
      expect(plan.widths.every((width) => Number.isInteger(width))).toBe(true);
      expect(sum(plan.widths)).toBe(plan.scroll ? plan.total : available);
    }
  });
});

describe('pinning (13 T4, T7)', () => {
  it('pins the utility columns and the identity, in order, with the offset each sticks at', () => {
    const plan = planFit(narrow, 1117);
    expect(plan.pinned).toEqual([true, true, false, false, false, false, false]);
    expect(plan.offsets[0]).toBe(0);
    expect(plan.offsets[1]).toBe(46);
  });

  it('pins when the table scrolls, so the identity stays in view', () => {
    const plan = planFit(narrow, 500);
    expect(plan.scroll).toBe(true);
    expect(plan.pinned.slice(0, 2)).toEqual([true, true]);
  });

  it('pins nothing when the pinned group would leave under 96 px for the rest', () => {
    const plan = planFit(narrow, 300);
    expect(plan.pinned.every((pinned) => !pinned)).toBe(true);
  });
});

describe('the commands that end a row (LH7)', () => {
  const commands: FitInput = { ...fixed('open', 184), trailing: true };
  const row = (last: FitInput) => [
    fixed('select', 46, true),
    identity(),
    fixed('status', 157),
    fixed('region', 120),
    last,
  ];

  it('stay at the end edge while the table scrolls, with the identity pinned beside them while 96 px are left between', () => {
    const plan = planFit(row(commands), 600);
    expect([plan.end, plan.pinned]).toEqual([4, [true, true, false, false, false]]);
  });

  it('are not pinned while the table fits, or when no column says it ends the row', () => {
    expect(planFit(row(commands), 752).end).toBe(-1);
    expect(planFit(row(fixed('open', 184)), 600).end).toBe(-1);
  });

  it('keep the end edge and give up the start pins when both would leave under 96 px, and pin nothing when they alone would', () => {
    const tight = planFit(row(commands), 500);
    expect([tight.end, tight.pinned.some(Boolean)]).toEqual([4, false]);
    expect(planFit(row(commands), 250).end).toBe(-1);
  });
});

// A width the person gave is the mock's `col.user`: it is counted with the fixed columns (`fitSolve`), whatever the column's kind. The kind stays,
// because the pins are planned from it: an identity that the person made wider is still the identity.
describe('a width the person gave', () => {
  const sized = (id: string, kind: 'id' | 'flex', width: number): FitInput => ({
    id,
    kind,
    natural: width,
    min: width,
    read: width,
    full: width,
    floor: kind === 'id' ? 160 : 72,
    user: true,
  });

  it('is counted with the fixed columns: extra room is shared by the others, and the column is not stretched', () => {
    const plan = planFit(
      [sized('name', 'id', 300), text('group', 200, 72, 100), fixed('age', 59)],
      1000,
    );
    expect(plan.widths).toEqual([300, 641, 59]);
    expect(plan.total).toBe(1000);
  });

  it('does not give up room when the table is short of it: the other text columns give first, down to their floors', () => {
    const plan = planFit(
      [sized('name', 'id', 300), text('group', 400, 72, 100), fixed('age', 59)],
      600,
    );
    expect(plan.widths).toEqual([300, 241, 59]);
  });

  it('may take the table past its container: the table then scrolls, as it does for any columns that do not fit', () => {
    const plan = planFit(
      [sized('name', 'id', 700), text('group', 400, 72, 100), fixed('age', 59)],
      600,
    );
    expect(plan.scroll).toBe(true);
    expect(plan.widths[0]).toBe(700);
    expect(plan.widths[2]).toBe(59);
  });

  it('leaves the identity the identity: it is still pinned, at the offset of the columns before it', () => {
    const plan = planFit(
      [fixed('select', 46, true), sized('name', 'id', 300), fixed('age', 59)],
      1000,
    );
    expect(plan.pinned).toEqual([true, true, false]);
    expect(plan.offsets).toEqual([0, 46, 0]);
  });

  it('leaves no room empty when it was the one flexible column: the column between takes the rest, the last goes on ending the row, the commands keep their width and the pins stay', () => {
    const commands: FitInput = { ...fixed('open', 40), trailing: true };
    const resting = planFit(
      [fixed('select', 46, true), identity(), fixed('age', 59), fixed('region', 120), commands],
      1000,
    );
    const plan = planFit(
      [
        fixed('select', 46, true),
        sized('name', 'id', 300),
        fixed('age', 59),
        fixed('region', 120),
        commands,
      ],
      1000,
    );
    expect(plan.widths).toEqual([46, 300, 1000 - 46 - 300 - 120 - 40, 120, 40]);
    expect(plan.total).toBe(1000);
    expect(plan.pinned).toEqual(resting.pinned);
  });

  it('gives the rest to the last column the person sized when they sized every one, and in whole pixels that add up to the container', () => {
    const plan = planFit(
      [
        sized('name', 'id', 300),
        sized('group', 'flex', 150),
        { ...fixed('open', 40), trailing: true },
      ],
      1000.4,
    );
    expect(plan.widths).toEqual([300, 660, 40]);
    expect(plan.total).toBe(1000);
  });

  it('leaves the room empty without stretch, and scrolls as before when the widths the person gave do not fit', () => {
    expect(
      planFit([sized('name', 'id', 300), fixed('age', 59)], 1000, { stretch: false }).widths,
    ).toEqual([300, 59]);
    const over = planFit([sized('name', 'id', 900), fixed('age', 59)], 600);
    expect([over.scroll, over.widths, over.total]).toEqual([true, [900, 59], 959]);
  });

  it("leaves a text column a text column: with a width of its own it is not pinned and does not take the identity's place", () => {
    const plan = planFit(
      [fixed('select', 46, true), identity(), sized('group', 'flex', 150), fixed('age', 59)],
      1000,
    );
    expect(plan.pinned).toEqual([true, true, false, false]);
    expect(plan.widths[2]).toBe(150);
    expect(plan.widths[1]).toBe(1000 - 46 - 150 - 59);
  });
});

describe('no room to measure yet', () => {
  it('an unknown or empty container gives the natural widths and does not scroll', () => {
    const plan = planFit(narrow, 0);
    expect(plan.widths).toEqual([46, 400, 59, 157, 72, 59, 46]);
    expect(plan.scroll).toBe(false);
  });

  it('plans nothing for no columns', () => {
    expect(planFit([], 900).widths).toEqual([]);
  });
});

describe('a column that cannot be resized', () => {
  const sized = (id: string, natural: number): FitInput => ({
    ...fixed(id, natural),
    kind: id === 'name' ? 'id' : 'fixed',
    user: true,
  });
  const locked = (id: string, natural: number): FitInput => ({
    ...fixed(id, natural),
    locked: true,
  });

  it('takes no slack while another column can: an unsized one, else a sized one', () => {
    expect(
      planFit([sized('name', 300), fixed('age', 60), locked('switch', 64)], 1000).widths,
    ).toEqual([300, 636, 64]);
    expect(
      planFit([sized('name', 300), sized('age', 60), locked('switch', 64)], 1000).widths,
    ).toEqual([300, 636, 64]);
  });

  it('takes it when every column is locked: the last of them, so that the table still fills', () => {
    expect(planFit([locked('on', 64), locked('switch', 64)], 500).widths).toEqual([64, 436]);
  });
});

describe('the room that is left', () => {
  const words = (id: string, width: number, whole = width): FitInput => ({
    ...fixed(id, width),
    natural: Math.max(width, whole),
    whole: Math.max(width, whole),
    words: true,
  });
  const menu: FitInput = { ...fixed('menu', 46), trailing: true };
  const table = (count: number): FitInput[] => {
    const kinds = [
      (id: string) => words(id, 124, 170),
      (id: string) => words(id, 150),
      (id: string) => fixed(id, 59),
      (id: string) => fixed(id, 90),
    ];
    return [
      fixed('select', 30, true),
      identity(300),
      ...Array.from({ length: count - 2 }, (_, at) => kinds[at % 4]!(`c${String(at)}`)),
      fixed('age', 59),
      menu,
    ];
  };

  it.each([4, 8, 14])(
    'is given out whole at any width, with %i columns, and the last one ends in its own words',
    (count) => {
      for (const available of [420, 700, 1000, 1190, 1296, 1440, 1568, 1920, 2620, 2880]) {
        const columns = table(count);
        const plan = planFit(columns, available);
        if (plan.scroll) {
          expect(plan.total).toBeGreaterThanOrEqual(available);
          continue;
        }

        expect(plan.total).toBe(available);
        expect(plan.widths.slice(-2)).toEqual([59, 46]);
        // Nothing is cut while another column has more than it asks for.
        const cut = columns.some((input, at) => plan.widths[at]! < (input.whole ?? input.natural));
        const spare = columns.some((input, at) => plan.widths[at]! > input.natural);
        expect(cut && spare).toBe(false);
      }
    },
  );

  it('moves no column by more than the room that came, a pixel at a time', () => {
    for (const count of [4, 8, 14]) {
      let before = planFit(table(count), 1700).widths;
      for (let available = 1701; available < 2700; available += 1) {
        const { widths } = planFit(table(count), available);
        for (const [at, width] of widths.entries()) {
          expect(Math.abs(width - before[at]!)).toBeLessThanOrEqual(1);
        }

        before = widths;
      }
    }
  });

  it('moves nothing when a column takes the width it stands at for the width of the person', () => {
    const columns = table(8);
    const { widths } = planFit(columns, 2100);
    for (const [at, input] of columns.entries()) {
      if (input.utility === true || input.trailing === true) {
        continue;
      }

      const width = widths[at]!;
      const held = columns.map((column, index) =>
        index === at
          ? { ...column, natural: width, min: width, read: width, full: width, user: true }
          : column,
      );
      for (const [index, now] of planFit(held, 2100).widths.entries()) {
        expect(Math.abs(now - widths[index]!)).toBeLessThanOrEqual(1);
      }
    }
  });
});
