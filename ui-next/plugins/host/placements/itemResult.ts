import { isIconName, isKindTileTone, isStatusRole } from '@omniviewdev/kit';
import { PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v2';
import { line } from '../../../shell/core/notices/text';
import { NOT_DATA, plainAnswer } from '../extensions/extensionFeature';
import type { ItemPlacement, BarFace } from '../../../shell/chrome/itemFace';

/** What a member of a result says of itself in the catalogue. */
type Member = {
  readonly type?: string;
  readonly vocabulary?: string;
  readonly min?: number;
  readonly max?: number;
  readonly optional?: true;
};

/** How a value of each `type` of a member is read: the value to keep, or `undefined` for one that is not of the type. Text goes through the host's text gate, and one past its bound is refused and never cut. */
const TYPES: Readonly<Partial<Record<string, (value: unknown, member: Member) => unknown>>> = {
  text: (value, { max = 0 }) =>
    typeof value === 'string' && value.length <= max ? line(value, max) : undefined,
  flag: (value) => (typeof value === 'boolean' ? value : undefined),
  whole: (value, { min = 0, max = 0 }) =>
    typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max
      ? value
      : undefined,
};

/** The words of each vocabulary the catalogue names, as the kit has them. */
const VOCABULARIES: Readonly<Partial<Record<string, (word: string) => boolean>>> = {
  icon: isIconName,
  tone: (word) => isKindTileTone(word) || isStatusRole(word),
};

function read(member: Member, given: unknown): unknown {
  if (member.vocabulary !== undefined) {
    return typeof given === 'string' && (VOCABULARIES[member.vocabulary]?.(given) ?? false)
      ? given
      : undefined;
  }

  return member.type === undefined ? undefined : TYPES[member.type]?.(given, member);
}

/** What `readItem` made of a value: the face to show (`undefined`: the item is hidden), or the member that cannot be drawn, as a person reads it. */
export type ItemRead<P extends ItemPlacement = ItemPlacement> =
  | { readonly face: BarFace<P> | undefined }
  | { readonly refused: string };

const HIDDEN = Object.freeze({ face: undefined });

const refuse = (member: string): { readonly refused: string } => ({ refused: line(member, 48) });

/** The host's sentence for a value the bar cannot draw: what goes in the Problems tool and on the console, beside the names of the contributor and the offer. */
export const refusal = (member: string): string =>
  `It emitted a value the bar cannot draw: ${member}.`;

/**
 * What an item emitted, read against the placement's result. `undefined` hides the item. Anything outside the catalogue's members, a member that is not of its type or its bound, a required member that is not there and an item with nothing to draw (no text and no
 * glyph) is refused. `check` is called after each step a trap could use to withdraw the call, and throws when it was withdrawn: its throw is not caught here.
 */
export function readItem<P extends ItemPlacement>(
  placement: P,
  raw: unknown,
  check: () => void,
): ItemRead<P> {
  if (raw === undefined) {
    return HIDDEN;
  }

  const answer = plainAnswer(raw, check);
  if (!answer) {
    return refuse('not an object');
  }

  const members: Readonly<Record<string, Member>> = PLACEMENTS[placement].result.members;
  const { keys, own } = answer;
  for (const key of keys) {
    if (typeof key !== 'string' || !Object.hasOwn(members, key)) {
      return refuse(typeof key === 'string' ? key : 'a symbol');
    }
  }

  const face: Record<string, unknown> = {};
  for (const [name, member] of Object.entries(members)) {
    const given = keys.includes(name) ? own(name) : undefined;
    if (given === undefined && member.optional === true) {
      continue;
    }

    const value = given === NOT_DATA ? undefined : read(member, given);
    if (value === undefined) {
      return refuse(name);
    }

    face[name] = value;
  }

  // A glyph or text: with neither there is nothing to draw.
  if ((typeof face.text !== 'string' || face.text === '') && face.icon === undefined) {
    return refuse('text');
  }

  return { face: Object.freeze(face) as BarFace<P> };
}
