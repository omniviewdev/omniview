// From what a column declares and what a sample of its rows measured to the numbers the planner takes (design chapter 13, T3 and T6: the
// floors are measures of text, "after ALL the content around the text").
import { describe, expect, it } from 'vitest';
import {
  CELL_INSET,
  EDGE_INSET,
  FIT_CAP,
  FIT_FLOOR,
  HEAD_MIN,
  SORT_AFFORDANCE,
  fitInputs,
  type FitColumnDeclaration,
} from './fitColumns';
import type { ColumnSample, TextMeasurer } from './sample';

// 7 px a character, the ellipsis one character.
const measure: TextMeasurer = (text) => text.length * 7;
const samples = (entries: Record<string, ColumnSample>) => new Map(Object.entries(entries));

const select: FitColumnDeclaration = {
  id: 'select',
  kind: 'fixed',
  header: '',
  width: 46,
  utility: true,
  sortable: false,
};
const name = (more: Partial<FitColumnDeclaration> = {}): FitColumnDeclaration => ({
  id: 'name',
  kind: 'id',
  header: 'Name',
  sortable: true,
  lead: 36,
  ...more,
});
const age: FitColumnDeclaration = {
  id: 'age',
  kind: 'fixed',
  header: 'Age',
  width: 59,
  sortable: true,
};

describe('fixed columns', () => {
  it('keep their declared width as every floor', () => {
    const [first, , last] = fitInputs(
      [select, name(), age],
      samples({ name: { textWidth: 200, tailWidth: 0 } }),
      measure,
    );
    expect(first).toMatchObject({
      id: 'select',
      kind: 'fixed',
      natural: 46,
      min: 46,
      read: 46,
      full: 46,
      floor: 46,
      utility: true,
    });
    expect(last).toMatchObject({ natural: 59, min: 59, read: 59, full: 59 });
  });
});

describe('the identity column', () => {
  it('measures its natural width as the leading offset, the widest sampled text and the trailing inset', () => {
    const [, identity] = fitInputs(
      [select, name(), age],
      samples({ name: { textWidth: 300, tailWidth: 0 } }),
      measure,
    );
    const lead = CELL_INSET + 36;
    const trail = CELL_INSET;
    expect(identity?.natural).toBe(lead + 300 + trail);
    // The compact floor is 160 px of text as a cell width; the readable and full floors add what surrounds the text.
    expect(identity?.min).toBe(FIT_FLOOR.id);
    expect(identity?.read).toBe(lead + FIT_FLOOR.id + trail);
    expect(identity?.full).toBe(lead + FIT_FLOOR.id + trail);
  });

  it('is never wider than the cap, however long its names', () => {
    const [, identity] = fitInputs(
      [select, name(), age],
      samples({ name: { textWidth: 5000, tailWidth: 0 } }),
      measure,
    );
    expect(identity?.natural).toBe(FIT_CAP);
  });

  it('does not pad a short name up to its floor: the floors never exceed the natural width', () => {
    const [, identity] = fitInputs(
      [select, name({ lead: 0 }), age],
      samples({ name: { textWidth: 40, tailWidth: 0 } }),
      measure,
    );
    expect(identity?.natural).toBeLessThan(FIT_FLOOR.id);
    expect(identity?.min).toBe(identity?.natural);
    expect(identity?.read).toBe(identity?.natural);
    // A table that scrolls still gives the identity the full floor.
    expect(identity?.full).toBe(CELL_INSET + FIT_FLOOR.id + CELL_INSET);
  });

  it('uses the edge inset of 12 px at the first and the last column', () => {
    const [only] = fitInputs(
      [name({ lead: 0, sortable: false })],
      samples({ name: { textWidth: 200, tailWidth: 0 } }),
      measure,
    );
    expect(only?.natural).toBe(EDGE_INSET + 200 + EDGE_INSET);
  });
});

