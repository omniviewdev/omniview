import { isIconName, isKindTileTone, isStatusRole, type IconName, type KindTileTone, type StatusRole } from '@omniviewdev/kit';
import { PLACEMENTS, type PlacementOf } from '@omniviewdev/runtime/internal/extensions-v1';
import type { ItemV1, TopItemV1 } from '@omniviewdev/runtime/ui/extensions/v1';
import { line } from '../../../shell/core/notices/text';
import { NOT_DATA, plainAnswer } from '../extensionFeature';

// What an item of a bar emits, checked against the `result` of its placement in the catalogue (`placements.v1.json`) before anything of it is kept or drawn. The members, their bounds and which are optional are the catalogue's, read here and not listed;
// the words of a vocabulary the catalogue names (`icon`, `tone`) are the kit's own. The value is read as exact own data (`plainAnswer`): no getter, proxy or `toString` of the contributor runs. A value that is not valid is refused whole, with the member
// that is not, and is never kept.

export type ItemPlacement = PlacementOf<'item'>;
/** A tone of a face: one of the kit's visual tones, or a status role. */
export type Tone = KindTileTone | StatusRole;

/** What each item placement answers: the types the catalogue generates for its `result`. A placement the catalogue adds is a type error here until it is named. */
type Results = { readonly 'status-bar': ItemV1; readonly 'top-bar': TopItemV1 };
/** A result as the host holds it: the members that name a vocabulary are typed by the kit's own words, so that a face the host writes itself (a host item) with a word the kit has not is a type error. */
type Typed<R> = { readonly [K in keyof R]: K extends 'icon' ? IconName : K extends 'tone' ? Tone : R[K] };
type Faces = { readonly [P in ItemPlacement]: Typed<Results[P]> };
/** What an item shows: its validated result, or what a host item says. */
export type BarFace<P extends ItemPlacement = ItemPlacement> = Faces[P];

/** What a member of a result says of itself in the catalogue. */
type Member = { readonly type?: string; readonly vocabulary?: string; readonly min?: number; readonly max?: number; readonly optional?: true };

/** How a value of each `type` of a member is read: the value to keep, or `undefined` for one that is not of the type. Text goes through the host's text gate, and one past its bound is refused and never cut. */
const TYPES: Readonly<Partial<Record<string, (value: unknown, member: Member) => unknown>>> = {
  text: (value, { max = 0 }) => (typeof value === 'string' && value.length <= max ? line(value, max) : undefined),
  flag: (value) => (typeof value === 'boolean' ? value : undefined),
  whole: (value, { min = 0, max = 0 }) => (typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max ? value : undefined),
};

/** The words of each vocabulary the catalogue names, as the kit has them. */
const VOCABULARIES: Readonly<Partial<Record<string, (word: string) => boolean>>> = {
  icon: isIconName,
  tone: (word) => isKindTileTone(word) || isStatusRole(word),
};

function read(member: Member, given: unknown): unknown {
  if (member.vocabulary !== undefined) {
    return typeof given === 'string' && (VOCABULARIES[member.vocabulary]?.(given) ?? false) ? given : undefined;
  }

  return member.type === undefined ? undefined : TYPES[member.type]?.(given, member);
}

/** What `readItem` made of a value: the face to show (`undefined`: the item is hidden), or the member that cannot be drawn, as a person reads it. */
export type ItemRead<P extends ItemPlacement = ItemPlacement> = { readonly face: BarFace<P> | undefined } | { readonly refused: string };

const HIDDEN = Object.freeze({ face: undefined });

const refuse = (member: string): { readonly refused: string } => ({ refused: line(member, 48) });

/** The host's sentence for a value the bar cannot draw: what goes in the Problems tool and on the console, beside the names of the contributor and the offer. */
export const refusal = (member: string): string => `It emitted a value the bar cannot draw: ${member}.`;

/**
 * What an item emitted, read against the placement's result. `undefined` hides the item. Anything outside the catalogue's members, a member that is not of its type or its bound, a required member that is not there and an item with nothing to draw (no text and no
 * glyph) is refused. `check` is called after each step a trap could use to withdraw the call, and throws when it was withdrawn: its throw is not caught here.
 */
export function readItem<P extends ItemPlacement>(placement: P, raw: unknown, check: () => void): ItemRead<P> {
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

/** Whether two faces say the same: the members of a face are text, numbers and flags. */
export function sameFace(a: BarFace | undefined, b: BarFace | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined) {
    return false;
  }

  const left: Readonly<Record<string, unknown>> = a;
  const right: Readonly<Record<string, unknown>> = b;
  const keys = Object.keys(left);
  return keys.length === Object.keys(right).length && keys.every((key) => Object.hasOwn(right, key) && Object.is(left[key], right[key]));
}
