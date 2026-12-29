import { describe, expect, it } from 'vitest';
import {
  changesOf,
  draftOf,
  handing,
  questionOf,
  removed,
  resetField,
  saved,
  turned,
  written as writtenOf,
  type Draft,
} from './draft';
import { createRows, foldable, isOn, isOverridden, itemsOf, type Item } from './items';
import { documentOf, type VisualDocument, type VisualRule } from './rules';
import { CATALOG, documentText, PACK, PACK_IMAGE } from './testing';

// What an override writes. The engine takes each property from the first rule that sets it, the person's before the pack's, so a property that is not written is the pack's: its image, its spoken name.

const documentWith = (...rules: readonly VisualRule[]): VisualDocument =>
  documentOf(documentText(1, ...rules));
const find = (name: string, document = documentWith()): Item =>
  itemsOf(CATALOG, document).find((item) => item.name === name)!;
const written = (item: Item, draft: Draft, document = documentWith()) =>
  saved(document, item, draft);

describe('the entries', () => {
  it('has one for a rule of a resource and its parts, one for a type, and none twice', () => {
    expect(
      itemsOf(CATALOG, documentWith()).map(({ name, heading, matches }) => [
        name,
        heading,
        matches,
      ]),
    ).toEqual([
      ['rover', 'Models', 3],
      ['rover-sport', 'Models', 0],
      ['comet', 'Models', 0],
      ['Widget', 'Types', 2],
    ]);
  });

  it('nests a family under its own rule, and keeps every line a search leaves as it was', () => {
    const rowsOf = createRows();
    const items = itemsOf(CATALOG, documentWith());
    const [models, types] = rowsOf(items);
    expect(foldable([models])).toEqual(['group Models', 'acme/charts/model/rover']);
    const again = rowsOf(
      items.filter((item) => item.text.includes('rover') || item.kind === 'type'),
    );
    expect(again[1]).toBe(types);
    expect(again[0]).not.toBe(models);
    expect(again[0]?.children?.[0]).toBe(models?.children?.[0]);
  });

  it('knows an override written before ids said what it stands over by its conditions, and leaves a rule of its own alone', () => {
    const [lead] = PACK.rules;
    const old: VisualRule = {
      id: 'user/00112233',
      target: lead.target,
      when: lead.when,
      style: { tone: 'red' },
    };
    const own: VisualRule = {
      id: 'user/44556677',
      label: 'Mine',
      target: { provider: 'acme', type: 'acme:widgets' },
      style: { icon: 'box' },
    };
    const items = itemsOf(CATALOG, documentWith(old, own));
    const rover = items.find(({ name }) => name === 'rover');
    expect(rover?.kind === 'rule' && rover.mine.map(({ rule }) => rule?.id)).toEqual([
      'user/00112233',
    ]);
    expect(rover?.shown).toMatchObject({ src: `/_visuals/${PACK_IMAGE}.png`, tone: 'red' });
    expect(items.filter(({ kind }) => kind === 'own').map(({ name }) => name)).toEqual(['Mine']);
  });
});

describe('what an entry says beside its name', () => {
  it('is the group of a type, and nothing for a type of no group', () => {
    const typed = (type: string) => ({
      target: { provider: 'acme', type },
      style: null,
      matches: 0,
    });
    const types = ['acme:parts.example/doors', 'acme:/wheels', 'acme:tools/v2/jacks', '*'].map(
      typed,
    );
    const items = itemsOf({ ...CATALOG, packs: [{ ...PACK, rules: [], types }] }, documentWith());
    expect(items.map(({ name, what }) => [name, what])).toEqual([
      ['doors', ['parts.example']],
      ['wheels', []],
      ['jacks', ['tools/v2']],
      ['Every other type', []],
    ]);
  });
});

