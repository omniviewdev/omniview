import type { TagItem } from '@omniviewdev/kit';
import type { GraphKit } from './kit';
import type { ReadEndReason, ReadVersion } from './read';
import { compareText } from '../values';

// What the history recorded of a resource in one version, as data: its labels, its details, and when the version began and ended. The versions of a list are newest first, as the host gives them. Pure.

/** A line of the details a version recorded: its name, its value, and whether the value is an identifier. A value that is `undefined` was recorded as nothing. `items`: the value is a list of scalars, drawn as its items (`value` holds the same list as one line of text); `moreItems`: how many it holds past the ones listed. */
export type RecordedFact = {
  readonly id: string;
  readonly label: string;
  readonly value: string | undefined;
  readonly mono: boolean;
  readonly items?: readonly string[];
  readonly moreItems?: number;
};

/** When a version began or ended, as far as the history knows: the instant the host noticed it and, when it noticed it only after a gap in what it observed, the start of that gap (`after`): it happened some time after `after` and no later than `at`. `after` is empty when the host saw it happen. */
export type RecordedWhen = { readonly at: string; readonly after: string };

/** What the history recorded of a resource in one version: its labels, its details, and when the version began and ended. */
export type RecordedVersion = {
  readonly labels: readonly TagItem[];
  /** The labels the resource carries and whose values the history does not hold (secret, personal or volatile ones), by key alone: they are the resource's, recorded by name only, and are never to be drawn as absent or empty. */
  readonly withheldLabels: readonly TagItem[];
  /** `undefined`: no details are recorded of it. */
  readonly attributes: readonly RecordedFact[] | undefined;
  /** The details past the ones listed. */
  readonly moreAttributes: number;
  readonly began: RecordedWhen;
  /** When the version ended and why; absent while it is current. */
  readonly ended: { readonly when: RecordedWhen; readonly reason: ReadEndReason } | undefined;
};

/** The version of a resource that was current at an instant (`at`, or now when `undefined`): the newest whose interval holds it. */
export function versionAt(
  versions: readonly ReadVersion[],
  at: string | undefined,
  kit: Pick<GraphKit, 'parseInstant'>,
): ReadVersion | undefined {
  const point = at === undefined ? undefined : kit.parseInstant(at);
  return versions.find((version) => {
    const from = kit.parseInstant(version.from);
    if (from === undefined) {
      return false;
    }

    if (point === undefined) {
      return version.to === '';
    }

    const to = version.to === '' ? undefined : kit.parseInstant(version.to);
    return from <= point && (to === undefined || point < to);
  });
}

/** The most details listed: the history records up to 256 KiB for a version, and a panel is not the place to read them all. */
export const MOST_DETAILS = 40;
const LONGEST_VALUE = 240;

/** The most items of a list that are listed in a line of details. */
export const MOST_ITEMS = 12;

const cut = (text: string): string =>
  text.length > LONGEST_VALUE ? `${text.slice(0, LONGEST_VALUE - 1)}…` : text;

const scalarText = (value: unknown): string | undefined =>
  typeof value === 'string'
    ? value
    : typeof value === 'number' || typeof value === 'boolean'
      ? String(value)
      : undefined;

/** The items of a list of scalars (strings, numbers, booleans), each cut as a value is, and at most `MOST_ITEMS`; nothing for anything else: an empty list, or a list with a list or an object in it, which stay text. */
function listItems(
  value: unknown,
): { readonly items: readonly string[]; readonly more: number } | undefined {
  if (!Array.isArray(value) || value.length === 0) {
    return undefined;
  }

  const texts = value.map(scalarText);
  if (texts.some((text) => text === undefined)) {
    return undefined;
  }

  return {
    items: texts.slice(0, MOST_ITEMS).map((text) => cut(text ?? '')),
    more: Math.max(0, texts.length - MOST_ITEMS),
  };
}

function valueText(value: unknown): string | undefined {
  if (value === null || value === undefined) {
    return undefined;
  }

  return cut(scalarText(value) ?? JSON.stringify(value));
}

/** The details of a version: one line for each key of the object the host recorded, in the order it gave them. Nothing, when the version has no object. */
export function attributeFacts(
  attributes: unknown,
): { readonly facts: readonly RecordedFact[]; readonly more: number } | undefined {
  if (typeof attributes !== 'object' || attributes === null || Array.isArray(attributes)) {
    return undefined;
  }

  const entries = Object.entries(attributes);
  return {
    facts: entries.slice(0, MOST_DETAILS).map(([key, value]) => {
      const list = listItems(value);
      return list === undefined
        ? {
            id: key,
            label: key,
            value: valueText(value),
            mono: typeof value === 'string' && value !== '',
          }
        : {
            id: key,
            label: key,
            value: list.items.join(', '),
            mono: true,
            items: list.items,
            moreItems: list.more,
          };
    }),
    more: Math.max(0, entries.length - MOST_DETAILS),
  };
}

/** The labels of a version, in order of key. A label with no value is a key alone. */
export const labelItemsOf = (labels: ReadVersion['labels']): readonly TagItem[] =>
  Object.entries(labels)
    .sort(([a], [b]) => compareText(a, b))
    .map(([key, value]) => ({ key, value }));

/** What the history recorded in one version of a resource: its labels (the ones it holds, and the keys of the ones it holds by name only), its details, and when the version began and ended. */
export function recordedOfVersion(version: ReadVersion): RecordedVersion {
  const details = attributeFacts(version.attributes);
  return {
    labels: labelItemsOf(version.labels),
    withheldLabels: version.withheldLabels.map((key) => ({ key })),
    attributes: details?.facts,
    moreAttributes: details?.more ?? 0,
    began: { at: version.from, after: version.fromGap },
    ended:
      version.to === ''
        ? undefined
        : { when: { at: version.to, after: version.toGap }, reason: version.endReason },
  };
}
