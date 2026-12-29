import type { TileVisual } from '@omniviewdev/kit';
import {
  assetSource,
  type Seen,
  type StoredChange,
  type StoredRule,
  type StoredType,
  type VisualCatalog,
  type VisualDocument,
  type VisualPack,
  type VisualPackRule,
  type VisualPackType,
  type VisualRule,
  type VisualRuleStyle,
  type VisualSelector,
  type VisualStyle,
  type VisualTarget,
} from './rules';

// What the page lists, made from what the engine knows and what the person wrote. One entry is what a person thinks of as one rule: the rule of a pack for a resource with the same rule for each of its parts, a type a pack styles, or a
// rule of the person's own. It knows no plugin: names, families and groups come from the ids that the packs give their rules (`image/web/web-exporter`).

export type PackName = {
  readonly id: string;
  readonly name: string;
  readonly plugin: string;
  readonly enabled: boolean;
  /** The pack could not be read: there is nothing to turn on. */
  readonly broken: boolean;
};

type Common = {
  /** Stable for as long as the entry is: what selects it and holds its draft. */
  readonly key: string;
  readonly heading: string;
  readonly name: string;
  /** What it goes by, in the words of its conditions: the values of the first of them, or its types. */
  readonly what: readonly string[];
  /** How many things it matches among what is read, null where nothing was read that it is for. */
  readonly matches: number | null;
  /** What it draws as its pack or the person has it. */
  readonly shown: TileVisual | undefined;
  /** What a search reads. */
  readonly text: string;
};

/** A rule of a pack, for a resource and each part it names, or for some of them where the person has another thing for the others. `mine` are the person's rules over it, and `changes` what they change of it itself. */
export type RuleItem = Common & {
  readonly kind: 'rule';
  readonly pack: PackName;
  /** The id of the group without the pack's. */
  readonly id: string;
  readonly base: VisualStyle;
  readonly rules: readonly VisualPackRule[];
  readonly mine: readonly StoredRule[];
  readonly changes: readonly StoredChange[];
  /** Changes made for a rule of the person's that is no longer there: they do nothing, and go with the next thing that is written. */
  readonly idle: readonly StoredChange[];
  /** Why the engine leaves the person's rules out: the pack's draw then. */
  readonly issue: string | undefined;
  /** `false`: the person has something over it that is off, or that the engine leaves out. */
  readonly enabled: boolean;
};

/** A type a pack styles. */
export type TypeItem = Common & {
  readonly kind: 'type';
  readonly pack: PackName;
  readonly base: VisualStyle;
  readonly type: VisualPackType;
  readonly mine: StoredType | undefined;
};

/** A rule of the person's that stands over no rule of a pack, with the changes that were made for it, or a change of a pack that is left over or cannot be read. `stored` holds one without a rule when it cannot be read. */
export type OwnItem = Common & {
  readonly kind: 'own';
  readonly id: string;
  readonly stored: readonly StoredRule[];
  readonly changes: readonly StoredChange[];
  readonly type: StoredType | undefined;
  readonly enabled: boolean;
  readonly issue: string | undefined;
};

export type Item = RuleItem | TypeItem | OwnItem;

/** Whether the person's word stands over a pack's. */
export const isOverridden = (item: Item): boolean =>
  item.kind === 'rule'
    ? item.mine.length + item.changes.length > 0
    : item.kind === 'type' && item.mine !== undefined;

/** Whether what the person has of it is in force. */
export const isOn = (item: Item): boolean => item.kind === 'type' || item.enabled;

/** What the person has of an entry. */
export const seenOf = (item: Item): Seen =>
  item.kind === 'type'
    ? { rules: [], changes: [], type: item.mine }
    : item.kind === 'rule'
      ? { rules: item.mine, changes: [...item.changes, ...item.idle], type: undefined }
      : { rules: item.stored, changes: item.changes, type: item.type };

/** Whether it holds nothing of the person's that can be shown and changed: it can only be deleted. */
export const isBare = (item: Item): boolean =>
  item.kind === 'own' &&
  (item.stored.some(({ rule }) => rule === undefined) ||
    (item.stored.length === 0 && (item.changes.length > 0 || item.type !== undefined)));

const capital = (text: string): string => text.charAt(0).toUpperCase() + text.slice(1);