describe('an override', () => {
  it('writes a rule for each part as one action, with what differs alone, the order and the inheritance of the pack', () => {
    const item = find('rover');
    const next = written(item, { ...draftOf(item), style: { tone: 'red' } });
    expect(next.rules.map(({ rule }) => rule)).toEqual([
      {
        id: 'user/acme/charts/model/rover',
        target: { provider: 'acme', type: '*' },
        when: [{ field: 'mainModel', op: 'in', values: ['rover', 'rover-se'] }],
        style: { tone: 'red' },
        propagate: true,
        order: 7,
      },
      {
        id: 'user/acme/charts/model/rover/wheel',
        target: { provider: 'acme', type: '*' },
        when: [{ field: 'model', op: 'in', values: ['rover', 'rover-se'] }],
        part: 'wheel',
        style: { tone: 'red' },
        order: 7,
      },
      {
        id: 'user/acme/charts/model/rover/door',
        target: { provider: 'acme', type: '*' },
        when: [{ field: 'model', op: 'in', values: ['rover', 'rover-se'] }],
        part: 'door',
        style: { tone: 'red' },
        order: 7,
      },
    ]);

    const over = find('rover', next);
    expect(over.shown).toEqual({
      src: `/_visuals/${PACK_IMAGE}.png`,
      mode: 'image',
      tone: 'red',
      identity: 'rover',
    });
    expect(changesOf(over, draftOf(over))).toEqual({
      visual: false,
      tone: true,
      identity: false,
      conditions: false,
      parts: false,
      propagate: false,
    });
  });

  it('is gone when each changed field is as the pack has it again', () => {
    const item = find('rover');
    const document = written(item, { ...draftOf(item), style: { tone: 'red', icon: 'rocket' } });
    const over = find('rover', document);
    const one = resetField(over, draftOf(over), 'visual');
    expect(written(over, one, document).rules[0]?.rule?.style).toEqual({ tone: 'red' });
    expect(written(over, resetField(over, one, 'tone'), document).rules).toEqual([]);
  });

  it('says all that it draws where it covers other things than the pack does', () => {
    const item = find('rover');
    const draft = draftOf(item);
    const wider = {
      ...draft,
      conditions: draft.conditions.map((each) => ({ ...each, values: [...each.values, 'mine'] })),
    };
    expect(writtenOf(item, wider).rules[0]?.style).toEqual({
      asset: PACK_IMAGE,
      tone: 'orange',
      identity: 'rover',
    });
    expect(writtenOf(item, { ...wider, style: { icon: 'rocket' } }).rules[1]?.style).toEqual({
      icon: 'rocket',
      tone: 'orange',
      identity: 'rover',
    });
    // The same one after the other window's change of the order of members.
    expect(writtenOf(item, wider).rules[1]?.when).toEqual([
      { field: 'model', op: 'in', values: ['rover', 'rover-se', 'mine'] },
    ]);
  });

  it('stands in place of the pack where its conditions are others', () => {
    const item = find('rover');
    const draft = draftOf(item);
    const narrow = {
      ...draft,
      conditions: draft.conditions.map((each) => ({ ...each, values: ['rover'] })),
    };
    const document = written(item, narrow);
    expect(document.changes.map(({ rule }) => rule)).toEqual(
      PACK.rules.slice(0, 3).map(({ id }) => ({ rule: id, off: true, by: `user/${id}` })),
    );
    const over = find('rover', document);
    expect(changesOf(over, draftOf(over))).toMatchObject({
      conditions: true,
      parts: false,
      propagate: false,
    });
    expect(removed(document, over).changes).toEqual([]);
  });

  it('of fewer parts turns the pack’s rule for the others off, alone and with other changes, and is read back as one', () => {
    const item = find('rover');
    const fewer = { ...draftOf(item), parts: ['', 'door'] };
    const alone = written(item, fewer);
    expect(alone.rules).toEqual([]);
    expect(alone.changes.map(({ rule }) => rule)).toEqual([
      { rule: 'acme/charts/model/rover/wheel', off: true },
    ]);
    expect(isOverridden(find('rover', alone))).toBe(true);
    expect(draftOf(find('rover', alone)).parts).toEqual(['', 'door']);

    const red = written(item, { ...fewer, style: { tone: 'red' } });
    expect(red.rules.map(({ rule }) => rule?.part)).toEqual([undefined, 'door']);
    const over = find('rover', red);
    expect(draftOf(over)).toMatchObject({ parts: ['', 'door'], style: { tone: 'red' } });
    expect(itemsOf(CATALOG, red)).toHaveLength(itemsOf(CATALOG, documentWith()).length);
    const back = written(
      over,
      resetField(over, resetField(over, draftOf(over), 'parts'), 'tone'),
      red,
    );
    expect([back.rules, back.changes]).toEqual([[], []]);
  });

  it('with a visual of its own hands nothing down, not the pack’s either', () => {
    const item = find('rover');
    const own = written(item, { ...draftOf(item), propagate: false, style: { tone: 'red' } });
    expect(own.changes.map(({ rule }) => rule)).toEqual([
      { rule: 'acme/charts/model/rover', own: true, by: 'user/acme/charts/model/rover' },
    ]);
    expect(own.rules[0]?.rule).not.toHaveProperty('propagate');
    expect(draftOf(find('rover', own)).propagate).toBe(false);

    // One written before the pack's could be stopped leaves it to hand its own down, until the person says otherwise.
    const old = find('rover', { ...own, changes: [] });
    expect(draftOf(old).propagate).toBe('pack');
    expect(writtenOf(old, { ...draftOf(old), style: { tone: 'blue' } }).changes).toEqual([]);
  });

  it('that is off is kept off by a change, draws the pack’s visual, and comes back whole', () => {
    const item = find('rover');
    const on = written(item, { ...draftOf(item), parts: ['', 'door'], style: { tone: 'red' } });
    const document = turned(on, find('rover', on), false);
    const off = find('rover', document);
    expect([isOn(off), isOverridden(off), off.shown?.tone]).toEqual([false, true, 'orange']);
    const changed = written(off, { ...draftOf(off), style: { tone: 'blue' } }, document);
    expect(changed.rules.map(({ rule }) => [rule?.enabled, rule?.style.tone])).toEqual([
      [false, 'blue'],
      [false, 'blue'],
    ]);
    expect(changed.changes[0]?.rule?.enabled).toBe(false);
    const back = turned(document, off, true);
    expect([back.rules.map(({ rule }) => rule), back.changes.map(({ rule }) => rule)]).toEqual([
      on.rules.map(({ rule }) => rule),
      on.changes.map(({ rule }) => rule),
    ]);
  });

  it('whose parts differ is a row for each that differs, and a change of one leaves the others', () => {
    const [lead, wheel] = PACK.rules as readonly [
      (typeof PACK.rules)[number],
      (typeof PACK.rules)[number],
    ];
    const own = (rule: typeof lead, style: VisualRule['style']): VisualRule => ({
      id: `user/${rule.id}`,
      target: rule.target,
      when: rule.when,
      part: rule.part,
      style,
    });
    const catalog = {
      ...CATALOG,
      packs: [
        {
          ...PACK,
          rules: PACK.rules.map((rule, at) =>
            at === 0
              ? {
                  ...rule,
                  hits: [
                    { rules: 1, matches: 1 },
                    { rules: 6, matches: 2 },
                  ],
                }
              : rule,
          ),
        },
      ],
    };
    const document = documentWith(
      own(lead, { tone: 'green' }),
      own(wheel, { icon: 'rocket', tone: 'red' }),
    );
    const rows = itemsOf(catalog, document).slice(0, 3);
    expect(rows.map(({ name, matches, shown }) => [name, matches, shown?.tone])).toEqual([
      ['rover', 1, 'green'],
      ['rover, Wheel', 2, 'red'],
      ['rover, Door', 2, 'orange'],
    ]);
    const first = rows[0];
    const next = written(
      first,
      { ...draftOf(first), style: { tone: 'green', identity: 'mine' } },
      document,
    );
    expect(next.rules[1]).toEqual(document.rules[1]);
    // The image of the part is not one of the row for the resource, so nothing there differs from the pack.
    expect(changesOf(first, draftOf(first))).toMatchObject({ conditions: false, parts: false });
  });

  it('keeps its place over a rule whose id is too long to carry, whatever its conditions', () => {
    const id = `acme/charts/model/${'x'.repeat(120)}`;
    const catalog = {
      ...CATALOG,
      packs: [{ ...PACK, rules: [{ ...PACK.rules[0], id, group: id }] }],
    };
    const [item] = itemsOf(catalog, documentWith()) as readonly [Item];
    const draft = draftOf(item);
    const document = written(item, {
      ...draft,
      conditions: draft.conditions.map((each) => ({ ...each, values: ['other'] })),
    });
    const items = itemsOf(catalog, document);
    expect(items.filter(({ kind }) => kind === 'own')).toEqual([]);
    expect(isOverridden(items[0])).toBe(true);
  });

  it('of a type is a style of the type and no rule', () => {
    const item = find('Widget');
    const next = written(item, { ...draftOf(item), style: { tone: 'red' } });
    expect(next.rules).toEqual([]);
    expect(next.types.map(({ rule }) => rule)).toEqual([
      { target: { provider: 'acme', type: 'acme:widgets' }, style: { tone: 'red' } },
    ]);
    const over = find('Widget', next);
    expect(over.shown).toMatchObject({ mode: 'mask', tone: 'red' });
    expect(written(over, resetField(over, draftOf(over), 'tone'), next).types).toEqual([]);
    // One whose pack names the type no more has a row still.
    const gone = itemsOf({ ...CATALOG, packs: [] }, next);
    expect(gone.map(({ name, matches }) => [name, matches])).toEqual([['widgets', null]]);
    expect(removed(next, gone[0]).types).toEqual([]);
  });

  it('is refused when another window changed it since the draft began', () => {
    const item = find('rover');
    const document = written(item, { ...draftOf(item), style: { tone: 'red' } });
    const over = find('rover', document);
    const elsewhere = written(over, { ...draftOf(over), style: { tone: 'blue' } }, document);
    expect(() => written(over, { ...draftOf(over), style: { tone: 'green' } }, elsewhere)).toThrow(
      'changed in another window',
    );
  });
});