describe('a width the person gave', () => {
  const group: FitColumnDeclaration = { id: 'group', kind: 'flex', header: 'Team', sortable: true };

  it("is the column's width in every floor, whatever its kind, and the planner is told: it counts with the fixed columns", () => {
    const [, identity, text] = fitInputs(
      [select, name({ user: 320 }), { ...group, user: 240 }],
      samples({}),
      measure,
    );
    expect(identity).toEqual({
      id: 'name',
      kind: 'id',
      natural: 320,
      min: 320,
      read: 320,
      full: 320,
      floor: 160,
      user: true,
    });
    expect(text).toMatchObject({
      id: 'group',
      kind: 'flex',
      natural: 240,
      min: 240,
      read: 240,
      full: 240,
      user: true,
    });
  });

  it('is not read from the sample: a column that has a width has no text to measure', () => {
    const [, identity] = fitInputs(
      [select, name({ user: 320 }), age],
      samples({ name: { textWidth: 900, tailWidth: 300 } }),
      measure,
    );
    expect(identity?.natural).toBe(320);
  });

  it("is never under the floor of the column's kind: 160 px for the identity column, 72 for the others (the mock's)", () => {
    const [, identity, text] = fitInputs(
      [
        select,
        name({ user: 50, sortable: false, header: 'N' }),
        { ...group, user: 20, sortable: false, header: 'T' },
      ],
      samples({}),
      measure,
    );
    expect(identity?.natural).toBe(160);
    expect(text?.natural).toBe(72);
  });

  it('is never under what the header needs: its text, the sort affordance and the two insets', () => {
    const long: FitColumnDeclaration = {
      id: 'nominated',
      kind: 'flex',
      header: 'Nominated node',
      sortable: true,
      user: 30,
    };
    const [, , column] = fitInputs([select, name(), long, age], samples({}), measure);
    expect(column?.natural).toBe(
      'Nominated node'.length * 7 + SORT_AFFORDANCE + CELL_INSET + CELL_INSET,
    );
    // At the edge of the table the inset is the edge's.
    const [, , atEnd] = fitInputs([select, name(), long], samples({}), measure);
    expect(atEnd?.natural).toBe(
      'Nominated node'.length * 7 + SORT_AFFORDANCE + CELL_INSET + EDGE_INSET,
    );
  });

  it('is never under the width a fixed column declares: a fixed cell does not clip, so it only grows', () => {
    const status: FitColumnDeclaration = {
      id: 'status',
      kind: 'fixed',
      header: 'Status',
      sortable: true,
      width: 157,
    };
    const [, , narrower, wider] = fitInputs(
      [select, name(), { ...status, user: 100 }, { ...status, id: 'other', user: 200 }],
      samples({}),
      measure,
    );
    expect(narrower?.natural).toBe(157);
    expect(wider?.natural).toBe(200);
  });

  it('has no floor of its kind for a fixed column: what it declares and what its header needs are its floor', () => {
    // `age` declares 59, and its header (the word, the sort affordance, the insets) needs 59.
    const [, , small] = fitInputs([select, name(), { ...age, user: 10 }], samples({}), measure);
    expect(small?.natural).toBe(59);
    // A header wider than what the column declares is the floor.
    const [, , wordy] = fitInputs(
      [
        select,
        name(),
        {
          id: 'nominated',
          kind: 'fixed',
          header: 'Nominated node',
          sortable: false,
          width: 90,
          user: 10,
        },
        age,
      ],
      samples({}),
      measure,
    );
    expect(wordy?.natural).toBe('Nominated node'.length * 7 + CELL_INSET + CELL_INSET);
  });

  it('is a whole number of pixels', () => {
    const [, identity] = fitInputs([select, name({ user: 320.6 }), age], samples({}), measure);
    expect(identity?.natural).toBe(321);
  });
});

// What the table holds a dragged width to is what it holds a width the person gave to: the input says so, so that the drag, which runs outside React with the planner's inputs, does not need the
// measurer the header is measured with.
describe('the narrowest width the person may give a column', () => {
  const status: FitColumnDeclaration = {
    id: 'status',
    kind: 'fixed',
    header: 'Status',
    sortable: true,
    width: 157,
  };
  const nominated: FitColumnDeclaration = {
    id: 'nominated',
    kind: 'flex',
    header: 'Nominated node',
    sortable: true,
  };
  const tail: FitColumnDeclaration = { id: 'tail', kind: 'flex', header: 'Tail', sortable: false };
  const declared = [
    select,
    name({ sortable: false }),
    nominated,
    tail,
    status,
    { ...age, sortable: false },
  ];

  it('is, for a fixed column, the width it declares or what its header needs, whichever is more', () => {
    const inputs = fitInputs(
      [
        select,
        name(),
        status,
        { id: 'wordy', kind: 'fixed', header: 'Nominated node', sortable: false, width: 90 },
        age,
      ],
      samples({}),
      measure,
    );
    expect(inputs[2]?.floor).toBe(157);
    expect(inputs[3]?.floor).toBe('Nominated node'.length * 7 + CELL_INSET + CELL_INSET);
    expect(inputs[4]?.floor).toBe(59);
  });

  it('is, for a text column, 72 px or what its header needs, and 160 px for the identity column', () => {
    const inputs = fitInputs(
      declared,
      samples({
        name: { textWidth: 300, tailWidth: 0 },
        nominated: { textWidth: 40, tailWidth: 0 },
        tail: { textWidth: 400, tailWidth: 0 },
      }),
      measure,
    );
    expect(inputs[1]?.floor).toBe(160);
    expect(inputs[2]?.floor).toBe(
      'Nominated node'.length * 7 + SORT_AFFORDANCE + CELL_INSET + CELL_INSET,
    );
    expect(inputs[3]?.floor).toBe(72);
  });

  it('is the floor a width of the person is held to: the column given a width of 1 px comes out at it', () => {
    const samplesOf = samples({
      name: { textWidth: 300, tailWidth: 0 },
      nominated: { textWidth: 40, tailWidth: 0 },
      tail: { textWidth: 400, tailWidth: 0 },
    });
    const free = fitInputs(declared, samplesOf, measure);
    for (const [index, column] of declared.entries()) {
      const sized = fitInputs(
        declared.map((entry, at) => (at === index ? { ...entry, user: 1 } : entry)),
        samplesOf,
        measure,
      );
      expect(sized[index]?.natural, column.id).toBe(free[index]?.floor);
    }
  });

  it('is the same for a column that has a width: the width does not move it', () => {
    const [, identity, text] = fitInputs(
      [select, name({ user: 320 }), { ...nominated, user: 500 }],
      samples({}),
      measure,
    );
    expect(identity?.floor).toBe(160);
    expect(text?.floor).toBe(
      'Nominated node'.length * 7 + SORT_AFFORDANCE + CELL_INSET + EDGE_INSET,
    );
  });
});

