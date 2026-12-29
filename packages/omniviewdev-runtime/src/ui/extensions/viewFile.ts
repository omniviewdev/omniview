/**
 * A view file written in TypeScript: the Overview of one type of object, as data. The plugin's build writes it out as the
 * YAML of the format `omniview.view/v1`, which is what the app, the packager and `ov view check` read; `schema/view/v1.json`
 * of the plugin SDK says what it holds. These types say what a type can of it: `ov view check` says the rest.
 */

/** A pointer of plain keys into the body of the object, or from an item of a table into the item. */
type Path = `/${string}`;

export type ViewUnitV1 =
  | 'none'
  | 'cores'
  | 'bytes'
  | 'seconds'
  | 'count'
  | 'ratio'
  | 'percent'
  | 'bytes_per_second'
  | 'count_per_second';

export type ViewRoleV1 =
  | 'healthy'
  | 'running'
  | 'progress'
  | 'attention'
  | 'error'
  | 'stopped'
  | 'info';

/** How one value is drawn: each cell with the unit and the roles that it takes, and no other. */
type Cell =
  | {
      readonly cell?: 'text' | 'bool' | 'age' | 'time' | 'tags';
      readonly unit?: never;
      readonly roles?: never;
    }
  | { readonly cell: 'number'; readonly unit?: ViewUnitV1; readonly roles?: never }
  | { readonly cell: 'quantity'; readonly unit: ViewUnitV1; readonly roles?: never }
  | { readonly cell: 'duration'; readonly unit?: 'seconds'; readonly roles?: never }
  | {
      readonly cell: 'status';
      readonly unit?: never;
      readonly roles: Readonly<Record<string, ViewRoleV1>>;
    };

export type ViewRowV1 = {
  readonly id: string;
  readonly label: string;
  readonly value: Path;
} & Cell;

export type ViewColumnV1 = {
  readonly id: string;
  readonly title: string;
  readonly value: Path;
} & Cell;

export type ViewMeterV1 = {
  readonly id: string;
  readonly label: string;
  readonly value: Path;
  readonly of?: Path;
  readonly unit?: ViewUnitV1;
};

type AtLeastOne<T> = readonly [T, ...T[]];

export type ViewSectionV1 =
  | {
      readonly id: string;
      readonly kind: 'facts';
      readonly title: string;
      readonly rows: AtLeastOne<ViewRowV1>;
    }
  | {
      readonly id: string;
      readonly kind: 'meters';
      readonly title: string;
      readonly meters: AtLeastOne<ViewMeterV1>;
    }
  | {
      readonly id: string;
      readonly kind: 'table';
      readonly title: string;
      readonly items: Path;
      readonly columns: AtLeastOne<ViewColumnV1>;
    }
  | { readonly id: string; readonly kind: 'tags'; readonly title: string; readonly items: Path }
  | { readonly id: string; readonly kind: 'identity' | 'conditions' | 'fields' };

/** One view file: `format` and `kind: detail` are written for you, and every other member is the file's, by the same name. */
export type ViewFileV1 = {
  /** The plugin that owns the type. Left out for the plugin's own types, the only ones the app draws yet. */
  readonly provider?: string;
  /** One exact resource type, as its catalog writes it. */
  readonly type: string;
  readonly representations?: AtLeastOne<string>;
  readonly sections: AtLeastOne<ViewSectionV1>;
};

/** The default export of a `src/views/<name>.view.ts`, written out as `views/<name>.yaml` beside `plugin.yaml`. */
export function defineView(view: ViewFileV1): ViewFileV1 {
  return view;
}