describe('a rule of the person’s own', () => {
  const rule = (id: string, over: Partial<VisualRule> = {}): VisualRule => ({
    id,
    label: 'Mine',
    target: { provider: 'acme', type: 'acme:widgets' },
    style: { icon: 'box' },
    ...over,
  });
  const owns = (...rules: readonly VisualRule[]) =>
    itemsOf(CATALOG, documentWith(...rules)).flatMap((item) =>
      item.kind === 'own' ? [item.stored.length] : [],
    );

  it('for a part alone says which beside its name, which stays what it is called', () => {
    const items = itemsOf(
      CATALOG,
      documentWith(rule('user/a'), rule('user/a/door', { part: 'door', enabled: false })),
    );
    expect(items.slice(0, 2).map(({ name }) => name)).toEqual(['Mine', 'Mine, Door']);
    expect(draftOf(items[1]).name).toBe('Mine');
  });

  it('is one with those for its parts whatever their orders, and not with one that says another thing', () => {
    expect(
      owns(rule('user/a', { order: 0 }), rule('user/a/door', { part: 'door', order: 1 })),
    ).toEqual([2]);
    expect(
      owns(rule('user/a'), rule('user/a/door', { part: 'door', style: { icon: 'rocket' } })),
    ).toEqual([1, 1]);
    expect(owns(rule('user/a'), rule('user/a/door', { part: 'door', enabled: false }))).toEqual([
      1, 1,
    ]);
    expect(owns(rule('user/a'), rule('user/a', { label: 'Other' }))).toEqual([1, 1]);
  });
});

