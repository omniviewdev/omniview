import { describe, expect, it, vi } from 'vitest';
import { compileSchema, type CompiledSchema } from './schema';
import type * as Schema from './schema';
import { createFormStore } from './store';
import { manualClock, makeForm, succeeded } from './testing';
import type { FormState } from './types';

// Every compilation is counted: a store that compiled again, to start or for a keystroke, shows in the count.
vi.mock('./schema', async (importOriginal) => {
  const actual = await importOriginal<typeof Schema>();
  return { ...actual, compileSchema: vi.fn(actual.compileSchema) };
});

// Scale: a form of 500 fields. One keystroke is bounded work: the field's own check, the fields that must equal it, and the conditions that read it, and the fields that did not change
// keep their identity so a view draws only the rows that did. The work is counted, never timed: by the store's counters, and by how often a field's definition is read, which every pass over
// the whole form does. A pass per field, inside another, reads 500 times more than any bound here.

const CONTROLLERS = 20;

// How many times the definition of a field may be read, per field of the form. A constant each: the work is linear in the fields. Measured: 4.2 to compile, 53 to start (each field is built),
// 4.4 for the worst keystroke (the passes that make the snapshot).
const COMPILE_READS_PER_FIELD = 6;
const START_READS_PER_FIELD = 60;
const KEYSTROKE_READS_PER_FIELD = 6;

/** 20 controllers, each read by 5 fields; 360 texts, 30 numbers, 50 switches, 40 more texts that read nothing: 500 fields. */
function bigSchema(): unknown {
  const fields: Array<Record<string, unknown>> = [];
  for (let at = 0; at < CONTROLLERS; at += 1) {
    fields.push({
      id: `c${String(at)}`,
      kind: 'text',
      label: `Controller ${String(at)}`,
      constraints: { maxLength: 40 },
    });
  }

  for (let at = 0; at < 100; at += 1) {
    fields.push({
      id: `d${String(at)}`,
      kind: 'text',
      visibleWhen: { field: `c${String(at % CONTROLLERS)}`, empty: false },
      constraints: { required: true, maxLength: 20, pattern: '[a-z0-9 ]*' },
    });
  }

  for (let at = 0; at < 300; at += 1) {
    fields.push({
      id: `t${String(at)}`,
      kind: 'text',
      constraints: { required: at % 2 === 0, maxLength: 30 },
    });
  }

  for (let at = 0; at < 30; at += 1) {
    fields.push({
      id: `n${String(at)}`,
      kind: 'number',
      default: 5,
      constraints: { min: 1, max: 100, integer: true },
    });
  }

  for (let at = 0; at < 50; at += 1) {
    fields.push({ id: `b${String(at)}`, kind: 'boolean' });
  }

  return { sections: [{ fields }] };
}

const sameObjects = (a: FormState, b: FormState): number =>
  a.fields.filter((field, at) => field === b.fields[at]).length;

/** `target` as it is, with every property read of it counted in `reads`. */
const counted = <T extends Record<string, unknown>>(target: T, reads: { count: number }): T =>
  new Proxy(target, {
    get: (from, key, receiver) => {
      reads.count += 1;
      return Reflect.get(from, key, receiver) as unknown;
    },
  });

/** The compiled schema with every read of a field's definition counted: the store's lists hold the same counted definitions as its sections. */
function countedFields(schema: CompiledSchema, reads: { count: number }): CompiledSchema {
  const fields = new Map(schema.fields.map((field) => [field, counted(field, reads)]));
  return {
    ...schema,
    fields: schema.fields.map((field) => fields.get(field)!),
    sections: schema.sections.map((section) => ({
      ...section,
      fields: section.fields.map((field) => fields.get(field)!),
    })),
  };
}

