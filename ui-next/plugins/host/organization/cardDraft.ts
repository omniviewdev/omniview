import type {
  CardStep,
  SaidCard,
  SaidLink,
  SaidRow,
  SaidTag,
} from '../../../shell/organization/types';

// What the person changed of a card and did not save yet. The card under it is told anew while it is open, and shows through wherever they changed nothing. A field that they changed keeps the revision that they saw when they began: the host then knows whether
// another window wrote it since. Nothing is judged here that the host judges: what is sent is what differs.

export const CARD_FIELDS = ['environment', 'criticality', 'owner', 'note'] as const;
export type CardField = (typeof CARD_FIELDS)[number];

/** `again`: the same value is said again, of the system that is there now. */
type FieldDraft = {
  readonly value: string;
  readonly was: number;
  readonly again?: true | undefined;
};
export type LinkFields = Pick<SaidLink, 'id' | 'title' | 'address'>;
/** `was` is absent for a link that is new. */
type LinkDraft = LinkFields & {
  readonly was?: number | undefined;
  readonly again?: true | undefined;
};
/** A word that the environment gets and that is not there yet. `production` is absent until the person has said it. */
export type WordDraft = {
  readonly id: string;
  readonly label: string;
  readonly production?: boolean | undefined;
};

export type CardDraft = {
  readonly fields: Readonly<Partial<Record<CardField, FieldDraft>>>;
  readonly word?: WordDraft | undefined;
  readonly added: readonly string[];
  readonly dropped: readonly string[];
  readonly links: readonly LinkDraft[];
  readonly unlinked: ReadonlyArray<{ readonly id: string; readonly was: number }>;
};

export const NO_DRAFT: CardDraft = { fields: {}, added: [], dropped: [], links: [], unlinked: [] };

/** What a step is of, where another window can have written the same: a field, or a link by its id. */
export type StepOf = CardField | `link:${string}`;
/** What a card has of links: that of a folder has them as that of a connection does. */
type Linked = Pick<SaidCard, 'links'>;

export const linkUnder = (id: string): StepOf => `link:${id}`;

const folded = (text: string): string => text.trim().normalize('NFC').toLowerCase();
const same = (a: string, b: string): boolean => folded(a) === folded(b);
const without = (list: readonly string[], text: string): readonly string[] =>
  list.filter((one) => !same(one, text));
const isUnlinked = (draft: CardDraft, id: string): boolean =>
  draft.unlinked.some((one) => one.id === id);
const isBlank = (link: LinkFields): boolean =>
  link.title.trim() === '' && link.address.trim() === '';
const sameLink = (a: LinkFields, b: LinkFields): boolean =>
  a.title.trim() === b.title && a.address.trim() === b.address;

export const valueIn = (card: SaidCard, draft: CardDraft, field: CardField): string =>
  draft.fields[field]?.value ?? card[field].value;

export function withField(
  card: SaidCard,
  draft: CardDraft,
  field: CardField,
  value: string,
): CardDraft {
  const { was = card[field].revision, again } = draft.fields[field] ?? {};
  const fields = { ...draft.fields, [field]: { value, was, again } };
  return {
    ...draft,
    fields,
    ...(field === 'environment' && value !== draft.word?.id ? { word: undefined } : {}),
  };
}

export const withWord = (card: SaidCard, draft: CardDraft, word: WordDraft): CardDraft => ({
  ...withField(card, draft, 'environment', word.id),
  word,
});

export function tagsIn(
  card: SaidCard,
  draft: CardDraft,
): ReadonlyArray<Pick<SaidTag, 'text' | 'by' | 'at'>> {
  const kept = card.tags.filter(({ text }) => !draft.dropped.some((one) => same(one, text)));
  return [
    ...kept,
    ...draft.added
      .filter((text) => !kept.some((one) => same(one.text, text)))
      .map((text) => ({ text })),
  ];
}

export function withTag(card: SaidCard, draft: CardDraft, text: string): CardDraft {
  const dropped = without(draft.dropped, text);
  return folded(text) === '' ||
    tagsIn(card, { ...draft, dropped }).some((one) => same(one.text, text))
    ? { ...draft, dropped }
    : { ...draft, dropped, added: [...draft.added, text.trim()] };
}

export function withoutTag(card: SaidCard, draft: CardDraft, text: string): CardDraft {
  const stored = card.tags.find((one) => same(one.text, text));
  return {
    ...draft,
    added: without(draft.added, text),
    dropped: stored === undefined ? draft.dropped : [...without(draft.dropped, text), stored.text],
  };
}