describe('the question for the matches', () => {
  it('asks about an untouched entry by the rules of its pack, and about an override by what stands in for them', () => {
    const ids = PACK.rules.slice(0, 3).map(({ id }) => id);
    const item = find('rover');
    expect(questionOf(item, undefined)).toMatchObject({
      rules: [],
      drops: [],
      packs: ids.map((rule) => ({ rule })),
    });
    const document = written(item, {
      ...draftOf(item),
      parts: ['', 'door'],
      style: { tone: 'red' },
    });
    const over = find('rover', document);
    const back = questionOf(over, resetField(over, draftOf(over), 'tone'));
    expect(back?.drops).toEqual([
      'user/acme/charts/model/rover',
      'user/acme/charts/model/rover/door',
    ]);
    expect(back?.packs?.map(({ off }) => off)).toEqual([undefined, true, undefined]);
    expect(questionOf(find('Widget'), undefined)?.types).toHaveLength(1);
  });
});

describe('what an older release leaves behind', () => {
  const over = (document: VisualDocument, style: Draft['style'] = { tone: 'red' }) => {
    const item = find('rover', document);
    const draft = draftOf(item);
    const [first, ...others] = draft.conditions;
    return written(
      item,
      { ...draft, style, conditions: [{ ...first, values: ['mine'] }, ...others] },
      document,
    );
  };

  it('is a change without the rule that it was made for, which is no change', () => {
    const made = over(documentWith());
    expect(made.changes.map(({ rule }) => [rule?.off, rule?.by])).toEqual([
      [true, 'user/acme/charts/model/rover'],
      [true, 'user/acme/charts/model/rover/wheel'],
      [true, 'user/acme/charts/model/rover/door'],
    ]);
    const rover = find('rover', { ...made, rules: [] });
    expect(isOverridden(rover)).toBe(false);
    expect(rover.shown).toMatchObject({ tone: 'orange' });
    expect(changesOf(rover, draftOf(rover)).parts).toBe(false);
    // The next thing written takes its place, and a removal takes it away.
    expect(over({ ...made, rules: [] }).changes).toHaveLength(3);
    expect(removed({ ...made, rules: [] }, rover).changes).toEqual([]);
  });

  it('ties a part that is left out to the rule for the others, and to nothing where there is none', () => {
    const item = find('rover');
    const draft = { ...draftOf(item), parts: ['', 'wheel'] };
    expect(writtenOf(item, draft).changes).toEqual([
      { rule: 'acme/charts/model/rover/door', off: true },
    ]);
    expect(writtenOf(item, { ...draft, style: { tone: 'red' } }).changes).toEqual([
      { rule: 'acme/charts/model/rover/door', off: true, by: 'user/acme/charts/model/rover' },
    ]);
  });
});