/** An id's words: `custom-resource` and `secretType` as a person writes them. */
export const wordsOf = (id: string): string =>
  capital(
    id
      .replaceAll(/([a-z0-9])([A-Z])/gu, (_, before: string, after: string) => `${before} ${after}`)
      .replaceAll(/[-_.]+/gu, ' ')
      .toLowerCase(),
  );

const pluralOf = (words: string): string => (words.endsWith('s') ? words : `${words}s`);

/** What a condition's fact is called: of names that differ between a resource and its parts (`primaryImage`, `image`), the one they share. */
export function factName(fields: readonly string[]): string {
  const [short = '', ...others] = [...new Set(fields)].toSorted((a, b) => a.length - b.length);
  return wordsOf(
    others.every((field) => field.toLowerCase().endsWith(short.toLowerCase()))
      ? short
      : (fields[0] ?? ''),
  );
}

/** A type without its scheme, which every type of a provider has: `acme:parts/x` is `parts/x`. */
export const typeWords = (type: string): string => type.replace(/^[a-z0-9]+:\/?/u, '') || type;

const EVERY_OTHER = 'Every other type';

/** The types a pack's style is for, in words. */
export const styledWords = (type: string): string => (type === '*' ? EVERY_OTHER : typeWords(type));

/** The type's own name and the group that it is of: `acme:parts/x` is `x` of `parts`, `acme:/x` is of none. */
function typeParts(type: string): { readonly name: string; readonly group: string } {
  const words = typeWords(type);
  const at = words.lastIndexOf('/');
  const name = words.slice(at + 1);
  return { name: name === '*' ? EVERY_OTHER : name, group: words.slice(0, Math.max(at, 0)) };
}

const targetWords = (target: VisualTarget): string =>
  'provider' in target
    ? target.type === '*'
      ? 'Every type'
      : typeWords(target.type)
    : 'connection' in target
      ? 'Connections'
      : 'Folders';

const valuesOf = (selector: VisualSelector): readonly string[] =>
  (selector.op === 'in'
    ? (selector.values ?? [])
    : selector.value === undefined
      ? [selector.key ?? wordsOf(selector.field)]
      : [selector.value]
  ).map(String);

const whatOf = (rule: Pick<VisualRule, 'target' | 'when'>): readonly string[] =>
  rule.when?.[0] === undefined ? [targetWords(rule.target)] : valuesOf(rule.when[0]);

export const tileOf = (style: VisualStyle | null | undefined): TileVisual | undefined =>
  style === null || style === undefined
    ? undefined
    : {
        icon: style.icon,
        src: style.src,
        mode: style.mode,
        tone: style.tone,
        identity: style.identity,
        letters: style.letters,
      };

/** How the pack that ships an image draws it: a mask in the tone, or as it is. */
export function modesOf(catalog: VisualCatalog): ReadonlyMap<string, 'mask' | 'image'> {
  const modes = new Map<string, 'mask' | 'image'>();
  for (const pack of catalog.packs) {
    for (const { asset, style } of [...pack.rules, ...pack.types]) {
      if (asset !== undefined && style?.mode !== undefined) {
        modes.set(asset, style.mode);
      }
    }
  }

  return modes;
}

/** `base` with what `style` sets in its place: a glyph or an image is one choice. */
export function overlaid(
  base: VisualStyle | undefined,
  style: VisualRuleStyle,
  modes: ReadonlyMap<string, 'mask' | 'image'>,
): TileVisual {
  const drawn =
    style.asset !== undefined
      ? { src: assetSource(style.asset), mode: modes.get(style.asset) ?? ('image' as const) }
      : style.icon !== undefined
        ? { icon: style.icon }
        : { icon: base?.icon, src: base?.src, mode: base?.mode };
  return { ...drawn, tone: style.tone ?? base?.tone, identity: style.identity ?? base?.identity };
}

const lowered = (...words: ReadonlyArray<string | undefined>): string =>
  words.join('\n').toLowerCase();

/** The longest id the engine takes. */
const ID_LIMIT = 128;

/** A short stable text for one that is too long to carry. */
function hashOf(text: string): string {
  let hash = 0xcbf29ce484222325n;
  for (const byte of new TextEncoder().encode(text)) {
    hash = BigInt.asUintN(64, (hash ^ BigInt(byte)) * 0x100000001b3n);
  }

  return hash.toString(16).padStart(16, '0');
}