export function linksIn(card: Linked, draft: CardDraft): readonly LinkFields[] {
  const written = new Map(draft.links.map((link) => [link.id, link]));
  const kept = card.links.filter(({ id }) => !isUnlinked(draft, id));
  return [
    ...kept.map((link) => written.get(link.id) ?? link),
    ...draft.links.filter(({ id }) => !card.links.some((one) => one.id === id)),
  ];
}

export function withLink(
  card: Linked,
  draft: CardDraft,
  { id, title, address }: LinkFields,
): CardDraft {
  const before = draft.links.find((one) => one.id === id);
  const link: LinkDraft = {
    id,
    title,
    address,
    was: before === undefined ? card.links.find((one) => one.id === id)?.revision : before.was,
    again: before?.again,
  };
  return {
    ...draft,
    links:
      before === undefined
        ? [...draft.links, link]
        : draft.links.map((one) => (one.id === id ? link : one)),
  };
}

export const withoutLink = (card: Linked, draft: CardDraft, id: string): CardDraft => ({
  ...draft,
  links: draft.links.filter((one) => one.id !== id),
  unlinked: [
    ...draft.unlinked,
    ...card.links.flatMap((one) =>
      one.id === id
        ? [{ id, was: draft.links.find((link) => link.id === id)?.was ?? one.revision }]
        : [],
    ),
  ],
});

/** The first thing that is missing, as the reason why the card cannot be saved yet. What the host refuses it says itself. */
export function problemOf(card: SaidCard, draft: CardDraft): string | undefined {
  const { word } = draft;
  if (word !== undefined) {
    if (word.label.trim() === '') {
      return 'Name the environment';
    }

    if (card.words.some(({ label }) => same(label, word.label))) {
      return 'This environment is there already';
    }

    if (word.production === undefined) {
      return 'Say if it counts as production';
    }
  }

  return linkProblemOf(card, draft);
}

/** The same of its links alone. */
export const linkProblemOf = (card: Linked, draft: CardDraft): string | undefined =>
  linksIn(card, draft).some((link) => link.address.trim() === '' && !isBlank(link))
    ? 'A link needs an address'
    : undefined;

/** The steps of the links alone, of a connection or a folder. */
export function linkStepsOf(
  card: Linked,
  draft: CardDraft,
  where: Pick<CardStep, 'at' | 'group'>,
): ReadonlyArray<{ readonly step: CardStep; readonly of: StepOf }> {
  const steps: Array<{ readonly step: CardStep; readonly of: StepOf }> = [];
  // A link whose words were all taken out is taken off.
  const emptied = draft.links.flatMap(({ was, ...link }) =>
    was !== undefined && isBlank(link) ? [{ id: link.id, was }] : [],
  );
  for (const { id, was } of [...draft.unlinked, ...emptied]) {
    if (card.links.some((one) => one.id === id)) {
      steps.push({ of: linkUnder(id), step: { do: 'dropLink', ...where, field: id, was } });
    }
  }

  for (const link of draft.links) {
    const stored = card.links.find((one) => one.id === link.id);
    if (isBlank(link) || (stored !== undefined && link.again !== true && sameLink(link, stored))) {
      continue;
    }

    const value = { title: link.title.trim(), address: link.address.trim() };
    steps.push({
      of: linkUnder(link.id),
      step:
        link.was === undefined
          ? { do: 'putLink', ...where, value }
          : { do: 'putLink', ...where, field: link.id, value, was: link.was },
    });
  }

  return steps;
}

/** What the change is made of, each step with what it is of. */
export function stepsOf(
  card: SaidCard,
  draft: CardDraft,
  at: string,
): ReadonlyArray<{ readonly step: CardStep; readonly of?: StepOf | undefined }> {
  const steps: Array<{ readonly step: CardStep; readonly of?: StepOf | undefined }> = [];
  const { word } = draft;
  if (word?.production !== undefined) {
    steps.push({
      step: {
        do: 'putWord',
        field: word.id,
        value: { label: word.label.trim(), production: word.production },
        was: 0,
      },
    });
  }

  for (const field of CARD_FIELDS) {
    const said = draft.fields[field];
    const value = said?.value.trim();
    if (
      said !== undefined &&
      value !== undefined &&
      (said.again === true || value !== card[field].value)
    ) {
      steps.push({
        of: field,
        step:
          value === ''
            ? { do: 'clear', at, field, was: said.was }
            : { do: 'set', at, field, value, was: said.was },
      });
    }
  }

  for (const text of draft.dropped) {
    if (card.tags.some((one) => same(one.text, text))) {
      steps.push({ step: { do: 'dropTag', at, value: text } });
    }
  }

  for (const text of draft.added) {
    steps.push({ step: { do: 'addTag', at, value: text } });
  }

  return [...steps, ...linkStepsOf(card, draft, { at })];
}

