// The plan while a column is dragged, and how far it may be dragged. Both are the planner's own arithmetic over the inputs the last commit drew from: no DOM,
// no React. What a drag writes and when React hears of it is in DataTable.resize.test.tsx.
import { describe, expect, it } from 'vitest';
import { planFit, type FitInput } from '../TableFit/planFit';
import { MAX_WIDTH, planWith, widthLimits } from './resize';

const fixed = (id: string, width: number, more: Partial<FitInput> = {}): FitInput => ({
  id,
  kind: 'fixed',
  natural: width,
  min: width,
  read: width,
  full: width,
  floor: width,
  ...more,
});
// A name column of 400 px natural width: 48 px before the text, 160 px of text at the least, 22 px after it.
const identity = (natural = 400): FitInput => ({
  id: 'name',
  kind: 'id',
  natural,
  min: 160,
  read: Math.min(natural, 48 + 160 + 22),
  full: 48 + 160 + 22,
  floor: 160,
});
const text = (id: string, natural: number, floor = 72): FitInput => ({
  id,
  kind: 'flex',
  natural,
  min: 72,
  read: 100,
  full: 100,
  floor,
});

const select = fixed('select', 46, { utility: true });
const commands = fixed('actions', 40, { trailing: true });
const withCommands = [
  select,
  identity(),
  text('group', 200),
  text('owner', 240),
  fixed('count', 72),
  fixed('note', 80),
  commands,
];
const withoutCommands = withCommands.slice(0, -1);
const IDENTITY = 1;
const GROUP = 2;

describe('the plan while a column is dragged', () => {
  it('gives the column the width asked for, whatever its kind, and the text columns share what is left', () => {
    const resting = planFit(withCommands, 1117);
    const plan = planWith(withCommands, GROUP, 320, 1117);
    expect(plan.widths[GROUP]).toBe(320);
    expect(plan.total).toBe(1117);
    // The identity and the other text column give up what the dragged one took, in proportion to their natural widths.
    expect(plan.widths[IDENTITY]).toBeLessThan(resting.widths[IDENTITY] ?? 0);
    expect(plan.widths[3]).toBeLessThan(resting.widths[3] ?? 0);
    // What is fixed never moves.
    expect([plan.widths[0], plan.widths[4], plan.widths[5], plan.widths[6]]).toEqual([
      46, 72, 80, 40,
    ]);
  });

  it('does not touch the inputs it is given', () => {
    const before = JSON.stringify(withCommands);
    planWith(withCommands, GROUP, 320, 1117);
    expect(JSON.stringify(withCommands)).toBe(before);
  });

  it('keeps the kind of the column: an identity column made wider is still the column that is pinned', () => {
    const plan = planWith(withCommands, IDENTITY, 600, 1117);
    expect(plan.widths[IDENTITY]).toBe(600);
    expect(plan.pinned.slice(0, 3)).toEqual([true, true, false]);
  });
});

// The pins hold across a run of widths, and the width the column has is in it: both ends are searched outward from there. A column declared before the identity is pinned with it only while the two together
// stay within half of the container, so narrowing a wide identity can add a pin as widening it can drop one.
describe('how far a column may be dragged where narrowing it pins more', () => {
  const kind = fixed('kind', 60);
  const inputs = [select, kind, identity(400), text('group', 200), text('owner', 240)];
  const NAME = 2;
  const limits = (available: number, slot = NAME) =>
    widthLimits({ inputs, plan: planFit(inputs, available), available }, slot);

  it('keeps the pins the plan has at the width it has: the selection column and the identity, and not the column between them', () => {
    expect(planFit(inputs, 900).pinned).toEqual([true, false, true, false, false]);
  });

  it('is held to the run of widths where those pins hold, and not to the floor the first pin that narrowing adds would leave it: 345 to 758 px of 900', () => {
    const resting = planFit(inputs, 900);
    const { floor, ceiling } = limits(900);

    // The selection column, the column before the identity and the identity take half of 900 px at 344: it is pinned with them from there down.
    expect(floor).toBe(345);
    expect(planWith(inputs, NAME, floor, 900).pinned).toEqual(resting.pinned);
    expect(planWith(inputs, NAME, floor - 1, 900).pinned).toEqual([true, true, true, false, false]);
    // The selection column and the identity leave 96 px of the 900 for the rest at 758: past it nothing is pinned.
    expect(ceiling).toBe(758);
    expect(planWith(inputs, NAME, ceiling, 900).pinned).toEqual(resting.pinned);
    expect(planWith(inputs, NAME, ceiling + 1, 900).pinned.some((pinned) => pinned)).toBe(false);
    expect(floor).toBeLessThanOrEqual(resting.widths[NAME] ?? 0);
    expect(ceiling).toBeGreaterThanOrEqual(resting.widths[NAME] ?? 0);
  });

  it('is held to the floor, as before, where narrowing it adds no pin', () => {
    // The column before the identity is wide: the identity can only be pinned with the selection column, narrow or wide.
    const wide = [
      select,
      fixed('kind', 300),
      identity(400),
      text('group', 200),
      text('owner', 240),
    ];
    const plan = planFit(wide, 900);
    expect(plan.pinned).toEqual([true, false, true, false, false]);
    expect(widthLimits({ inputs: wide, plan, available: 900 }, NAME).floor).toBe(160);
  });
});