describe('text columns', () => {
  const group: FitColumnDeclaration = { id: 'group', kind: 'flex', header: 'Team', sortable: true };

  it('clip down to 72 px of text', () => {
    const [, , text] = fitInputs(
      [select, name(), group],
      samples({ name: { textWidth: 300, tailWidth: 0 }, group: { textWidth: 180, tailWidth: 0 } }),
      measure,
    );
    expect(text?.min).toBe(FIT_FLOOR.flex);
    expect(text?.read).toBe(CELL_INSET + FIT_FLOOR.flex + EDGE_INSET);
  });

  it('never get narrower than their header, which holds the sort affordance', () => {
    const wide: FitColumnDeclaration = {
      id: 'restarts',
      kind: 'flex',
      header: 'Restarts',
      sortable: true,
    };
    const [, , column] = fitInputs(
      [select, name(), wide],
      samples({ name: { textWidth: 300, tailWidth: 0 }, restarts: { textWidth: 7, tailWidth: 0 } }),
      measure,
    );
    const header = 'Restarts'.length * 7 + SORT_AFFORDANCE + CELL_INSET + EDGE_INSET;
    expect(column?.natural).toBe(header);
    expect(column?.min).toBeGreaterThanOrEqual(header);
  });

  it('keep the end that tells siblings apart: the floor holds the end, an ellipsis and a little of the start (13 COL4)', () => {
    const ids: FitColumnDeclaration = { id: 'ref', kind: 'flex', header: 'Ref', sortable: false };
    const tail = 12 * 7;
    const [, , column] = fitInputs(
      [select, name(), ids],
      samples({ name: { textWidth: 300, tailWidth: 0 }, ref: { textWidth: 400, tailWidth: tail } }),
      measure,
    );
    const kept = tail + 7 + HEAD_MIN;
    expect(kept).toBeGreaterThan(FIT_FLOOR.flex);
    expect(column?.min).toBeGreaterThanOrEqual(kept);
  });

  it('read zero text for a column with nothing in the sample and stay at their header width', () => {
    const empty: FitColumnDeclaration = {
      id: 'node',
      kind: 'flex',
      header: 'Node',
      sortable: false,
    };
    const [, , column] = fitInputs(
      [select, name(), empty],
      samples({ name: { textWidth: 300, tailWidth: 0 } }),
      measure,
    );
    expect(column?.natural).toBe('Node'.length * 7 + CELL_INSET + EDGE_INSET);
  });
});

describe('a text column that draws its own header', () => {
  it('takes its declared width when nothing presses it, and still gives way', () => {
    const [axis] = fitInputs(
      [{ id: 'time', kind: 'flex', header: 'Time', sortable: false, width: 440, draws: true }],
      samples({}),
      measure,
    );
    expect(axis).toMatchObject({ natural: 440 });
    expect(axis!.min).toBeLessThan(440);
  });
});

it('asks for no more than the cap where the text of a flexible column stands in for what it draws', () => {
  const keys: FitColumnDeclaration = { id: 'keys', kind: 'flex', header: 'Keys', sortable: true };
  const wide = samples({ keys: { textWidth: 1100, tailWidth: 0 } });
  expect(fitInputs([keys], wide, measure)[0]?.whole).toBeGreaterThan(1100);
  expect(fitInputs([{ ...keys, guessed: true }], wide, measure)[0]?.whole).toBe(FIT_CAP);
});