describe('a form of 500 fields', () => {
  it('has 500 fields, compiles each in a constant number of reads, and starts by building each once and running only the conditions there are', () => {
    const reads = { count: 0 };
    const raw = bigSchema() as { sections: Array<{ fields: Array<Record<string, unknown>> }> };
    const compiled = compileSchema({
      sections: raw.sections.map((section) => ({
        fields: section.fields.map((field) => counted(field, reads)),
      })),
    });
    if (!compiled.ok) {
      throw new Error(compiled.detail);
    }

    expect(compiled.schema.fields.length).toBe(500);
    expect(reads.count).toBeLessThanOrEqual(500 * COMPILE_READS_PER_FIELD);

    reads.count = 0;
    const store = createFormStore({
      schema: countedFields(compiled.schema, reads),
      scheduler: manualClock().scheduler,
      submit: async () => succeeded,
    });
    expect(store.stats()).toMatchObject({
      built: 500,
      validations: 500,
      conditions: 100,
      remote: 0,
      notified: 0,
    });
    expect(reads.count).toBeLessThanOrEqual(500 * START_READS_PER_FIELD);
  });

  it('answers one keystroke in a controller with the work that depends on it and nothing else: its own check, and the five conditions that read it', () => {
    const { store } = makeForm(bigSchema());
    const before = store.stats();
    const snapshot = store.getSnapshot();
    store.setValue('c3', 'x');
    const after = store.stats();
    expect(after.conditions - before.conditions).toBe(5);
    expect(after.validations - before.validations).toBe(1);
    expect(after.remote - before.remote).toBe(0);
    expect(after.built - before.built).toBeLessThanOrEqual(6);
    expect(after.notified - before.notified).toBe(1);
    expect(sameObjects(snapshot, store.getSnapshot())).toBeGreaterThanOrEqual(500 - 6);
    store.setValue('c3', 'xy');
    expect(store.stats().conditions - after.conditions).toBe(5);
  });

  it('answers one keystroke in a field that nothing reads with one check and one field made', () => {
    const { store } = makeForm(bigSchema());
    const before = store.stats();
    store.setValue('t10', 'typed');
    const after = store.stats();
    expect(after.conditions - before.conditions).toBe(0);
    expect(after.validations - before.validations).toBe(1);
    expect(after.built - before.built).toBe(1);
  });

  it('tells a listener once per keystroke, and a listener that only watches one field is not told about another', () => {
    const { store } = makeForm(bigSchema());
    let all = 0;
    let one = 0;
    store.subscribe(() => {
      all += 1;
    });
    store.subscribeTo(
      (state) => state.fields[5]?.value,
      () => {
        one += 1;
      },
    );
    for (let at = 0; at < 10; at += 1) {
      store.setValue('t10', `v${String(at)}`);
    }

    expect({ all, one }).toEqual({ all: 10, one: 0 });
  });

  it('takes two hundred keystrokes in controllers and two hundred in texts, each in one pass of bounded size over the form, without compiling again', () => {
    vi.mocked(compileSchema).mockClear();
    const compiled = compileSchema(bigSchema());
    if (!compiled.ok) {
      throw new Error(compiled.detail);
    }

    const reads = { count: 0 };
    const store = createFormStore({
      schema: countedFields(compiled.schema, reads),
      scheduler: manualClock().scheduler,
      submit: async () => succeeded,
    });
    const before = store.stats();
    let worst = 0;
    const type = (id: string, text: string) => {
      reads.count = 0;
      store.setValue(id, text);
      worst = Math.max(worst, reads.count);
    };

    for (let at = 0; at < 200; at += 1) {
      type(`c${String(at % CONTROLLERS)}`, `value ${String(at)}`);
      type(`t${String(at)}`, `text ${String(at)}`);
    }

    const after = store.stats();
    // Five conditions for each controller keystroke and one check for every keystroke; one field built for each, and the five behind each controller once, when they first show.
    expect({
      conditions: after.conditions - before.conditions,
      validations: after.validations - before.validations,
      built: after.built - before.built,
    }).toEqual({ conditions: 1000, validations: 400, built: 500 });
    expect(worst).toBeLessThanOrEqual(500 * KEYSTROKE_READS_PER_FIELD);
    expect(compileSchema).toHaveBeenCalledTimes(1);
  });

  it('runs no check for a field that was not changed, however many fields there are: the counts do not grow with the form', () => {
    const small = makeForm({
      sections: [
        {
          fields: [
            { id: 'c0', kind: 'text' },
            { id: 'd0', kind: 'text', visibleWhen: { field: 'c0', empty: false } },
          ],
        },
      ],
    });
    const big = makeForm(bigSchema());
    const delta = (fixture: typeof small): number => {
      const start = fixture.store.stats();
      fixture.store.setValue('c0', 'x');
      return fixture.store.stats().conditions - start.conditions;
    };

    expect(delta(big)).toBe(delta(small) * 5);
  });
});
