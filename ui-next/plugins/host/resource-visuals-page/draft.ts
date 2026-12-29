import type { TileVisual } from '@omniviewdev/kit';
import {
  factName,
  isBare,
  modesOf,
  overlaid,
  overrideId,
  seenOf,
  type Item,
  type OwnItem,
  type RuleItem,
} from './items';
import {
  type Seen,
  type VisualCatalog,
  type VisualDocument,
  type VisualFactField,
  type VisualFactKind,
  type VisualPackChange,
  type VisualPackRule,
  type VisualPreviewDraft,
  type VisualRule,
  type VisualRuleStyle,
  type VisualScalar,
  type VisualSelector,
  type VisualTarget,
  withEntry,
  withoutType,
  withType,
} from './rules';

// What a person is changing of one entry, and the rules it becomes. Over a pack's rule only what differs is written: a property the person did not touch stays the pack's, its image and its identity among them, and follows the pack when it changes.
// Only where the conditions are others are the pack's own values written too, because the rule then stands in place of the pack's and covers things that one does not. What no rule can say is written as a change of the pack's rule itself: for a part that
// is left out it is off, and for a resource with a visual of its own it hands nothing down.

/** A condition as the form has it. `fields`: the fact it reads, by part, because a pack's rule for a part reads a fact of another name. No values: the fact is present. */
export type Condition = {
  readonly id: number;
  readonly fields: Readonly<Record<string, string>>;
  readonly key: string | undefined;
  readonly values: readonly string[];
  readonly kind: VisualFactKind | undefined;
};

export type Draft = {
  readonly name: string;
  readonly target: VisualTarget | undefined;
  /** What the person set; over a pack, what differs from it. */
  readonly style: VisualRuleStyle;
  readonly conditions: readonly Condition[];
  /** What it is for: `''` the resource itself, and the categories of its parts. */
  readonly parts: readonly string[];
  /** Whether what the resource owns has the same visual. `pack`: it has the pack's own, which a rule written before this could be changed leaves so. */
  readonly propagate: boolean | 'pack';
  /** What the person had of the entry when the draft began: a save fails when another window changed it since. */
  readonly seen: Seen;
};

let conditionIds = 0;

function kindOf(selector: VisualSelector): VisualFactKind | undefined {
  const first = selector.value ?? selector.values?.[0];
  return selector.key !== undefined
    ? 'stringMap'
    : typeof first === 'number'
      ? 'number'
      : typeof first === 'boolean'
        ? 'bool'
        : undefined;
}

export const newCondition = (
  fields: Readonly<Record<string, string>>,
  kind: VisualFactKind | undefined,
): Condition => ({
  id: ++conditionIds,
  fields,
  key: kind === 'stringMap' ? '' : undefined,
  values: [''],
  kind,
});

type Conditional = Pick<VisualRule, 'when' | 'part'>;

/** The conditions of the rules of one entry, which say the same of each part. */
function conditionsOf(rules: readonly Conditional[]): readonly Condition[] {
  return (rules[0]?.when ?? []).map((selector, at) => ({
    id: ++conditionIds,
    fields: Object.fromEntries(
      rules.map((rule) => [rule.part ?? '', rule.when?.[at]?.field ?? selector.field]),
    ),
    key: selector.key,
    values: (selector.op === 'in'
      ? (selector.values ?? [])
      : selector.value === undefined
        ? []
        : [selector.value]
    ).map(String),
    kind: kindOf(selector),
  }));
}

function scalarOf(kind: VisualFactKind | undefined, text: string): VisualScalar {
  if (kind === 'bool') {
    return text === 'true';
  }

  const number = Number(text);
  return kind === 'number' && text.trim() !== '' && Number.isFinite(number) ? number : text;
}

function selectorOf(condition: Condition, part: string): VisualSelector {
  const field = condition.fields[part] ?? Object.values(condition.fields)[0] ?? '';
  const key = condition.key === undefined ? {} : { key: condition.key };
  const values = [...new Set(condition.values.filter((value) => value !== ''))].map((text) =>
    scalarOf(condition.kind, text),
  );
  const [first] = values;
  return first === undefined
    ? { field, ...key, op: 'present' }
    : values.length === 1
      ? { field, ...key, op: 'eq', value: first }
      : { field, ...key, op: 'in', values };
}

export const labelOf = ({ fields, key }: Condition): string =>
  `${factName(Object.values(fields))}${key === undefined || key === '' ? '' : ` ${key}`}`;

