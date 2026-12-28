import type { TileVisual } from '@omniviewdev/kit';
import {
  assetSource,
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
};

type Common = {
  /** Stable for as long as the entry is: what selects it and holds its draft. */
  readonly key: string;
  readonly heading: string;
  readonly name: string;
  /** What it goes by, in the words of its conditions: the values of the first of them, or its types. */
  readonly what: readonly string[];
  readonly matches: number;
  /** What it draws as its pack or the person has it. */
  readonly shown: TileVisual | undefined;
  /** What a search reads. */
  readonly text: string;
};

/** A rule of a pack, for a resource and each part it names. `mine` are the person's rules over it. */
export type RuleItem = Common & {
  readonly kind: 'rule';
  readonly pack: PackName;
  /** The id of the group without the pack's. */
  readonly id: string;
  readonly base: VisualStyle;
  readonly rules: readonly VisualPackRule[];
  readonly mine: readonly StoredRule[];
};

/** A type a pack styles. */
export type TypeItem = Common & {
  readonly kind: 'type';
  readonly pack: PackName;
  readonly base: VisualStyle;
  readonly type: VisualPackType;
  readonly mine: StoredType | undefined;
};

/** A rule of the person's that stands over no rule of a pack. `stored` holds one without a rule when it cannot be read. */
export type OwnItem = Common & {
  readonly kind: 'own';
  readonly id: string;
  readonly stored: readonly StoredRule[];
  readonly enabled: boolean;
  readonly issue: string | undefined;
};

export type Item = RuleItem | TypeItem | OwnItem;

/** Whether the person's word stands over a pack's. */
export const isOverridden = (item: Item): boolean =>
  item.kind === 'rule' ? item.mine.length > 0 : item.kind === 'type' && item.mine !== undefined;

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