describe('how far a column may be dragged', () => {
  const limits = (inputs: readonly FitInput[], slot: number, available: number) =>
    widthLimits({ inputs, plan: planFit(inputs, available), available }, slot);

  it('is down to the floor the fit gave the column, and up to 800 px', () => {
    expect(limits(withCommands, GROUP, 1117)).toEqual({ floor: 72, ceiling: MAX_WIDTH });
    expect(MAX_WIDTH).toBe(800);
    expect(limits([select, identity(), text('owner', 240, 139)], 2, 1117).floor).toBe(139);
    expect(limits(withCommands, IDENTITY, 1117).floor).toBe(160);
  });

  it('holds the identity column to the width that keeps it pinned: the room, less the 96 px a pinned group leaves and what is pinned with it', () => {
    for (const available of [700, 1117]) {
      const inputs = withoutCommands;
      const { ceiling } = limits(inputs, IDENTITY, available);
      // The selection column is pinned with it: 46 px.
      expect(ceiling).toBe(Math.min(MAX_WIDTH, available - 96 - 46));
      const pinned = planFit(inputs, available).pinned;
      expect(planWith(inputs, IDENTITY, ceiling, available).pinned).toEqual(pinned);
    }
  });

  it('and one pixel more would drop the pinned set', () => {
    const inputs = withoutCommands;
    const { ceiling } = limits(inputs, IDENTITY, 700);
    expect(ceiling).toBe(558);
    expect(planWith(inputs, IDENTITY, ceiling + 1, 700).pinned.some((pinned) => pinned)).toBe(
      false,
    );
  });

  it('holds it lower by the commands that end the row, which the planner keeps in reach before it keeps the identity pinned', () => {
    const { ceiling } = limits(withCommands, IDENTITY, 700);
    expect(ceiling).toBe(700 - 96 - 46 - 40);
    expect(planWith(withCommands, IDENTITY, ceiling, 700).pinned).toEqual(
      planFit(withCommands, 700).pinned,
    );
    expect(planWith(withCommands, IDENTITY, ceiling + 1, 700).pinned.some((pinned) => pinned)).toBe(
      false,
    );
  });

  it('holds a column pinned with the identity too: what is declared before the identity is pinned with it while the group takes half the container at most', () => {
    const inputs = [
      select,
      fixed('mark', 60),
      identity(),
      text('group', 400),
      text('owner', 400),
      fixed('count', 72),
    ];
    const resting = planFit(inputs, 1117);
    expect(resting.pinned).toEqual([true, true, true, false, false, false]);
    const { ceiling } = limits(inputs, 1, 1117);
    expect(planWith(inputs, 1, ceiling, 1117).pinned).toEqual(resting.pinned);
    expect(planWith(inputs, 1, ceiling + 1, 1117).pinned).not.toEqual(resting.pinned);
  });

  it('holds no column that is not pinned', () => {
    expect(limits(withCommands, GROUP, 700).ceiling).toBe(MAX_WIDTH);
    expect(limits(withCommands, 4, 700).ceiling).toBe(MAX_WIDTH);
  });

  it('has nothing to hold where nothing is pinned: a container that is too narrow for a pinned group', () => {
    expect(planFit(withCommands, 250).pinned.some((pinned) => pinned)).toBe(false);
    expect(limits(withCommands, IDENTITY, 250).ceiling).toBe(MAX_WIDTH);
  });
});