/** What a condition tests, without the form's own ids and with one value and a list of one value read alike. */
const conditionsText = (conditions: readonly Condition[], parts: readonly string[]): string =>
  JSON.stringify(parts.map((part) => conditions.map((condition) => selectorOf(condition, part))));

const partsOf = (rules: readonly Conditional[]): readonly string[] =>
  rules.map((rule) => rule.part ?? '');

/** A pack's rule hands its style to what the resource owns when it names an identity and does not say otherwise. */
export const inherits = (rules: readonly VisualPackRule[]): boolean =>
  rules.some(
    (rule) =>
      rule.part === undefined && rule.propagate !== false && (rule.style?.identity ?? '') !== '',
  );

/** `style` with the properties that it sets alone. */
const without = (style: VisualRuleStyle): VisualRuleStyle =>
  Object.fromEntries(Object.entries(style).filter(([, held]) => held !== undefined && held !== ''));

/** `style` without what the pack says already. */
export function changedStyle(item: Item, style: VisualRuleStyle): VisualRuleStyle {
  if (item.kind === 'own') {
    return without(style);
  }

  const { base } = item;
  const asset = item.kind === 'rule' ? item.rules[0]?.asset : item.type.asset;
  // A pack's image is drawn before its glyph, so the same glyph is the pack's only where it has no image.
  const own =
    style.asset !== undefined
      ? style.asset !== asset
      : style.icon !== undefined && (style.icon !== base.icon || asset !== undefined);
  return without({
    icon: own ? style.icon : undefined,
    asset: own ? style.asset : undefined,
    tone: style.tone === base.tone ? undefined : style.tone,
    identity: style.identity?.trim() === base.identity ? undefined : style.identity?.trim(),
  });
}

/** Everything a pack's rule draws, as a rule of the person's says it. */
const wholeStyle = (item: Exclude<Item, OwnItem>): VisualRuleStyle =>
  without({
    icon: item.base.icon,
    asset: item.kind === 'rule' ? item.rules[0]?.asset : item.type.asset,
    tone: item.base.tone,
    identity: item.base.identity,
  });

/** What the resource of a pack's rule hands to what it owns, as the person has it. */
function handedDown(item: RuleItem): Draft['propagate'] {
  const lead = item.rules.find((rule) => rule.part === undefined);
  const mine = item.mine.find(({ rule }) => rule?.part === undefined)?.rule;
  const change = item.changes.find(({ rule }) => rule?.rule === lead?.id)?.rule;
  if (lead === undefined || mine?.propagate === true) {
    return lead !== undefined;
  }

  return inherits(item.rules) && change?.own !== true && change?.off !== true
    ? mine === undefined || 'pack'
    : false;
}

/** What the resource hands down once the draft is saved: a rule with conditions of its own stands in place of the pack's, which then hands down nothing. */
export const handing = (item: Item, draft: Draft): Draft['propagate'] =>
  draft.propagate === 'pack' && changesOf(item, draft).conditions ? false : draft.propagate;

/** The draft an entry starts from: what the person has of it already. */
export function draftOf(item: Item): Draft {
  const seen = seenOf(item);
  if (item.kind === 'type') {
    return {
      name: item.name,
      target: item.type.target,
      style: changedStyle(item, item.mine?.rule?.style ?? {}),
      conditions: [],
      parts: [''],
      propagate: false,
      seen,
    };
  }

  const mine = seen.rules.flatMap(({ rule }) => (rule === undefined ? [] : [rule]));
  if (item.kind === 'own') {
    return {
      name: mine[0]?.label ?? item.name,
      target: mine[0]?.target,
      style: changedStyle(item, mine[0]?.style ?? {}),
      conditions: conditionsOf(mine),
      parts: mine.length === 0 ? [''] : partsOf(mine),
      propagate: mine.some((rule) => rule.propagate === true),
      seen,
    };
  }

  const covered = new Set(partsOf(mine));
  const off = new Set(item.changes.flatMap(({ rule }) => (rule?.off === true ? [rule.rule] : [])));
  return {
    name: item.name,
    target: item.rules[0]?.target,
    style: changedStyle(item, mine[0]?.style ?? {}),
    // A part without a rule of the person's reads the fact that the pack's does.
    conditions: conditionsOf([
      ...mine,
      ...item.rules.filter((rule) => !covered.has(rule.part ?? '')),
    ]),
    parts: partsOf(item.rules.filter((rule) => covered.has(rule.part ?? '') || !off.has(rule.id))),
    propagate: handedDown(item),
    seen,
  };
}

