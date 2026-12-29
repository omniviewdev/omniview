import type { Declared, EntryField, EntryType } from './entry';
import type { IssuerFacts } from './issuers';
import {
  CATEGORIES,
  KINDS,
  categoryOf,
  tileOfKind,
  type CategoryId,
  type Kind,
  type KindTile,
} from './kinds';
import { GALLERY, ISSUED } from './words';

// The gallery of kinds that a new credential starts with: a card for each kind of the catalog (`kinds.ts`), for each type a running plugin declares that no kind is for, and for each issuer a plugin declares, in the SDK's categories. A card says
// by itself whether it can be chosen and why not (no running plugin takes the type; the host does not serve the issuer), so that a person is never sent to a form that cannot be sent. Nothing here reads the host: the cards are made of what the page has.

/** What a card makes: a credential that is entered (`stored`), or one that an issuer makes from what it reads (`issued`). */
export type CardRoute = 'stored' | 'issued';

export type Card = {
  /** What chooses the card, unique among them: a kind's id, `type:<id>` for a type that no kind is for, `issuer:<key>` for an issuer. */
  readonly value: string;
  readonly route: CardRoute;
  readonly title: string;
  /** One line that says what it is, or whose it is. */
  readonly description: string;
  readonly category: GroupId;
  /** The tile of its category, or its kind's own. */
  readonly tile: KindTile;
  /** The glyph the plugin declares for its own type or issuer (a name the kit may not have: the page draws it where it does), or empty. */
  readonly declaredIcon: string;
  /** The catalog's kind, when the card is one. */
  readonly kind: Kind | undefined;
  /** The type of material a stored card enters; what an issued card makes. */
  readonly type: string;
  /** The running plugins that take it: those that declare the type, or the plugin that declares the issuer. */
  readonly plugins: readonly string[];
  /** The plugin whose own type or issuer this is, whose mark is drawn on it; empty for a kind of the catalog. */
  readonly owner: string;
  readonly issuer: IssuerFacts | undefined;
  /** Why it cannot be chosen, or nothing. */
  readonly unavailable: string | undefined;
  /** What a search matches it by, in lower case. */
  readonly found: string;
};

/**
 * What a card is filed under: a category of the SDK's closed list, or `issued`, the page's own group for the issuers that declare no category. An issuer is never filed under a category by what it makes: the catalog's kinds are its own products' words, and an issuer is another plugin's.
 */
export type GroupId = CategoryId | 'issued';

/** The group of the issuers that declare no category of their own. */
export const ISSUED_GROUP: {
  readonly id: 'issued';
  readonly title: string;
  readonly tile: KindTile;
} = { id: 'issued', title: GALLERY.issued, tile: { icon: 'clock', tone: 'neutral' } };

const GROUPS: ReadonlyArray<{
  readonly id: GroupId;
  readonly title: string;
  readonly tile: KindTile;
}> = [...CATEGORIES, ISSUED_GROUP];

/** The cards of one category, in the order the gallery shows them. */
export type GalleryGroup = {
  readonly id: GroupId;
  readonly title: string;
  readonly tile: KindTile;
  readonly cards: readonly Card[];
};

/** What the cards are made of. */
export type GalleryInput = {
  /** The running plugins that keep credentials. */
  readonly offering: ReadonlyArray<{ readonly id: string; readonly name: string }>;
  readonly declared: (plugin: string) => Declared | undefined;
  /** Every running plugin was asked what it declares: until then a card that no plugin takes yet is waiting and not refused. */
  readonly declaredAll: boolean;
  /** The read is over and a plugin could not say what it declares: a card that no plugin takes is not refused for it, it is not known. */
  readonly unread: boolean;
  readonly issuers: readonly IssuerFacts[];
};

const foundOf = (parts: readonly string[]): string => parts.join(' ').toLowerCase();

const titleOfCategory = (id: GroupId): string =>
  GROUPS.find((group) => group.id === id)?.title ?? '';

const tileOfCategory = (id: GroupId): KindTile =>
  GROUPS.find((group) => group.id === id)?.tile ?? { icon: 'key-round', tone: 'neutral' };

