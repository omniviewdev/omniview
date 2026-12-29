import type { PlacementOf } from '@omniviewdev/runtime/internal/extensions-v2';
import type { KindTileTone, StatusRole, IconName } from '@omniviewdev/kit';
import type { ItemV1, TopItemV1 } from '@omniviewdev/runtime/ui/extensions/v2';

// What an item of a bar emits, checked against the `result` of its placement in the catalogue (`placements.v2.json`) before anything of it is kept or drawn. The members, their bounds and which are optional are the catalogue's, read here and not listed;
// the words of a vocabulary the catalogue names (`icon`, `tone`) are the kit's own. The value is read as exact own data (`plainAnswer`): no getter, proxy or `toString` of the contributor runs. A value that is not valid is refused whole, with the member
// that is not, and is never kept.

export type ItemPlacement = PlacementOf<'item'>;

/** A tone of a face: one of the kit's visual tones, or a status role. */
export type Tone = KindTileTone | StatusRole;

/** What each item placement answers: the types the catalogue generates for its `result`. A placement the catalogue adds is a type error here until it is named. */
export type Results = { readonly 'status-bar': ItemV1; readonly 'top-bar': TopItemV1 };

/** A result as the host holds it: the members that name a vocabulary are typed by the kit's own words, so that a face the host writes itself (a host item) with a word the kit has not is a type error. */
export type Typed<R> = {
  readonly [K in keyof R]: K extends 'icon' ? IconName : K extends 'tone' ? Tone : R[K];
};

export type Faces = { readonly [P in ItemPlacement]: Typed<Results[P]> };

/** What an item shows: its validated result, or what a host item says. */
export type BarFace<P extends ItemPlacement = ItemPlacement> = Faces[P];