/** Which of an entry's fields the person has changed over its pack. */
export type Changed = {
  readonly visual: boolean;
  readonly tone: boolean;
  readonly identity: boolean;
  readonly conditions: boolean;
  readonly parts: boolean;
  readonly propagate: boolean;
};

const NOTHING: Changed = {
  visual: false,
  tone: false,
  identity: false,
  conditions: false,
  parts: false,
  propagate: false,
};

export function changesOf(item: Item, draft: Draft): Changed {
  if (item.kind === 'own') {
    return NOTHING;
  }

  const style = changedStyle(item, draft.style);
  const looks = {
    ...NOTHING,
    visual: style.icon !== undefined || style.asset !== undefined,
    tone: style.tone !== undefined,
    identity: style.identity !== undefined,
  };
  if (item.kind === 'type') {
    return looks;
  }

  const parts = partsOf(item.rules);
  return {
    ...looks,
    conditions:
      conditionsText(draft.conditions, parts) !== conditionsText(conditionsOf(item.rules), parts),
    parts: parts.length !== draft.parts.length || parts.some((part) => !draft.parts.includes(part)),
    propagate: draft.parts.includes('') && draft.propagate !== inherits(item.rules),
  };
}

/** The draft with one field as the pack has it. */
export function resetField(item: Item, draft: Draft, field: keyof Changed): Draft {
  if (item.kind === 'own') {
    return draft;
  }

  switch (field) {
    case 'visual':
      return { ...draft, style: { ...draft.style, icon: undefined, asset: undefined } };
    case 'tone':
    case 'identity':
      return { ...draft, style: { ...draft.style, [field]: undefined } };
    case 'conditions':
      return item.kind === 'rule' ? { ...draft, conditions: conditionsOf(item.rules) } : draft;
    case 'parts':
      return item.kind === 'rule' ? { ...draft, parts: partsOf(item.rules) } : draft;
    case 'propagate':
      return item.kind === 'rule' ? { ...draft, propagate: inherits(item.rules) } : draft;
  }
}

type Written = {
  readonly rules: readonly VisualRule[];
  readonly changes: readonly VisualPackChange[];
};

const OFF = { enabled: false } as const;
const ON = {} as const;

function packWritten(item: RuleItem, draft: Draft): Written {
  const style = changedStyle(item, draft.style);
  const { conditions } = changesOf(item, draft);
  const plain = Object.keys(style).length === 0;
  const has = (part: string): boolean => draft.parts.includes(part);
  const inheriting = inherits(item.rules);
  // Its own rule says it where the pack's does not hand down by itself.
  const hands = has('') && draft.propagate === true && !inheriting;
  const needed = !plain || conditions || hands;
  const kept = new Map(draft.seen.rules.map(({ rule }) => [rule?.part ?? '', rule]));
  const { label, enabled: on = draft.seen.changes[0]?.rule?.enabled } =
    draft.seen.rules[0]?.rule ?? {};
  const enabled = on === false ? OFF : ON;
  const order = draft.seen.rules[0]?.rule?.order ?? item.rules[0]?.order;
  const rules = item.rules
    .filter((rule) => needed && has(rule.part ?? ''))
    .map((rule): VisualRule => {
      const part = rule.part ?? '';
      return {
        id: kept.get(part)?.id ?? overrideId(rule.id),
        ...(label === undefined ? {} : { label }),
        ...enabled,
        target: rule.target,
        ...(draft.conditions.length === 0
          ? {}
          : { when: draft.conditions.map((condition) => selectorOf(condition, part)) }),
        ...(part === '' ? {} : { part }),
        style: conditions || plain ? laidOver(item, style) : style,
        ...(part === '' && draft.propagate === true ? { propagate: true } : {}),
        ...(order === undefined ? {} : { order }),
      };
    });
  // A change is for the rule that takes the place of the pack's, or for the first one where none does.
  const madeFor = (rule: VisualPackRule) => {
    const by = rules.find(({ part }) => part === rule.part) ?? rules[0];
    return by === undefined ? {} : { by: by.id };
  };
  return {
    rules,
    changes: item.rules.flatMap((rule): readonly VisualPackChange[] =>
      conditions || !has(rule.part ?? '')
        ? [{ rule: rule.id, off: true, ...enabled, ...madeFor(rule) }]
        : rule.part === undefined && inheriting && draft.propagate === false
          ? [{ rule: rule.id, own: true, ...enabled, ...madeFor(rule) }]
          : [],
    ),
  };
}

