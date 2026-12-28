import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';

/** One thing that was left open: what an action did and the opposite that takes it back. As `leftopen/desktop` lists it. */
export type LeftOpenEntry = {
  readonly id: string;
  readonly state: 'open' | 'not_read' | 'not_known';
  /** Since when the state it is in holds. */
  readonly since: string;
  /** When the action that opened it ran. */
  readonly at: string;
  readonly who: {
    readonly kind: 'person' | 'agent' | 'automation';
    readonly label?: string | undefined;
  };
  readonly plugin: string;
  readonly connection: { readonly id: string; readonly name: string };
  readonly action: { readonly id: string; readonly label: string };
  readonly reverse: { readonly id: string; readonly label: string };
  readonly object: {
    readonly type: string;
    readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>;
    readonly name: string;
  };
  readonly runId: string;
  /** Present only while the opposite can be run now. */
  readonly target?:
    | { readonly reference: ResourceReference; readonly route: { readonly connection: string } }
    | undefined;
};
