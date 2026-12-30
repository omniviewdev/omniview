import { clip } from '../../../shell';
import { asOfWords } from '../home/asOf';
import { linkUnder, type CardDraft, type CardField, type CardPart, type StepOf } from './cardDraft';
import type { CardConflict, SaidCard, SaidField, SaidRow } from '../../../shell/organization/types';

/** The sentence under the environment: the word is a label, and the host does nothing because of it. */
export const LABEL_ONLY = 'Only a label: Omniview does not ask or block because of it.';

export const FIELD_WORDS: Readonly<Record<CardPart, string>> = {
  environment: 'Environment',
  criticality: 'Importance',
  owner: 'Owner',
  note: 'Note',
  tags: 'Tags',
  links: 'Links',
};

const SHOWN = 60;

/** "today 14:02", "yesterday 14:02", or the day. */
const whenOf = (at: string | undefined, now: Date): string =>
  asOfWords(at, now) ?? 'at a time that is not known';

/** Who said a field and when. Nothing for one that nobody ever said. */
export function saidBy(
  { set, revision, by, at }: Pick<SaidField, 'set' | 'revision' | 'by' | 'at'>,
  now: Date,
): string | undefined {
  return revision === 0
    ? undefined
    : `${set ? 'Set' : 'Cleared'} by ${by === undefined || by === 'person' ? 'you' : by} ${whenOf(at, now)}`;
}

/** A value as the sheet shows it. */
function valueWords(card: SaidCard, of: StepOf, value: unknown): string {
  if (typeof value === 'object' && value !== null) {
    const { title, address } = value as { readonly title?: unknown; readonly address?: unknown };
    return clip(
      [title, address].filter((part) => typeof part === 'string' && part !== '').join(', '),
      SHOWN,
    );
  }

  const text = String(value);
  const known =
    of === 'environment'
      ? (card.words.find(({ id }) => id === text)?.label ?? 'an environment that is not known here')
      : of === 'criticality' && text === 'critical'
        ? 'Critical'
        : undefined;
  return known ?? clip(text.replaceAll(/\s+/g, ' '), SHOWN);
}

/** What another window did to a field that is changed here too: "Another window set this to Staging at 14:02." */
export function conflictWords(
  card: SaidCard,
  of: StepOf,
  { set, value, by, at }: CardConflict,
  now: Date,
): string {
  // Nobody knows who and when, where the host keeps the change no longer.
  const when = by === '' ? '' : ` ${whenOf(at, now).replace(/^today /, 'at ')}`;
  const what = set
    ? `set this to ${valueWords(card, of, value)}`
    : of.startsWith('link:')
      ? 'removed this'
      : 'cleared this';
  return `${by === 'person' || by === '' ? 'Another window' : by} ${what}${when}.`;
}

/** What the person here made of the same field. */
export function mineWords(card: SaidCard, draft: CardDraft, of: StepOf): string {
  if (of === 'environment' && draft.word !== undefined) {
    return draft.word.label;
  }

  if (draft.unlinked.some(({ id }) => linkUnder(id) === of)) {
    return 'removed';
  }

  const value =
    draft.links.find(({ id }) => linkUnder(id) === of) ??
    draft.fields[of as CardField]?.value.trim() ??
    '';
  return value === '' ? 'cleared' : valueWords(card, of, value);
}

const named = (of: readonly CardPart[]): string => of.map((one) => FIELD_WORDS[one]).join(', ');

/** What is said of a system that was there before, and what was typed and is not saved for that. */
export function earlierWords(
  doubt: SaidRow['doubt'],
  of: readonly CardPart[],
  typed: readonly CardPart[] = [],
): string {
  const replaced = doubt === 'replaced';
  const stands =
    of.length === 0
      ? `This connection ${replaced ? 'was replaced' : 'changed'}`
      : `${replaced ? 'Set before this connection was replaced' : 'Not confirmed since this connection changed'}: ${named(of)}`;
  return typed.length === 0 ? stands : `${stands}. Not saved yet: ${named(typed)}`;
}