/** Everything the entry draws with `style` in its place: a glyph takes the pack's image away, and an image its glyph. */
const laidOver = (item: Exclude<Item, OwnItem>, style: VisualRuleStyle): VisualRuleStyle => {
  const whole = wholeStyle(item);
  return style.icon === undefined && style.asset === undefined
    ? { ...whole, ...style }
    : { ...without({ tone: whole.tone, identity: whole.identity }), ...style };
};

function ownRules(item: OwnItem, draft: Draft): readonly VisualRule[] {
  const { target } = draft;
  if (target === undefined) {
    return [];
  }

  const kept = new Map(draft.seen.rules.map(({ rule }) => [rule?.part ?? '', rule]));
  const { order, enabled } = draft.seen.rules[0]?.rule ?? {};
  const resource = 'provider' in target;
  const name = draft.name.trim();
  return (resource ? draft.parts : ['']).map((part) => {
    const own = kept.get(part);
    return {
      id: own?.id ?? (part === '' ? item.id : `${item.id}/${part}`),
      ...(name === '' ? {} : { label: name }),
      ...(enabled === false ? OFF : ON),
      target,
      ...(draft.conditions.length === 0
        ? {}
        : { when: draft.conditions.map((condition) => selectorOf(condition, part)) }),
      ...(part === '' ? {} : { part }),
      style: changedStyle(item, draft.style),
      ...(resource && part === '' && draft.propagate === true ? { propagate: true } : {}),
      ...(order === undefined ? {} : { order }),
    };
  });
}

/** What the draft writes: nothing over a pack means that nothing differs from it. */
export const written = (item: Item, draft: Draft): Written =>
  item.kind === 'rule'
    ? packWritten(item, draft)
    : item.kind === 'own'
      ? {
          rules: ownRules(item, draft),
          // They are of a pack that is not there now, and go on when it comes back.
          changes: draft.seen.changes.flatMap(({ rule }) => rule ?? []),
        }
      : { rules: [], changes: [] };

/** `held` with the draft of an entry written, as one change. */
export function saved(held: VisualDocument, item: Item, draft: Draft): VisualDocument {
  if (item.kind === 'type') {
    const style = changedStyle(item, draft.style);
    return withType(
      held,
      item.type.target,
      Object.keys(style).length === 0 ? undefined : style,
      draft.seen.type,
    );
  }

  return withEntry(held, written(item, draft), draft.seen, item.kind === 'own');
}

/** What `held` has of what the draft of an entry writes. */
export function madeOf(held: VisualDocument, item: Item, draft: Draft): Seen {
  if (item.kind === 'type') {
    const { provider, type } = item.type.target;
    return {
      rules: [],
      changes: [],
      type: held.types.find(
        ({ rule }) => rule?.target.provider === provider && rule.target.type === type,
      ),
    };
  }

  const { rules, changes } = written(item, draft);
  return {
    rules: rules.flatMap(({ id }) => held.rules.find(({ rule }) => rule?.id === id) ?? []),
    changes: changes.flatMap(
      (change) => held.changes.find(({ rule }) => rule?.rule === change.rule) ?? [],
    ),
    type: undefined,
  };
}

/** The draft of some parts of a rule as one of `home`, the entry that has them now with others: those others are as `home` has them. */
export function joined(item: RuleItem, draft: Draft, home: RuleItem): Draft {
  const had = new Set(partsOf(item.rules));
  const there = draftOf(home);
  return {
    ...draft,
    conditions: draft.conditions.map((condition, at) => ({
      ...condition,
      fields: { ...there.conditions[at]?.fields, ...condition.fields },
    })),
    parts: partsOf(home.rules).filter((part) =>
      (had.has(part) ? draft : there).parts.includes(part),
    ),
    propagate: had.has('') ? draft.propagate : there.propagate,
  };
}

/** `held` with what the person has of an entry turned on or off. */
export function turned(held: VisualDocument, item: Item, on: boolean): VisualDocument {
  const seen = seenOf(item);
  const set = <T extends { readonly enabled?: boolean | undefined }>(
    list: ReadonlyArray<{ readonly rule: T | undefined }>,
  ): readonly T[] =>
    list.flatMap(({ rule }) =>
      rule === undefined ? [] : [{ ...rule, enabled: on ? undefined : false }],
    );
  return withEntry(held, { rules: set(seen.rules), changes: set(seen.changes) }, seen);
}