describe('a change of a pack that stands over nothing', () => {
  const documentOver = (over: unknown) => documentOf(documentText(1), JSON.stringify(over));
  const own = (document: VisualDocument, issues: typeof CATALOG.overrideIssues = []) =>
    itemsOf({ ...CATALOG, overrideIssues: issues }, document).filter(({ kind }) => kind === 'own');

  it('has a line that says so and can be deleted', () => {
    const document = documentOver({
      version: 1,
      types: [
        { target: { provider: 'acme', type: 'acme:widgets' }, style: { tone: 'red' } },
        { target: 7 },
      ],
      packs: [{ rule: 'acme/charts/model/gone', off: true }, { rule: 'acme/charts/model/comet' }],
    });
    const items = own(document, [
      { index: 1, message: 'No target.' },
      { index: 3, rule: 'acme/charts/model/comet', message: 'The change changes nothing.' },
    ]);
    expect(items.map((item) => [item.name, item.kind === 'own' && item.issue])).toEqual([
      ['Unreadable type', 'No target.'],
      ['acme/charts/model/gone', 'No pack has this rule.'],
      ['acme/charts/model/comet', 'The change changes nothing.'],
    ]);
    const left = items.reduce((held, item) => removed(held, item), document);
    expect(left.types).toHaveLength(1);
    expect(left.changes).toEqual([]);
  });

  it('is of the rule that it was made for while the pack is away, and stays with it', () => {
    const item = find('rover');
    const draft = draftOf(item);
    const made = written(item, { ...draft, style: { tone: 'red' }, parts: ['', 'wheel'] });
    const away = itemsOf({ ...CATALOG, packs: [] }, made);
    expect(away).toHaveLength(1);
    const next = written(away[0], { ...draftOf(away[0]), style: { tone: 'blue' } }, made);
    expect(next.changes.map(({ text }) => text)).toEqual(made.changes.map(({ text }) => text));
  });
});

describe('what the resource hands down', () => {
  it('is the pack’s own until the conditions are others', () => {
    const [lead] = PACK.rules;
    const item = find(
      'rover',
      documentWith({ id: 'user/1', target: lead.target, when: lead.when, style: { tone: 'red' } }),
    );
    const draft = draftOf(item);
    expect(handing(item, draft)).toBe('pack');
    const [first] = draft.conditions;
    expect(handing(item, { ...draft, conditions: [{ ...first, values: ['x'] }] })).toBe(false);
  });
});

describe('a rule that the engine refuses', () => {
  it('has no force, nor has what was changed of the pack for it, and is an entry by itself', () => {
    const item = find('rover');
    const made = written(item, { ...draftOf(item), style: { tone: 'red' }, parts: ['', 'wheel'] });
    const items = itemsOf(
      { ...CATALOG, userIssues: [{ index: 0, message: 'Not this one.' }] },
      made,
    ).filter((each) => each.kind === 'rule' && each.id === 'model/rover');
    expect(items.map((each) => [each.name, isOn(each), each.shown?.tone])).toEqual([
      ['rover', false, 'orange'],
      ['rover, Wheel', true, 'red'],
      ['rover, Door', true, 'orange'],
    ]);
  });
});