/** The type's own name and the group that it is of: `acme:parts/x` is `x` of `parts`, `acme:/x` is of none. */
function typeParts(type: string): { readonly name: string; readonly group: string } {
  const words = typeWords(type);
  const at = words.lastIndexOf('/');
  return { name: words.slice(at + 1), group: words.slice(0, Math.max(at, 0)) };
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

const same = (a: unknown, b: unknown): boolean =>
  JSON.stringify(a ?? null) === JSON.stringify(b ?? null);

const lowered = (...words: ReadonlyArray<string | undefined>): string =>
  words.join('\n').toLowerCase();

/** The longest id the engine takes. */
const ID_LIMIT = 128;

/** The id of the person's rule over a rule of a pack: it says which, so the two stay together when the person changes the conditions. Undefined where the id would be too long. */
export function overrideId(rule: string): string | undefined {
  const id = `user/${rule}`;
  return id.length <= ID_LIMIT ? id : undefined;
}

const plainStyle: VisualStyle = { id: 0 };

/** The person's rules, each taken once: by the rule of a pack that it stands over, or else left for the person's own. */
function claims(document: VisualDocument) {
  const byId = new Map<string, StoredRule>();
  const byWhat = new Map<string, StoredRule[]>();
  const whatKey = (rule: Pick<VisualRule, 'target' | 'when' | 'part'>): string =>
    JSON.stringify([rule.target, rule.when ?? [], rule.part ?? '']);
  for (const stored of document.rules) {
    if (stored.rule !== undefined) {
      byId.set(stored.rule.id, stored);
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
        byId.get(overrideId(rule.id) ?? '') ??
        byWhat.get(whatKey(rule))?.find((stored) => !taken.has(stored));
      if (found !== undefined) {
        taken.add(found);
      }

      return found;
    },
  };
}

const packName = (pack: VisualPack, disabled: ReadonlySet<string>): PackName => ({
  id: pack.id,
  name: wordsOf(pack.id.slice(pack.id.lastIndexOf('/') + 1)),
  plugin: pack.plugin,
  enabled: !disabled.has(pack.id),
});

export const packNames = (
  catalog: VisualCatalog,
  document: VisualDocument,
): readonly PackName[] => {
  const disabled = new Set(document.disabledPacks);
  return catalog.packs.map((pack) => packName(pack, disabled));
};

/** The group of a rule of the person's: the engine counts by it. A rule for a part joins the one whose id its own starts with, unless the engine says that it stands alone. */
function ownGroup(rule: VisualRule, counts: Readonly<Record<string, number>>): string {
  const base =
    rule.part !== undefined && rule.id.endsWith(`/${rule.part}`)
      ? rule.id.slice(0, -rule.part.length - 1)
      : undefined;
  return base === undefined || Object.hasOwn(counts, rule.id) ? rule.id : base;
}

/** Every entry of the page: the person's own first, then the packs' in their order. */
export function itemsOf(catalog: VisualCatalog, document: VisualDocument): readonly Item[] {
  const modes = modesOf(catalog);
  const { claim, taken } = claims(document);
  const disabled = new Set(document.disabledPacks);
  const theirs: Item[] = [];
  for (const pack of catalog.packs) {
    const name = packName(pack, disabled);
    for (const [group, rules] of groupBy(pack.rules, (rule) => rule.group)) {
      const lead = rules[0];
      const id = group.startsWith(`${pack.id}/`) ? group.slice(pack.id.length + 1) : group;
      const [head = '', ...path] = id.split('/');
      const mine = rules.map(claim).filter((stored) => stored !== undefined);
      const base = lead.style ?? plainStyle;
      const own = mine.find((stored) => stored.rule?.enabled !== false)?.rule;
      const what = whatOf(lead);
      theirs.push({
        kind: 'rule',
        key: group,
        pack: name,
        id,
        heading: path.length === 0 ? 'Rules' : pluralOf(wordsOf(head)),
        name: lead.label ?? path.at(-1) ?? head,
        what,
        matches: lead.matches,
        base,
        shown: own === undefined ? tileOf(base) : overlaid(base, own.style, modes),
        rules,
        mine,
        text: lowered(id, lead.label, ...what),
      });
    }

    for (const type of pack.types) {
      const base = type.style ?? plainStyle;
      const mine = document.types.find(({ rule }) => same(rule?.target, type.target));
      const words = type.target.type === '*' ? 'Every other type' : typeWords(type.target.type);
      const { name: own, group } = typeParts(words);
      theirs.push({
        kind: 'type',
        key: `${pack.id}\ntype\n${type.target.provider}\n${type.target.type}`,
        pack: name,
        heading: 'Types',
        name: type.label ?? own,
        what: group === '' ? [] : [group],
        matches: type.matches,
        base,
        shown: mine?.rule === undefined ? tileOf(base) : overlaid(base, mine.rule.style, modes),
        type,
        mine,
        text: lowered(words, type.label),
      });
    }
  }

  const issues = new Map(catalog.userIssues.map((issue) => [issue.index, issue.message]));
  const own = new Map<string, OwnItem>();
  document.rules.forEach((stored, at) => {
    if (taken.has(stored)) {
      return;
    }

    const { rule } = stored;
    const id =
      rule === undefined ? `unreadable ${String(at)}` : ownGroup(rule, catalog.userMatches);
    const held = own.get(id);
    if (held !== undefined) {
      own.set(id, { ...held, stored: [...held.stored, stored] });
      return;
    }

    const what = rule === undefined ? [] : whatOf(rule);
    const name =
      rule === undefined ? 'Unreadable rule' : (rule.label ?? id.slice(id.lastIndexOf('/') + 1));
    own.set(id, {
      kind: 'own',
      key: id,
      id,
      heading: 'Yours',
      name,
      what,
      matches: catalog.userMatches[id] ?? 0,
      shown: rule === undefined ? undefined : overlaid(undefined, rule.style, modes),
      stored: [stored],
      enabled: rule?.enabled !== false,
      issue: issues.get(at),
      text: lowered(name, ...what),
    });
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