/** `held` without what the person has of an entry. */
export function removed(held: VisualDocument, item: Item): VisualDocument {
  const seen = seenOf(item);
  return seen.type === undefined
    ? withEntry(held, { rules: [] }, seen)
    : withoutType(held, seen.type);
}

/** What to ask the engine for the matches of an entry: of its draft, or of the entry as it stands. */
export function questionOf(item: Item, draft: Draft | undefined): VisualPreviewDraft | undefined {
  const of = draft ?? (isBare(item) ? undefined : draftOf(item));
  if (of === undefined) {
    return undefined;
  }

  if (item.kind === 'type') {
    const style = laidOver(item, changedStyle(item, of.style));
    return Object.keys(style).length === 0
      ? undefined
      : { types: [{ target: item.type.target, style }] };
  }

  const { rules, changes } = written(item, of);
  if (
    item.kind === 'own' &&
    (rules.length === 0 || rules.some((rule) => Object.keys(rule.style).length === 0))
  ) {
    return undefined;
  }

  const left = new Set(rules.map(({ id }) => id));
  return {
    // What is off is asked about as it would be on.
    rules: rules.map(({ enabled: _, ...rule }) => rule),
    drops: of.seen.rules.flatMap(({ rule }) =>
      rule === undefined || left.has(rule.id) ? [] : [rule.id],
    ),
    packs:
      item.kind === 'own'
        ? []
        : item.rules.map(({ id }) => {
            const change = changes.find(({ rule }) => rule === id);
            return { rule: id, off: change?.off, own: change?.own };
          }),
  };
}

/** Why the draft cannot be saved, in a sentence, or undefined. */
export function problemOf(item: Item, draft: Draft): string | undefined {
  if (item.kind === 'own') {
    return draft.name.trim() === ''
      ? 'Enter a name.'
      : draft.target === undefined
        ? 'Choose what it applies to.'
        : draft.parts.length === 0
          ? 'Choose what it is on.'
          : Object.keys(changedStyle(item, draft.style)).length === 0
            ? 'Choose a visual, a color or a spoken name.'
            : undefined;
  }

  return draft.parts.length === 0 ? 'Choose what it is on.' : undefined;
}

export const drawnBy = (item: Item, draft: Draft, catalog: VisualCatalog): TileVisual =>
  overlaid(
    item.kind === 'own' ? undefined : item.base,
    changedStyle(item, draft.style),
    modesOf(catalog),
  );

/** What a person can test of a target: the facts of its types, by part the name a pack's rules read there, and the parts there are. */
export function factsOf(
  catalog: VisualCatalog,
  target: VisualTarget | undefined,
  named: readonly VisualFactField[],
): { readonly facts: readonly VisualFactField[]; readonly parts: readonly string[] } {
  if (target === undefined || !('provider' in target)) {
    return { facts: target === undefined ? [] : named, parts: [] };
  }

  const prefix = target.type.endsWith('*') ? target.type.slice(0, -1) : undefined;
  const types = catalog.targets.filter(
    (each) =>
      each.provider === target.provider &&
      (prefix === undefined ? each.type === target.type : each.type.startsWith(prefix)),
  );
  return {
    facts: [
      ...new Map(types.flatMap((type) => type.facts).map((fact) => [fact.name, fact])).values(),
    ],
    parts: [...new Set(types.flatMap((type) => type.parts ?? []))].toSorted(),
  };
}

/** The fact each part has where the resource has `field`, as the packs' rules for a resource and its parts read them. */
export function fieldsOf(
  catalog: VisualCatalog,
  field: string,
  parts: readonly string[],
): Readonly<Record<string, string>> {
  const fields: Record<string, string> = Object.fromEntries(
    ['', ...parts].map((part) => [part, field]),
  );
  for (const pack of catalog.packs) {
    const leads = new Map(
      pack.rules.filter((rule) => rule.part === undefined).map((rule) => [rule.id, rule]),
    );
    for (const rule of pack.rules) {
      const at =
        leads.get(rule.group)?.when?.findIndex((selector) => selector.field === field) ?? -1;
      const there = rule.when?.[at]?.field;
      if (rule.part !== undefined && there !== undefined) {
        fields[rule.part] = there;
      }
    }
  }

  return fields;
}
