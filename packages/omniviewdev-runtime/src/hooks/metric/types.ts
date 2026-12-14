import type { AccessRoute, ResourceAddress } from '../../resource/v2/reference';

// The shapes the finite metric hooks take and give, in the runtime's own terms. They are the hooks' public types on both entries: `ui/v2` may reach no
// library of the previous UI and no generated wire class (its rules 2 and 4), and the main entry's callers keep compiling, because the wire classes
// they pass are assignable to these and the previous UI's charts take these as they are (`@omniviewdev/base-ui/metrics` `MetricUnit`, `NumericPoint`).

/** The source that measures: a plugin's connection, and for an external source its datasource. A native source is the resource owner's own. */
export interface MetricSource {
  readonly plugin_id: string;
  readonly connection_id: string;
  readonly datasource_uid: string;
  readonly datasource_kind: string;
  readonly native?: boolean;
}

/** The reference of a target: the resource's address and, when the owner observed one, its incarnation. */
export interface MetricTargetReference {
  readonly address: ResourceAddress;
  readonly incarnation?: string | null;
}

/** One resource a page asks the measurements of: the host's token for it (a record's key), its reference and the route it was read through, never anything rebuilt from its body. */
export interface MetricTarget {
  readonly token: string;
  readonly reference: MetricTargetReference;
  readonly route: AccessRoute;
}

/** One metric a source serves for a resource type: its ID, name, physical unit (`cores`, `bytes`, `seconds`, `count`, `ratio`, `percent`, `bytes_per_second`, `count_per_second`) and the shapes it answers (`current`, `range`). */
export interface MetricDescriptor {
  readonly id: string;
  readonly name: string;
  readonly resource_key: string;
  readonly unit: string;
  readonly shapes: readonly string[];
  readonly description: string;
  readonly source?: MetricSource | null;
  readonly range_reuse?: boolean;
  readonly range_to_current?: boolean;
}

/** What a source serves for one resource type: its metrics, the most targets one collection takes, and how old a current sample may be (nanoseconds; 0 is unknown). */
export interface MetricCatalog {
  readonly source: MetricSource;
  readonly metrics: readonly MetricDescriptor[];
  readonly max_targets: number;
  readonly max_sample_age: number;
}

/** The unit of a prepared result, from its metric's physical unit. The host never converts a value or guesses a denominator. */
export type PreparedMetricUnit =
  | { readonly kind: 'cpu'; readonly base: 'cores' | 'millicores' }
  | { readonly kind: 'bytes'; readonly display: 'binary' | 'decimal' }
  | { readonly kind: 'duration'; readonly base: 'seconds' | 'milliseconds' }
  | { readonly kind: 'ratio' | 'percent' | 'count' | 'number' }
  | { readonly kind: 'rate'; readonly numerator: 'count' | 'bytes' };

/** One point of a range, at its instant in epoch milliseconds. A `null` value is a gap: the source had no sample there, which is never a zero. */
export interface PreparedMetricPoint {
  readonly timeMs: number;
  readonly value: number | null;
}

/** The admitted reference a result belongs to, copied from its target and frozen. Series dimensions never supply resource identity. */
export interface PreparedMetricReference {
  readonly incarnation?: string | undefined;
  readonly address: {
    readonly provider: string;
    readonly authority: string;
    readonly type: string;
    readonly id: string;
    readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>;
  };
}