/** The cards: the catalog's kinds, then the types a plugin declares that no kind is for, then the issuers, each group of them in the order the plugins and the catalog give. */
export function cardsOf({
  offering,
  declared,
  declaredAll,
  unread,
  issuers,
}: GalleryInput): readonly Card[] {
  const nameOf = (id: string): string => offering.find((plugin) => plugin.id === id)?.name ?? id;
  const takes = (type: string): readonly string[] =>
    offering
      .filter(
        (plugin) => declared(plugin.id)?.types.some((candidate) => candidate.id === type) === true,
      )
      .map((plugin) => plugin.id);
  const untaken = declaredAll ? GALLERY.nobody : unread ? GALLERY.unread : GALLERY.reading;

  const kinds = KINDS.map((kind): Card => {
    const plugins = takes(kind.type);
    return {
      value: kind.id,
      route: 'stored',
      title: kind.title,
      description: kind.description,
      category: kind.category,
      tile: tileOfKind(kind),
      declaredIcon: '',
      kind,
      type: kind.type,
      plugins,
      owner: '',
      issuer: undefined,
      unavailable: plugins.length > 0 ? undefined : untaken,
      found: foundOf([
        kind.title,
        kind.description,
        titleOfCategory(kind.category),
        ...kind.keywords,
        ...plugins.map(nameOf),
      ]),
    };
  });

  // A type that a plugin declares and no kind is for is a card of its own, so that every type a person may enter can be chosen.
  const catalogued = new Set(KINDS.map((kind) => kind.type));
  const declaredTypes = new Map(
    offering.flatMap((plugin) =>
      (declared(plugin.id)?.types ?? [])
        .filter((type) => !catalogued.has(type.id))
        .map((type): [string, { readonly plugin: string; readonly type: EntryType }] => [
          type.id,
          { plugin: plugin.id, type },
        ]),
    ),
  );
  const own = [...declaredTypes.values()].map(({ plugin, type }): Card => {
    const category = categoryOf(type.category) ?? 'other';
    const owner = type.owner === '' ? plugin : type.owner;
    const plugins = takes(type.id);
    return {
      value: `type:${type.id}`,
      route: 'stored',
      title: type.word,
      description: type.description === '' ? GALLERY.from(nameOf(owner)) : type.description,
      category,
      tile: tileOfCategory(category),
      declaredIcon: type.icon,
      kind: undefined,
      type: type.id,
      plugins,
      owner,
      issuer: undefined,
      unavailable: undefined,
      found: foundOf([
        type.word,
        type.description,
        titleOfCategory(category),
        nameOf(owner),
        ...plugins.map(nameOf),
      ]),
    };
  });

  const issued = issuers.map((issuer): Card => {
    const category: GroupId = categoryOf(issuer.category) ?? 'issued';
    const why = ISSUED.reasons[issuer.reason] ?? '';
    return {
      value: `issuer:${issuer.key}`,
      route: 'issued',
      title: issuer.title,
      description:
        issuer.description === '' ? GALLERY.issuedBy(nameOf(issuer.plugin)) : issuer.description,
      category,
      tile: tileOfCategory(category),
      declaredIcon: issuer.icon,
      kind: undefined,
      type: issuer.produces,
      plugins: [issuer.plugin],
      owner: issuer.plugin,
      issuer,
      unavailable: issuer.serving
        ? undefined
        : GALLERY.unserved(issuer.reason === 'unknown' ? '' : why),
      found: foundOf([
        issuer.title,
        issuer.description,
        titleOfCategory(category),
        nameOf(issuer.plugin),
        GALLERY.issued,
      ]),
    };
  });

  return [...kinds, ...own, ...issued];
}

/** The cards a search leaves, in their categories in the catalog's order: every word typed must be found in a card's title, line, category, keywords or plugin names, in any case. A category with no card is not drawn. */
export function groupsOf(cards: readonly Card[], query: string): readonly GalleryGroup[] {
  const terms = query
    .toLowerCase()
    .split(/\s+/)
    .filter((term) => term !== '');
  const left = cards.filter((card) => terms.every((term) => card.found.includes(term)));
  return GROUPS.flatMap((group): GalleryGroup[] => {
    const inside = left.filter((card) => card.category === group.id);
    return inside.length === 0
      ? []
      : [{ id: group.id, title: group.title, tile: group.tile, cards: inside }];
  });
}

/**
 * The type as a kind presents it: the kind's words, examples, defaults and sections on the fields it names, a field the kind hides left out, and a prefix to hold a value to. A kind only TIGHTENS what the type declares: a field is hidden only where it may be left empty,
 * made required and never optional, given a default only where it is plain text, given an example never where it is a secret, and given a format only where the type declares none. A kind that names no field of the type changes none.
 */
export function applyKind(type: EntryType, kind: Kind | undefined): EntryType {
  if (kind === undefined) {
    return type;
  }

  const fields = type.fields.flatMap((field): EntryField[] => {
    const preset = Object.hasOwn(kind.fields, field.name) ? kind.fields[field.name] : undefined;
    if (preset === undefined) {
      return [field];
    }

    if (preset.hidden === true && !field.required) {
      return [];
    }

    const plainField = !field.secret && !field.multiline;
    return [
      {
        ...field,
        label: preset.label ?? field.label,
        help: preset.help ?? field.help,
        placeholder: field.secret ? field.placeholder : (preset.placeholder ?? field.placeholder),
        group: preset.group ?? field.group,
        required: field.required || preset.required === true,
        initial: plainField ? (preset.initial ?? field.initial) : field.initial,
        format: field.format === '' ? (preset.format ?? '') : field.format,
        starts: preset.starts,
      },
    ];
  });
  return {
    ...type,
    fields,
    groups:
      kind.groups === undefined
        ? type.groups
        : kind.groups.map((group) => ({ name: group.name, title: group.title, collapsed: false })),
  };
}

/** What is wrong with how a value begins, in the kind's own line (what is wrong and what to do), or nothing: a field that says no prefix and a blank value say nothing. The line never holds the value. */
export function startsWarning(
  field: Pick<EntryField, 'starts'>,
  value: string,
): string | undefined {
  const { starts } = field;
  return starts === undefined ||
    value === '' ||
    starts.with.some((prefix) => value.startsWith(prefix))
    ? undefined
    : starts.say;
}
