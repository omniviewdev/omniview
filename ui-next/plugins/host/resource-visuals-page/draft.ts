import type { TileVisual } from '@omniviewdev/kit';
import {
  factName,
  modesOf,
  overlaid,
  overrideId,
  type Item,
  type OwnItem,
  type RuleItem,
} from './items';
import {
  type StoredRule,
  type StoredType,
  type VisualCatalog,
  type VisualDocument,
  type VisualFactField,
  type VisualFactKind,
  type VisualPackRule,
  type VisualPreviewDraft,
  type VisualRule,
  type VisualRuleStyle,
  type VisualScalar,
  type VisualSelector,
  type VisualTarget,
  withRules,
  withType,
} from './rules';

// What a person is changing of one entry, and the rules it becomes. Over a pack's rule only what differs is written: a property the person did not touch stays the pack's, its image and its identity among them, and follows the pack when it changes.
// Only where the conditions are others are the pack's own values written too, because the rule then covers things the pack's does not.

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
  readonly propagate: boolean;
  /** The person's stored rules or type style as they were when the draft began: a save fails when another window changed them since. */
  readonly seen: readonly StoredRule[];
  readonly seenType: StoredType | undefined;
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

/** The draft an entry starts from: what the person has of it already. */
export function draftOf(item: Item): Draft {
  if (item.kind === 'type') {
    return {
      name: item.name,
      target: item.type.target,
      style: changedStyle(item, item.mine?.rule?.style ?? {}),
      conditions: [],
      parts: [''],
      propagate: false,
      seen: [],
      seenType: item.mine,
    };
  }

  const seen = item.kind === 'rule' ? item.mine : item.stored;
  const mine = seen.flatMap(({ rule }) => (rule === undefined ? [] : [rule]));
  const from: readonly Conditional[] = mine.length > 0 || item.kind === 'own' ? mine : item.rules;
  return {
    name: item.name,
    target: mine[0]?.target ?? (item.kind === 'rule' ? item.rules[0]?.target : undefined),
    style: changedStyle(item, mine[0]?.style ?? {}),
    conditions: conditionsOf(from),
    parts: from.length === 0 ? [''] : partsOf(from),
    propagate:
      item.kind === 'rule' && mine.length === 0
        ? inherits(item.rules)
        : mine.some((rule) => rule.propagate === true),
    seen,
    seenType: undefined,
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

const any = (changed: Changed): boolean => Object.values(changed).includes(true);

function packRules(item: RuleItem, draft: Draft): readonly VisualRule[] {
  const changed = changesOf(item, draft);
  // Fewer parts and nothing else is the pack's own visual on some of them: there is nothing to write.
  if (!any({ ...changed, parts: false })) {
    return [];
  }

  const style = changedStyle(item, draft.style);
  const whole = changed.conditions || Object.keys(style).length === 0;
  const kept = new Map(draft.seen.map(({ rule }) => [rule?.part ?? '', rule]));
  return item.rules
    .filter((rule) => draft.parts.includes(rule.part ?? ''))
    .map((rule) => {
      const part = rule.part ?? '';
      const own = kept.get(part);
      return {
        id: own?.id ?? overrideId(rule.id) ?? `user/${idOf(rule.id)}`,
        ...(own?.label === undefined ? {} : { label: own.label }),
        target: rule.target,
        ...(draft.conditions.length === 0
          ? {}
          : { when: draft.conditions.map((condition) => selectorOf(condition, part)) }),
        ...(part === '' ? {} : { part }),
        style: whole ? laidOver(item, style) : style,
        ...(part === '' && draft.propagate ? { propagate: true } : {}),
        ...((own?.order ?? rule.order) === undefined ? {} : { order: own?.order ?? rule.order }),
      };
    });
}

/** Everything the entry draws with `style` in its place: a glyph takes the pack's image away, and an image its glyph. */
const laidOver = (item: Exclude<Item, OwnItem>, style: VisualRuleStyle): VisualRuleStyle => {
  const whole = wholeStyle(item);
  return style.icon === undefined && style.asset === undefined
    ? { ...whole, ...style }
    : { ...without({ tone: whole.tone, identity: whole.identity }), ...style };
};

/** A short stable id for a rule of a pack whose own is too long to carry. */
function idOf(text: string): string {
  let hash = 0xcbf29ce484222325n;
  for (const byte of new TextEncoder().encode(text)) {
    hash = BigInt.asUintN(64, (hash ^ BigInt(byte)) * 0x100000001b3n);
  }

  return hash.toString(16).padStart(16, '0');
}

function ownRules(item: OwnItem, draft: Draft): readonly VisualRule[] {
  const { target } = draft;
  if (target === undefined) {
    return [];
  }

  const kept = new Map(draft.seen.map(({ rule }) => [rule?.part ?? '', rule]));
  const resource = 'provider' in target;
  const name = draft.name.trim();
  return (resource ? draft.parts : ['']).map((part) => {
    const own = kept.get(part);
    return {
      id: own?.id ?? (part === '' ? item.id : `${item.id}/${part}`),
      ...(name === '' ? {} : { label: name }),
      ...(item.enabled ? {} : { enabled: false }),
      target,
      ...(draft.conditions.length === 0
        ? {}
        : { when: draft.conditions.map((condition) => selectorOf(condition, part)) }),
      ...(part === '' ? {} : { part }),
      style: changedStyle(item, draft.style),
      ...(resource && part === '' && draft.propagate ? { propagate: true } : {}),
      ...(own?.order === undefined ? {} : { order: own.order }),
    };
  });
}

/** What the draft writes: none over a pack means that nothing differs from it. */
export const rulesOf = (item: Item, draft: Draft): readonly VisualRule[] =>
  item.kind === 'own' ? ownRules(item, draft) : item.kind === 'rule' ? packRules(item, draft) : [];

/** `held` with the draft of an entry written, as one change. */
export function saved(held: VisualDocument, item: Item, draft: Draft): VisualDocument {
  if (item.kind === 'type') {
    const style = changedStyle(item, draft.style);
    return withType(
      held,
      item.type.target,
      Object.keys(style).length === 0 ? undefined : style,
      draft.seenType,
    );
  }

  return withRules(held, rulesOf(item, draft), draft.seen, item.kind === 'own');
}

/** What to ask the engine for the matches of an entry: of its draft, or of the entry as it stands. */
export function questionOf(item: Item, draft: Draft | undefined): VisualPreviewDraft | undefined {
  const of =
    draft ??
    (item.kind === 'own' && item.stored[0]?.rule === undefined ? undefined : draftOf(item));
  if (of === undefined) {
    return undefined;
  }

  if (item.kind === 'type') {
    return {
      types: [{ target: item.type.target, style: laidOver(item, changedStyle(item, of.style)) }],
    };
  }

  const rules = rulesOf(item, of);
  if (rules.length > 0 || item.kind === 'own') {
    return rules.length === 0 || rules.some((rule) => Object.keys(rule.style).length === 0)
      ? undefined
      : { rules };
  }

  // Nothing is changed: what the pack's own rules match, said as rules of the person's.
  return {
    rules: item.rules.map((rule) => ({
      id: overrideId(rule.id) ?? `user/${idOf(rule.id)}`,
      target: rule.target,
      ...(rule.when === undefined ? {} : { when: rule.when }),
      ...(rule.part === undefined ? {} : { part: rule.part }),
      style: wholeStyle(item),
      ...(rule.part === undefined && inherits(item.rules) ? { propagate: true } : {}),
      ...(rule.order === undefined ? {} : { order: rule.order }),
    })),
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