/** What the person answers where another window wrote: theirs stands, or mine is written over what `revision` is. */
export function answered(
  draft: CardDraft,
  of: StepOf,
  answer: 'mine' | 'theirs',
  revision: number,
): CardDraft {
  if (of.startsWith('link:')) {
    const settled = <T extends { readonly id: string }>(all: readonly T[]) =>
      all.flatMap((one) =>
        linkUnder(one.id) !== of ? [one] : answer === 'mine' ? [{ ...one, was: revision }] : [],
      );
    return { ...draft, links: settled(draft.links), unlinked: settled(draft.unlinked) };
  }

  const field = of as CardField;
  const { [field]: mine, ...others } = draft.fields;
  return {
    ...draft,
    fields:
      answer === 'mine' && mine !== undefined
        ? { ...others, [field]: { ...mine, was: revision } }
        : others,
    ...(answer === 'theirs' && field === 'environment' ? { word: undefined } : {}),
  };
}

const SYSTEM_FIELDS = [
  'environment',
  'criticality',
  'owner',
  'note',
] as const satisfies readonly CardField[];

export type CardPart = CardField | 'tags' | 'links';

const openTags = (card: SaidCard, draft: CardDraft): readonly SaidTag[] =>
  card.tags.filter(
    (tag) =>
      tag.doubt !== undefined &&
      ![...draft.added, ...draft.dropped].some((one) => same(one, tag.text)),
  );
const openLinks = (card: SaidCard, draft: CardDraft): readonly SaidLink[] =>
  card.links.filter(
    (link) =>
      link.doubt !== undefined &&
      !isUnlinked(draft, link.id) &&
      !draft.links.some(
        (one) => one.id === link.id && (one.again === true || !sameLink(one, link)),
      ),
  );

/** What stands on the card of an earlier system, and that the person has not answered for. */
export function earlierOf(card: SaidCard, draft: CardDraft): readonly CardPart[] {
  return [
    ...SYSTEM_FIELDS.filter(
      (field) =>
        card[field].doubt !== undefined &&
        draft.fields[field]?.again !== true &&
        valueIn(card, draft, field) === card[field].value,
    ),
    ...(openTags(card, draft).length > 0 ? ['tags' as const] : []),
    ...(openLinks(card, draft).length > 0 ? ['links' as const] : []),
  ];
}

/** What the person changed of what is said of a system, which is not saved yet. */
export function typedOfSystem(draft: CardDraft): readonly CardPart[] {
  return [
    ...SYSTEM_FIELDS.filter((field) => draft.fields[field] !== undefined),
    ...(draft.added.length + draft.dropped.length > 0 ? ['tags' as const] : []),
    ...(draft.links.length + draft.unlinked.length > 0 ? ['links' as const] : []),
  ];
}

/** Whether what is of an earlier system was replaced, or is not confirmed. */
export const doubtOf = (card: SaidCard): SaidRow['doubt'] => {
  const doubts = [
    ...SYSTEM_FIELDS.map((field) => card[field]),
    ...card.tags,
    ...card.links,
  ].flatMap(({ doubt }) => doubt ?? []);
  return doubts.includes('replaced') ? 'replaced' : doubts[0];
};

/** Everything of an earlier system is said again of the one that is there now (`keep`), or taken off the card. */
export function sayAgain(card: SaidCard, draft: CardDraft, keep: boolean): CardDraft {
  const of = earlierOf(card, draft);
  const fields = Object.fromEntries(
    SYSTEM_FIELDS.filter((field) => of.includes(field)).map((field): [CardField, FieldDraft] => [
      field,
      {
        value: keep ? card[field].value : '',
        was: card[field].revision,
        ...(keep ? { again: true } : {}),
      },
    ]),
  );
  const tags = openTags(card, draft).map(({ text }) => text);
  const links = openLinks(card, draft);
  const others = draft.links.filter((one) => !links.some(({ id }) => id === one.id));
  return {
    ...draft,
    fields: { ...draft.fields, ...fields },
    ...(keep
      ? {
          added: [...draft.added, ...tags],
          links: [
            ...others,
            ...links.map(({ id, title, address, revision }): LinkDraft => ({
              id,
              title,
              address,
              was: revision,
              again: true,
            })),
          ],
        }
      : {
          dropped: [...draft.dropped, ...tags],
          links: others,
          unlinked: [
            ...draft.unlinked,
            ...links.map(({ id, revision }) => ({ id, was: revision })),
          ],
        }),
  };
}
