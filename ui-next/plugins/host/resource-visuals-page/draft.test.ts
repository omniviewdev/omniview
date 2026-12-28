import { describe, expect, it } from 'vitest';
import { changesOf, draftOf, questionOf, resetField, rulesOf, saved, type Draft } from './draft';
import { createRows, foldable, itemsOf, type Item } from './items';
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
    expect(rulesOf(item, wider)[0]?.style).toEqual({
      asset: PACK_IMAGE,
      tone: 'orange',
      identity: 'rover',
    });
    expect(rulesOf(item, { ...wider, style: { icon: 'rocket' } })[1]?.style).toEqual({
      icon: 'rocket',
      tone: 'orange',
      identity: 'rover',
    });
    // The same one after the other window's change of the order of members.
    expect(rulesOf(item, wider)[1]?.when).toEqual([
      { field: 'model', op: 'in', values: ['rover', 'rover-se', 'mine'] },
    ]);
  });

  it('of fewer parts leaves the others to the pack, and alone changes nothing', () => {
    const item = find('rover');
    const fewer = { ...draftOf(item), parts: ['', 'door'] };
    expect(rulesOf(item, fewer)).toEqual([]);
    expect(rulesOf(item, { ...fewer, style: { tone: 'red' } }).map((rule) => rule.part)).toEqual([
      undefined,
      'door',
    ]);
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

describe('the question for the matches', () => {
  it('asks what an untouched entry matches with rules that the engine takes', () => {
    const question = questionOf(find('rover'), undefined);
    expect(question?.rules?.map(({ id }) => id)).toEqual(
      ['', '/wheel', '/door'].map((part) => `user/acme/charts/model/rover${part}`),
    );
    expect(question?.rules?.[0]?.style.asset).toBe(PACK_IMAGE);
    expect(questionOf(find('Widget'), undefined)?.types).toHaveLength(1);
  });
});