/** The id of the person's rule over a rule of a pack: it says which, so the two stay together when the person changes the conditions. */
export function overrideId(rule: string): string {
  const id = `user/${rule}`;
  return id.length <= ID_LIMIT ? id : `user/${hashOf(rule)}`;
}

const plainStyle: VisualStyle = { id: 0 };

/** What a rule tests, without the names of the facts, which differ between a resource and its parts. */
const testsOf = (rule: Pick<VisualRule, 'when'>): string =>
  JSON.stringify(
    (rule.when ?? []).map(({ key, op, value, values }) => [key, op, value ?? null, values ?? null]),
  );

/** All that a rule of the person's says beside its part: two that say the same are one entry. The order is not of it: rules for two parts never compete. */
const sayingOf = (rule: VisualRule): string =>
  JSON.stringify([
    rule.target,
    testsOf(rule),
    [rule.style.icon, rule.style.asset, rule.style.tone, rule.style.identity],
    rule.enabled !== false,
    rule.label ?? '',
  ]);

/** The person's rules, each taken once: by the rule of a pack that it stands over, or else left for the person's own. */
function claims(document: VisualDocument) {
  const byId = new Map<string, StoredRule>();
  const byWhat = new Map<string, StoredRule[]>();
  const whatKey = (rule: Pick<VisualRule, 'target' | 'when' | 'part'>): string =>
    JSON.stringify([rule.target, rule.when ?? [], rule.part ?? '']);
  for (const stored of document.rules) {
    if (stored.rule !== undefined) {
      byId.set(stored.rule.id, byId.get(stored.rule.id) ?? stored);
      const key = whatKey(stored.rule);
      byWhat.set(key, [...(byWhat.get(key) ?? []), stored]);
    }
  }

  const taken = new Set<StoredRule>();
  return {
    taken,
    // A rule written before the ids said what it stands over is known by its conditions.
    claim: (rule: VisualPackRule): StoredRule | undefined => {
      const found =
        byId.get(overrideId(rule.id)) ??
        byWhat.get(whatKey(rule))?.find((stored) => !taken.has(stored));
      if (found !== undefined) {
        taken.add(found);
      }

      return found;
    },
  };
}

/** One rule of a pack with what the person has of it. */
type Held = {
  readonly rule: VisualPackRule;
  readonly mine: StoredRule | undefined;
  readonly change: StoredChange | undefined;
  readonly issue: string | undefined;
};

/** The rules of a group by what the person has of them, the resource's first: what differs is told apart. A rule that is only off goes with what the person changed, because an entry for fewer parts is written so. */
function apart(group: readonly Held[]): ReadonlyArray<readonly Held[]> {
  const isOff = ({ mine, change }: Held): boolean =>
    mine === undefined && change?.rule?.off === true;
  const parts = [
    ...groupBy(
      group.filter((held) => !isOff(held)),
      ({ mine, change, issue }) =>
        mine?.rule === undefined
          ? ''
          : `${String(change?.rule?.off === true)} ${issue ?? ''} ${sayingOf(mine.rule)}`,
    ).values(),
  ];
  const joined =
    parts.find((held) => held.some(({ mine }) => mine !== undefined)) ?? parts[0] ?? [];
  const off = group.filter(isOff);
  return (
    parts.length === 0 ? [off] : parts.map((held) => (held === joined ? [...held, ...off] : held))
  )
    .map((held) => group.filter((each) => held.includes(each)))
    .toSorted((a, b) => group.indexOf(a[0]) - group.indexOf(b[0]));
}

/** Where the bits of a count end: the last one stands for every further rule. */
const LAST_BIT = 30;

/** How many things some rules of a group match. */
function matchesOf(group: readonly Held[], some: readonly Held[]): number | null {
  const { matches, hits = [] } = group[0].rule;
  if (matches === null || some.length === group.length) {
    return matches;
  }

  const bits = some.map((held) => 1 << Math.min(group.indexOf(held), LAST_BIT));
  return hits.reduce(
    (sum, hit) => (bits.some((bit) => (hit.rules & bit) !== 0) ? sum + hit.matches : sum),
    0,
  );
}

const packName = (pack: VisualPack, disabled: ReadonlySet<string>): PackName => ({
  id: pack.id,
  name: wordsOf(pack.id.slice(pack.id.lastIndexOf('/') + 1).replace(/\.json$/u, '')),
  plugin: pack.plugin,
  enabled: !disabled.has(pack.id),
  broken: pack.rules.length + pack.types.length === 0 && pack.issues.length > 0,
});

