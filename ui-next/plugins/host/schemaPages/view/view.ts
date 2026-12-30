import type { ColumnHint } from '@omniviewdev/runtime/ui/v2';
import type { UnitId } from '@omniviewdev/kit';

// What an Overview is made from: the sections of a view file, in the words and names of the SDK's `pkg/view` (`omniview.view/v1`, `View` and `Section`). The file is read and checked in Go; the window takes what was admitted and checks nothing of
// it again. What of an object is drawn is not trusted: see `lower.ts`.

/** An RFC 6901 pointer of plain keys into the body of an object ("/spec/limits/cpu"). Those of a table's columns go from each item. */
export type Path = string;

/** How a value is drawn. A row or a column with none draws any plain value, a text, a number or a boolean, as it stands. */
export type CellKind = ColumnHint['cell'] | 'duration' | 'quantity' | 'tags';

export type ValueSpec = {
  readonly id: string;
  readonly value: Path;
  readonly cell?: CellKind;
  /** Of a number, a quantity or a duration. */
  readonly unit?: UnitId;
  /** The role of each status word, for a status cell. */
  readonly roles?: Readonly<Record<string, string>>;
};

export type Row = ValueSpec & { readonly label: string };
export type Column = ValueSpec & { readonly title: string };

/** An amount, and what it is an amount of. Without `of` it is drawn alone. */
export type Meter = {
  readonly id: string;
  readonly label: string;
  readonly value: Path;
  readonly of?: Path;
  readonly unit?: UnitId;
};

export type Section =
  | {
      readonly id: string;
      readonly kind: 'facts';
      readonly title: string;
      readonly rows: readonly Row[];
    }
  | {
      readonly id: string;
      readonly kind: 'meters';
      readonly title: string;
      readonly meters: readonly Meter[];
    }
  | {
      readonly id: string;
      readonly kind: 'table';
      readonly title: string;
      readonly items: Path;
      readonly columns: readonly Column[];
    }
  | { readonly id: string; readonly kind: 'tags'; readonly title: string; readonly items: Path }
  /** The host's own: a view only places them. `fields` are the trees of everything, which the page draws after its own sections. */
  | { readonly id: string; readonly kind: 'identity' | 'conditions' | 'fields' };

export type View = {
  readonly sections: readonly Section[];
  /** A plugin's file, and not the host's own view. All of it stands from the first frame that shows the object: no section and no row of facts appears or goes with what the object holds. */
  readonly file?: true;
  /** The representations the file names; none names any. */
  readonly representations?: readonly string[];
};

/** The host's own view of a type, which a person sees where no plugin lays the Overview out. What the type's presentation says decides what its identity and conditions hold. */
export const DERIVED_VIEW: View = {
  sections: [
    { id: 'identity', kind: 'identity' },
    { id: 'conditions', kind: 'conditions' },
    { id: 'fields', kind: 'fields' },
  ],
};