export const packNames = (
  catalog: VisualCatalog,
  document: VisualDocument,
): readonly PackName[] => {
  const disabled = new Set(document.disabledPacks);
  return catalog.packs.map((pack) => packName(pack, disabled));
};

/** The entry each rule of the person's own is of, as the engine groups them: a rule for a part joins the one whose id its own starts with when both say the same. */
function entriesOf(rules: readonly StoredRule[]): ReadonlyMap<StoredRule, string> {
  const leads = new Map<string, VisualRule>();
  for (const { rule } of rules) {
    if (rule !== undefined && rule.part === undefined && !leads.has(rule.id)) {
      leads.set(rule.id, rule);
    }
  }

  const ids = new Map<StoredRule, string>();
  const used = new Set<string>();
  rules.forEach((stored, at) => {
    const { rule } = stored;
    if (rule === undefined) {
      ids.set(stored, `unreadable ${String(at)}`);
      return;
    }

    const end = `/${rule.part ?? ''}`;
    const base =
      rule.part !== undefined && rule.id.endsWith(end) ? rule.id.slice(0, -end.length) : undefined;
    if (base !== undefined && !leads.has(base)) {
      leads.set(base, rule);
    }

    const lead = base === undefined ? undefined : leads.get(base);
    const id =
      base !== undefined && lead !== undefined && sayingOf(lead) === sayingOf(rule)
        ? base
        : rule.id;
    // A second rule of one id is another entry, so that it can go by itself.
    ids.set(stored, used.has(rule.id) ? `${id}\n${String(at)}` : id);
    used.add(rule.id);
  });
  return ids;
}

/** What stands for the pack of a type style whose pack no longer names the type. */
const GONE: PackName = { id: '', name: 'Removed', plugin: '', enabled: false, broken: true };

/** Every entry of the page: the person's own first, then the packs' in their order. */
export function itemsOf(catalog: VisualCatalog, document: VisualDocument): readonly Item[] {
  const modes = modesOf(catalog);
  const { claim, taken } = claims(document);
  const disabled = new Set(document.disabledPacks);
  const theirs: Item[] = [];
  const refused = new Map(
    catalog.overrideIssues.map((issue) => [issue.index, issue.message] as const),
  );
  const reads = <S extends StoredType | StoredChange>(list: readonly S[], from: number) =>
    list.map((stored, at) => ({
      stored,
      issue:
        refused.get(from + at) ??
        (stored.rule === undefined ? 'This change cannot be read.' : undefined),
    }));
  const typed = reads(document.types, 0);
  const changed = reads(document.changes, document.types.length);
  const changes = new Map(
    changed.flatMap(({ stored, issue }) =>
      issue === undefined ? [[stored.rule?.rule, stored]] : [],
    ),
  );
  const issues = new Map(
    catalog.userIssues.map((issue) => [document.rules[issue.index], issue.message] as const),
  );
  const written = new Set(
    document.rules.flatMap((stored) => (issues.has(stored) ? [] : [stored.rule?.id])),
  );
  const isIdle = (stored: StoredChange | undefined): boolean =>
    stored?.rule?.by !== undefined && !written.has(stored.rule.by);
  const placed = new Set<StoredChange>();
  const styled = new Set<string>();
  const typeId = ({ provider, type }: VisualPackType['target']): string => `${provider}\n${type}`;
  const types = new Map(
    typed.flatMap(({ stored, issue }) =>
      issue === undefined && stored.rule !== undefined
        ? [[typeId(stored.rule.target), stored]]
        : [],
    ),
  );
  const typeItem = (type: VisualPackType, pack: PackName): Item => {
    const base = type.style ?? plainStyle;
    const mine = types.get(typeId(type.target));
    const words = styledWords(type.target.type);
    const { name, group } = typeParts(words);
    return {
      kind: 'type',
      key: `${pack.id}\ntype\n${typeId(type.target)}`,
      pack,
      heading: 'Types',
      name: type.target.type.endsWith('*') ? name : (type.label ?? name),
      what: group === '' ? [] : [group],
      matches: type.matches,
      base,
      shown: mine?.rule === undefined ? tileOf(base) : overlaid(base, mine.rule.style, modes),
      type,
      mine,
      text: lowered(words, type.label),
    };
  };

  for (const pack of catalog.packs) {
    const from = packName(pack, disabled);
    for (const [group, rules] of groupBy(pack.rules, (rule) => rule.group)) {
      const id = group.startsWith(`${pack.id}/`) ? group.slice(pack.id.length + 1) : group;
      const [head = '', ...path] = id.split('/');
      const all = rules.map((rule) => {
        const change = changes.get(rule.id);
        if (change !== undefined) {
          placed.add(change);
        }

        const mine = claim(rule);
        return {
          rule,
          mine,
          change: isIdle(change) ? undefined : change,
          issue: mine === undefined ? undefined : issues.get(mine),
        };
      });
      for (const some of apart(all)) {
        const lead = some[0].rule;
        const first = lead === rules[0];
        const mine = some.flatMap((held) => held.mine ?? []);
        const changedBy = some.flatMap((held) => held.change ?? []);
        const issue = some.find((held) => held.issue !== undefined)?.issue;
        const enabled =
          mine.length > 0
            ? issue === undefined && mine[0]?.rule?.enabled !== false
            : changedBy.every(({ rule }) => rule?.enabled !== false);
        const base = lead.style ?? plainStyle;
        const own = enabled ? mine[0]?.rule : undefined;
        const what = whatOf(lead);
        const name = lead.label ?? path.at(-1) ?? head;
        theirs.push({
          kind: 'rule',
          key: first ? group : `${group}\n${lead.part ?? ''}`,
          pack: from,
          id,
          heading: path.length === 0 ? 'Rules' : pluralOf(wordsOf(head)),
          name: first
            ? name
            : [name, ...some.map(({ rule }) => partName(rule.part ?? ''))].join(', '),
          what,
          matches: matchesOf(all, some),
          base,
          shown: own === undefined ? tileOf(base) : overlaid(base, own.style, modes),
          rules: some.map((held) => held.rule),
          mine,
          changes: changedBy,
          idle: some.flatMap(({ rule }) => {
            const change = changes.get(rule.id);
            return change !== undefined && isIdle(change) ? [change] : [];
          }),
          issue,
          enabled,
          text: lowered(id, lead.label, ...what),
        });
      }
    }

    for (const type of pack.types) {
      styled.add(typeId(type.target));
      theirs.push(typeItem(type, from));
    }
  }

  for (const { rule } of types.values()) {
    if (rule !== undefined && !styled.has(typeId(rule.target))) {
      theirs.push(typeItem({ target: rule.target, style: null, matches: null }, GONE));
    }
  }

  const own = new Map<string, OwnItem>();
  const ids = entriesOf(document.rules.filter((stored) => !taken.has(stored)));
  document.rules.forEach((stored) => {
    const id = ids.get(stored);
    if (id === undefined) {
      return;
    }

    const held = own.get(id);
    if (held !== undefined) {
      own.set(id, {
        ...held,
        stored: [...held.stored, stored],
        issue: held.issue ?? issues.get(stored),
      });
      return;
    }

    const { rule } = stored;
    const what = rule === undefined ? [] : whatOf(rule);
    const called =
      rule === undefined ? 'Unreadable rule' : (rule.label ?? id.slice(id.lastIndexOf('/') + 1));
    // One that is for a part alone says so: it may stand beside one of the same name for the resource.
    const name = rule?.part === undefined ? called : `${called}, ${partName(rule.part)}`;
    own.set(id, {
      kind: 'own',
      key: id,
      id,
      heading: 'Yours',
      name,
      what,
      matches: catalog.userMatches[id] ?? null,
      shown: rule === undefined ? undefined : overlaid(undefined, rule.style, modes),
      stored: [stored],
      changes: [],
      type: undefined,
      enabled: rule?.enabled !== false,
      issue: issues.get(stored),
      text: lowered(name, ...what),
    });
  });
  // A change that no rule of a pack has is of the rule that it was made for, or a line of its own.
  const left = (key: string, name: string, issue: string, more: Partial<OwnItem>): void => {
    own.set(key, {
      kind: 'own',
      key,
      id: key,
      heading: 'Yours',
      name,
      what: [],
      matches: null,
      shown: undefined,
      stored: [],
      changes: [],
      type: undefined,
      enabled: true,
      issue,
      text: lowered(name),
      ...more,
    });
  };
  typed.forEach(({ stored, issue }, at) => {
    if (issue !== undefined) {
      const name =
        stored.rule === undefined ? 'Unreadable type' : styledWords(stored.rule.target.type);
      left(`type ${String(at)}`, name, issue, { type: stored });
    }
  });
  changed.forEach(({ stored, issue }, at) => {
    if (placed.has(stored) && issue === undefined) {
      return;
    }

    const { rule } = stored;
    const lead = document.rules.find(
      (each) => each.rule !== undefined && each.rule.id === rule?.by,
    );
    const of = issue === undefined && lead !== undefined ? own.get(ids.get(lead) ?? '') : undefined;
    if (of === undefined) {
      const name = rule === undefined ? 'Unreadable change' : rule.rule;
      left(`change ${String(at)}`, name, issue ?? 'No pack has this rule.', { changes: [stored] });
    } else {
      own.set(of.key, { ...of, changes: [...of.changes, stored] });
    }
  });
  return [...own.values(), ...theirs];
}

/** The names of what an entry can be for: a resource itself (`''`) and the categories of its parts. */
export const partName = (part: string): string => (part === '' ? 'Resource' : wordsOf(part));

/** A line of the list: a heading, a family with no rule of its own, or an entry, with the entries of its family under it. */
export type Row =
  | {
      readonly kind: 'group' | 'family';
      readonly id: string;
      readonly name: string;
      readonly count: number;
      readonly children: readonly Row[];
    }
  | {
      readonly kind: 'item';
      readonly id: string;
      readonly item: Item;
      readonly children: readonly Row[] | undefined;
    };

/** `items` by what `key` says of each, in the order the keys first come. */
export function groupBy<T>(
  items: readonly T[],
  key: (item: T) => string,
): ReadonlyMap<string, readonly T[]> {
  const groups = new Map<string, T[]>();
  for (const item of items) {
    const of = key(item);
    const held = groups.get(of);
    if (held === undefined) {
      groups.set(of, [item]);
    } else {
      held.push(item);
    }
  }

  return groups;
}

const alike = (a: readonly Row[] | undefined, b: readonly Row[] | undefined): boolean =>
  a === b ||
  (a !== undefined &&
    b !== undefined &&
    a.length === b.length &&
    a.every((row, at) => row === b[at]));

const family = (item: Item): readonly string[] =>
  item.kind === 'rule' ? item.id.split('/').slice(1) : [];

/** Makes the lines of the list. A line that says what it said before is the same object, so a search draws only what came and went. */
export function createRows(): (items: readonly Item[]) => readonly Row[] {
  let before = new Map<string, Row>();
  return (items) => {
    const now = new Map<string, Row>();
    const keep = (row: Row): Row => {
      const held = before.get(row.id);
      const kept =
        held !== undefined &&
        held.kind === row.kind &&
        alike(held.children, row.children) &&
        (held.kind === 'item'
          ? row.kind === 'item' && held.item === row.item
          : row.kind !== 'item' && held.name === row.name && held.count === row.count)
          ? held
          : row;
      now.set(row.id, kept);
      return kept;
    };
    const line = (item: Item, children?: readonly Row[]): Row =>
      keep({ kind: 'item', id: item.key, item, children });

    const groups = groupBy(items, (item) => item.heading);
    const rows = [...groups].map(([heading, all]) => {
      const families = groupBy(all, (item) => {
        const name = family(item)[0];
        return item.kind === 'own' || name === undefined
          ? item.key
          : `family ${item.pack.id} ${heading} ${name}`;
      });
      const children = [...families].flatMap(([id, members]) => {
        const root = members.find((item) => family(item).length === 1);
        const kids = members.filter((item) => item !== root);
        if (root !== undefined) {
          return [line(root, kids.length === 0 ? undefined : kids.map((item) => line(item)))];
        }

        return kids.length < 2
          ? kids.map((item) => line(item))
          : [
              keep({
                kind: 'family',
                id,
                name: family(kids[0])[0] ?? '',
                count: kids.length,
                children: kids.map((item) => line(item)),
              }),
            ];
      });
      return keep({
        kind: 'group',
        id: `group ${heading}`,
        name: heading,
        count: all.length,
        children,
      });
    });
    before = now;
    return rows;
  };
}

/** The keys of the lines that have lines under them. */
export function foldable(rows: readonly Row[]): readonly string[] {
  return rows.flatMap((row) =>
    row.children === undefined ? [] : [row.id, ...foldable(row.children)],
  );
}
