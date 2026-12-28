import type { GraphCoverage } from '../../resource/v2/graph-history.js';
import type { GraphAnchorV1, GraphHostV1, Signal } from '../graphHost.js';
import type { PANELS, CELLS, NamingPointId } from './outlets.gen.js';
import type { Selector } from './typeselect.js';
import {
  HOST_POINTS,
  type HostPoint,
  type PLACEMENTS,
  type PlacementOf,
  type PublishedProtocol,
  type ResultOf,
} from './placements.js';

export type { ItemV1, TopItemV1 } from './placements.js';
export { defineView } from './viewFile.js';
export type {
  ViewColumnV1,
  ViewFileV1,
  ViewMeterV1,
  ViewRoleV1,
  ViewRowV1,
  ViewSectionV1,
  ViewUnitV1,
} from './viewFile.js';
export type {
  ScopedSettingReadV1,
  ScopedSettingsV1,
  ScopedSetResultV1,
  SettingsEditorMetadataV2,
  SettingsEditorPropsV2,
  SettingsEditorV2,
  SettingsPagePropsV1,
  SettingsPageV1,
  SettingsFocusTarget,
  SettingsViewComponent,
} from './settingsViews.js';

/** Pure authoring data. These builders do not register, discover or authorize anything. */
type Fields = Readonly<Record<string, 'number' | 'string' | 'list'>>;
type Key<F extends Fields> = Extract<keyof F, string>;
type Scalar<Tag> = Tag extends 'number'
  ? number
  : Tag extends 'string'
    ? string
    : Tag extends 'list'
      ? readonly string[]
      : never;
type Values<F extends Fields> = { readonly [K in keyof F]: Scalar<F[K]> };
type FactSchema = { readonly label: 'string'; readonly value: 'string' };
type Versioned = `${string}/${string}@${number}`;

/**
 * What a view or a section reads through the links of the page's resource. `kinds` are types of the contributor's own plugin, or, with `of`, types of the plugin of the page's connection, which lends them: the contributor's manifest requires them (`get`) and that plugin exports
 * them. A type of another plugin than `of` or the contributor's matches nothing, and one of the host is refused when the plugin loads. `relationships` keeps the links of those
 * relationships alone. `includeWeak` asks for the links of weak keys too, which the host reads only while the person's setting allows them. The links are those that keys make; for types of the page's plugin (`of`, or your own on your own plugin's page) also the relationships that it declares between them and that name their target. A selector match is none.
 */
export type OfferLinkedV2 = {
  readonly of?: string;
  readonly kinds: readonly [string, ...string[]];
  readonly relationships?: readonly [string, ...string[]];
  readonly includeWeak?: true;
};

// What an owner defines for the points it declares. A protocol of kind `item` is the host's alone: it is published (`PUBLISHED_PROTOCOLS`), and an owner has no `defineProtocol` of that kind.
type OwnerDefinition =
  | {
      readonly kind: 'section';
      readonly fields: Fields;
      readonly optional?: readonly string[];
      readonly schema: FactSchema;
    }
  | { readonly kind: 'menu'; readonly fields: Fields; readonly optional?: readonly string[] }
  | { readonly kind: 'view'; readonly fields: Fields; readonly optional?: readonly string[] };
type Definition =
  | OwnerDefinition
  | {
      readonly kind: 'item' | 'cell';
      readonly fields: Fields;
      readonly optional?: readonly string[];
    };
/** What a plugin states of types of its own: the types, and the facts of them that others may test and read. A name is a fact that the plugin's catalog declares for those types. */
type FactsDefinition = {
  readonly kind: 'facts';
  readonly types: Selectors;
  readonly fields: Fields;
};
/**
 * A set of facts of types, made by `defineProtocol` and published by its plugin (`definePlugin({ facts })`). An offer at a point of the host that is at a resource names one (`facts: rowFacts`): it applies to the set's types of that
 * plugin, and may request and test the set's fields. The host reads them from what it holds of the object, so they are the same on a page and in a row. Within a major of its id a set may gain fields and types; none is removed and none changes its kind.
 */
export type TypeFactsV1 = FactsDefinition & { readonly id: string; readonly published: false };

/** A protocol the host publishes (the catalogue is its definition), or the complete definition of a private protocol. Preserve literals in named point exports. */
export type Protocol =
  | PublishedProtocol
  | (OwnerDefinition & { readonly id: string; readonly published: false });
/** A protocol a plugin defines: what the host publishes is a point of its own, and no plugin declares a point with it. */
type OwnerProtocol = Extract<Protocol, { readonly published: false }>;
type Kind = Protocol['kind'];
type ProtocolOf<K extends Kind> = Extract<Protocol, { readonly kind: K }>;
// Where each kind of protocol can be placed is the catalogue's (`placements.v2.json`), not a list of this file's.
type Placements = { [K in Kind]: { readonly placement: PlacementOf<K> } };
/** Where a point of a plugin can be: the placement of a point the host declares is the host's alone. */
type OwnerPointOptions<P extends Protocol> = {
  readonly label: string;
  readonly placement: Exclude<PlacementOf<P['kind']>, HostPoint['placement']>;
};
type PointOptions<P extends Protocol> = { readonly label: string } & Placements[P['kind']];

/** A reference, not a handle. Annotations of this broad type erase a point's public contract. */
export type PointRef<P extends Protocol = Protocol> = P extends Protocol
  ? { readonly owner: string; readonly id: string; readonly protocol: P } & PointOptions<P>
  : never;

type Only<A, K extends PropertyKey> = A & Record<Exclude<keyof A, K>, never>;
// Unlike optional owner input, descriptor members must be definitely present or definitely absent.
type Declaration<A, K extends PropertyKey> = Only<Required<A>, K>;
type ClosedMap<M> = string extends keyof M
  ? never
  : Exclude<keyof M, string> extends never
    ? Required<M>
    : never;
type Literal<S extends string> = string extends S ? never : S;
type ConcreteProtocol<P extends Protocol> = { readonly id: Literal<P['id']> } & CheckedDefinition<
  P,
  'id' | 'published'
> &
  (P extends PublishedProtocol
    ? { readonly fields: Declaration<P['fields'], keyof P['fields']> }
    : unknown);
type Distinct<
  Tuple extends readonly string[],
  Seen extends string = never,
> = number extends Tuple['length']
  ? never
  : Tuple extends readonly [infer First extends string, ...infer Rest extends readonly string[]]
    ? First extends Seen
      ? never
      : Distinct<Rest, Seen | First>
    : unknown;

type CheckedDefinition<
  D extends Definition | PublishedProtocol,
  Extra extends PropertyKey = never,
> = Declaration<D, Extra | keyof Extract<Definition, { readonly kind: D['kind'] }>> & {
  readonly fields: ClosedMap<D['fields']>;
} & (D extends { readonly schema: infer S }
    ? { readonly schema: Declaration<S, keyof FactSchema> }
    : unknown) &
  (D extends { readonly optional: infer O extends readonly string[] }
    ? { readonly optional: readonly Key<D['fields']>[] } & Distinct<O>
    : unknown);

export function defineProtocol<const Id extends Versioned, const D extends OwnerDefinition>(
  id: Id,
  definition: D & CheckedDefinition<NoInfer<D>>,
): D & { readonly id: Id; readonly published: false };
/** A set of facts of types of the plugin's own (`TypeFactsV1`): the protocol of no point. */
export function defineProtocol<const Id extends Versioned, const D extends FactsDefinition>(
  id: Id,
  definition: D &
    Declaration<NoInfer<D>, keyof FactsDefinition> & { readonly fields: ClosedMap<D['fields']> },
): D & { readonly id: Id; readonly published: false };
export function defineProtocol(id: string, definition: object): object {
  return { ...definition, id, published: false };
}

export function definePoint<
  const Owner extends string,
  const Id extends string,
  const P extends OwnerProtocol,
  const A extends OwnerPointOptions<NoInfer<P>>,
>(
  owner: Owner & Literal<NoInfer<Owner>>,
  id: Id & Literal<NoInfer<Id>>,
  protocol: P & ConcreteProtocol<NoInfer<P>>,
  options: A & Declaration<NoInfer<A>, keyof OwnerPointOptions<NoInfer<P>>>,
): A & { readonly owner: Owner; readonly id: Id; readonly protocol: P } {
  return { owner, id, protocol, ...options };
}

type OptionalKeys<P extends Protocol> = P extends { readonly optional: readonly (infer K)[] }
  ? Extract<K, keyof P['fields']>
  : never;
type Context<P extends Protocol> = Omit<Values<P['fields']>, OptionalKeys<P>> &
  Partial<Pick<Values<P['fields']>, OptionalKeys<P>>>;
/** The owner's complete projection of strings, numbers and string lists; only the declared optional keys can be omitted. */
export type PointContext<T extends PointRef> = Context<T['protocol']>;
/** What the owner's sidebar hook (`useOutletContext`) answers: the facts of a sidebar point, which no outlet builder places. */
export type SidebarFacts<T extends PointRef & { readonly placement: 'sidebar' }> = Context<
  T['protocol']
>;

type ConcretePoint<T extends PointRef> = {
  readonly owner: Literal<T['owner']>;
  readonly id: Literal<T['id']>;
  readonly protocol: ConcreteProtocol<T['protocol']>;
};
type OutletBuilder<Base extends PointRef> = <
  const T extends Base,
  const C extends PointContext<NoInfer<T>> & object,
>(
  point: T & CheckedPoint<NoInfer<T>>,
  context: Only<C, keyof PointContext<NoInfer<T>>> &
    (C extends (...args: never[]) => unknown ? never : unknown),
) => { readonly point: T['id']; readonly context: Readonly<C> };

function place<T extends PointRef, C extends object>(
  point: T,
  context: C,
): { readonly point: T['id']; readonly context: Readonly<C> } {
  return { point: point.id, context };
}

export const outlet: OutletBuilder<PointRef<Extract<OwnerProtocol, { readonly kind: 'section' }>>> =
  place;
export const tabOutlet: OutletBuilder<
  PointRef<Extract<OwnerProtocol, { readonly kind: 'view' }>> & { readonly placement: 'detail-tab' }
> = place;
export const menuOutlet: OutletBuilder<
  PointRef<Extract<OwnerProtocol, { readonly kind: 'menu' }>>
> = place;

type NonEmpty<T> = readonly [T, ...T[]];
/** Holds where the page's resource has a link to a resource of this type of the contributor's plugin, or, with `of`, of that plugin's, and where the index the type comes from is not yet listed: what is not known is not absent. A type of `of` that is not shared with the contributor does not hold. */
export type LinkedConditionV2 = {
  readonly linked: string;
  /** The plugin of the page's connection, when the type is one of its, which it lends; omitted for a type of the contributor's own. */
  readonly of?: string;
};
/** The types of one provider that a test is about: an exact type, `<prefix>/*` for every type that begins with the prefix and a slash, or `*`. */
export type SelectorV2 = Selector;
/** One selector, or a list of 1 to 16 of one provider: a test holds where one of them does. */
type Selectors = SelectorV2 | NonEmpty<SelectorV2>;
/** Holds where the connection the point is read in serves a type that matches. What a connection serves may be not known yet, and nothing is drawn on what is not known. */
export type ServesConditionV2 = { readonly serves: Selectors };
/** Holds where the resource the outlet is at is of a type that matches. Only a point that is at a resource has it: the packager refuses it elsewhere. */
export type TypeConditionV2 = { readonly type: Selectors };
/** Holds where the resource the outlet is at has the label, or has it with the value. Only a point that is at a resource has it. */
export type LabelConditionV2 = { readonly label: string; readonly equals?: string };

/** A type, written once. With `owner` it is one of that plugin's, which `linked` and a column's `value` name it by; without, a selector that is only looked for. */
export type TypeRefV2 = SelectorV2 & { readonly owner?: string };
export function types<const S extends TypeRefV2>(ref: S): S {
  return ref;
}
/** A test of the resource an outlet is at. Only the points of the host that the catalogue says name one are at one. */
type ResourceTest<P extends Protocol> = P extends Extract<
  HostPoint,
  { readonly id: NamingPointId }
>['protocol']
  ? TypeConditionV2 | LabelConditionV2
  : never;
/** A type that another plugin lends, or, as text, one of the plugin's own. */
export type NamedTypeV2 = string | (TypeRefV2 & { readonly owner: string });
type TypeSet = TypeRefV2 | NonEmpty<TypeRefV2>;
/** A label of the object: its value, or any value. Never a boolean: a label often holds the text `'true'` or `'false'`. */
export type LabelsV2 = Readonly<Record<string, string | { readonly exists: true }>>;
type Facts<F extends Fields, K extends Key<F>> = {
  readonly [N in K]?: F[N] extends 'list' ? { readonly includes: string } : Scalar<F[N]>;
};
type When<P extends Protocol, F> = {
  /** The connection serves one of them. */
  readonly serves?: TypeSet;
  /** The page's resource is linked to one of this type; where the index of the type is not yet listed it holds too. */
  readonly linked?: NamedTypeV2;
  /** What the point publishes, and the set of facts the offer names: a text or a number it equals, or what a list includes. Only facts the offer requests. */
  readonly facts?: F;
} & ([ResourceTest<P>] extends [never]
  ? { readonly type?: never; readonly labels?: never }
  : { readonly type?: TypeSet; readonly labels?: LabelsV2 });
/**
 * When an offer applies. Every key must hold, and every entry of `labels` and `facts`; only the list of `type` or of `serves` is "any of". `type` and `labels` are of the resource, so only a point of the host that is at one has them.
 */
export type WhenV2<
  P extends Protocol = Protocol,
  K extends Key<P['fields']> = Key<P['fields']>,
> = When<P, Facts<P['fields'], K>>;
/** What a view or a section reads through the links of the page's resource: the types, or with them which relationships and whether weak links count. */
export type LinkedToV2 =
  | NonEmpty<NamedTypeV2>
  | {
      readonly types: NonEmpty<NamedTypeV2>;
      readonly relationships?: NonEmpty<string>;
      readonly includeWeak?: true;
    };
/**
 * What the host asks a person before it runs a command, in words the manifest declares: the question is the host's, drawn before any code of the contributor runs, so a command can neither skip it nor change how it looks. `destructive` draws the confirm command in the danger
 * tone and starts the focus on Cancel. The words are bounded: `title` at most 120 UTF-16 units, `body` 1,024 and `verb` 32, none blank.
 */
export type CommandConfirmV1 = {
  readonly title: string;
  readonly body: string;
  readonly verb: string;
  readonly destructive?: true;
};
/** Names a backend action. The host resolves its target and handles inputs and consent; no contributor code runs. */
export type MenuActionItemV1 = { readonly kind: 'action'; readonly id: string };
type MenuAction =
  | { readonly kind: 'info' }
  | {
      readonly kind: 'openView';
      readonly point: PointRef<ProtocolOf<'view'>>;
      readonly offer: string;
    }
  | { readonly kind: 'command'; readonly confirm?: CommandConfirmV1 }
  | { readonly kind: 'openLinked' }
  | MenuActionItemV1;
// The kinds of action an item may carry are the catalogue's (`actions`) at the point its protocol is published for. The choice is among the points of items alone: before the point is known the compiler reads it as any of those it is chosen among.
type ItemAction<P extends ProtocolOf<'item'>> = Extract<
  MenuAction,
  {
    readonly kind: (typeof PLACEMENTS)[Extract<
      HostPointOf<'item'>,
      { readonly protocol: P }
    >['placement']]['actions'][number];
  }
>;
type CheckedPoint<T extends PointRef> = ConcretePoint<T> &
  Declaration<T, 'id' | 'owner' | 'protocol' | keyof PointOptions<T['protocol']>>;
type CheckedAction<A> = A extends { readonly kind: 'command'; readonly confirm: infer C }
  ? Declaration<A, 'kind' | 'confirm'> & {
      readonly confirm: Declaration<C, keyof CommandConfirmV1>;
    }
  : A extends MenuActionItemV1
    ? Declaration<A, keyof MenuActionItemV1> & { readonly id: Exclude<A['id'], ''> }
    : Declaration<A, 'kind'>;
type RequestTargets = {
  readonly requests: readonly string[];
  readonly targets: readonly unknown[];
};

/** A panel's points: an offer there says how high its body is, may open a view of its own from its heading, and asks for nothing where it says nothing. */
type PanelProtocol = 'host/resource-panel@1' | 'host/connection-panel@1';
/** The height a panel's body keeps: 5, 10 or 15 rows of the window's density. */
export type PanelSizeV1 = (typeof PANELS)['host/resource-panel@1']['sizes'][number];
/** An action a menu or a bar item may carry. What opens a view is `opens`. */
type ActionIn<P extends Protocol> = P extends ProtocolOf<'item'> ? ItemAction<P> : MenuAction;
/** The members an offer may say at a protocol, beside its label, its requests and when it applies. */
type KindOptions<P extends Protocol> =
  P extends ProtocolOf<'cell'>
    ? { readonly value: ColumnSourceV2; readonly width?: ColumnWidthV1; readonly align?: 'end' }
    : P['id'] extends PanelProtocol
      ? { readonly linked?: LinkedToV2; readonly size: PanelSizeV1; readonly opens?: string }
      : // A menu item, and an item of a bar, does one thing: what `action` says, or it opens the view `opens` names.
        P['kind'] extends 'menu' | 'item'
        ? { readonly action?: ActionIn<P>; readonly opens?: string }
        : { readonly linked?: LinkedToV2 };
type OfferOptions<P extends Protocol> = { readonly label: string } & (P extends PublishedProtocol
  ? { readonly order?: number }
  : unknown) &
  KindOptions<P>;
type OwnFacts<P extends Protocol> = {
  /** The facts of the point that the offer is given; nothing where it says nothing. */
  readonly requests?: readonly Key<P['fields']>[];
  /** Left out, the offer stands on every page of its point. A column and a panel must say it. */
  readonly when?: WhenV2<P>;
  readonly facts?: never;
};
// Only a point of the host whose facts say which resource it is at takes a set of facts. What the set adds is not known until the offer names it: `CheckSet` holds the names and what they are tested against.
type SetFacts<P extends Protocol> = P extends PublishedProtocol & {
  readonly fields: { readonly id: unknown };
}
  ? {
      readonly facts: TypeFactsV1;
      readonly requests?: readonly string[];
      readonly when?: When<
        P,
        Readonly<Record<string, string | number | { readonly includes: string }>>
      >;
    }
  : never;
type CheckSet<P extends Protocol, A> = A extends { readonly facts: infer S extends TypeFactsV1 }
  ? {
      readonly facts: Declaration<S, keyof TypeFactsV1>;
      readonly requests?: readonly Key<P['fields'] & S['fields']>[];
      readonly when?: {
        readonly facts?: Facts<P['fields'] & S['fields'], Key<P['fields'] & S['fields']>>;
      };
    }
  : unknown;
type Requested<A> = A extends { readonly requests: infer R extends readonly string[] }
  ? R
  : readonly [];
// A column and a panel of a resource name the types of their pages; a panel of a connection says which connections.
type NeedsWhen<P extends Protocol> =
  P extends ProtocolOf<'cell'>
    ? { readonly when: { readonly type: TypeSet } }
    : P['id'] extends 'host/resource-panel@1'
      ? { readonly when: { readonly type: TypeSet } }
      : P['id'] extends 'host/connection-panel@1'
        ? { readonly when: object }
        : unknown;
type Does<P extends Protocol, A> = P['kind'] extends 'menu'
  ? A extends { readonly action: unknown }
    ? { readonly opens?: never }
    : { readonly opens: string }
  : P['kind'] extends 'item'
    ? A extends { readonly action: unknown }
      ? { readonly opens?: never }
      : unknown
    : unknown;
// Every object an author writes inside an offer is closed, as the offer is: a member that the manifest has no place for would be left out, and the offer would apply more widely than it was written.
type CheckType<T> = T extends readonly unknown[]
  ? { readonly [I in keyof T]: CheckType<T[I]> }
  : T extends object
    ? Declaration<T, 'owner' | 'provider' | 'type'>
    : unknown;
type CheckEach<M, K extends string> = {
  readonly [N in keyof M]: M[N] extends object ? Declaration<M[N], K> : unknown;
};
type CheckWhen<A, W> = Declaration<W, 'type' | 'serves' | 'linked' | 'labels' | 'facts'> & {
  readonly [K in Extract<keyof W, 'type' | 'serves' | 'linked'>]: CheckType<W[K]>;
} & (W extends { readonly labels: infer L }
    ? { readonly labels: CheckEach<L, 'exists'> }
    : unknown) &
  // A fact is tested only where the offer is given it.
  (W extends { readonly facts: infer F }
    ? {
        readonly facts: Declaration<F, Extract<Requested<A>[number], keyof F>> &
          CheckEach<F, 'includes'>;
      }
    : unknown);
type CheckLinked<L> = L extends readonly unknown[]
  ? CheckType<L>
  : Declaration<L, 'types' | 'relationships' | 'includeWeak'> &
      (L extends { readonly types: infer T } ? { readonly types: CheckType<T> } : unknown);
type CheckValue<V> = Declaration<V, 'label' | 'linked'> &
  (V extends { readonly linked: infer L } ? { readonly linked: CheckType<L> } : unknown);
// Links are a resource's: where the point is on none, a sidebar or a panel of a connection, an offer reads none.
type Reads<T extends PointRef, A> = A extends { readonly linked: unknown }
  ? (typeof PLACEMENTS)[T['placement']]['linked'] extends true
    ? unknown
    : { readonly linked: never }
  : unknown;
type CheckOffer<P extends Protocol, A> = Distinct<Requested<A>> &
  NeedsWhen<P> &
  Does<P, A> &
  CheckSet<P, A> &
  (A extends { readonly when: infer W } ? { readonly when: CheckWhen<A, W> } : unknown) &
  (A extends { readonly linked: infer L } ? { readonly linked: CheckLinked<L> } : unknown) &
  (A extends { readonly value: infer V } ? { readonly value: CheckValue<V> } : unknown) &
  (A extends { readonly action: infer Action }
    ? { readonly action: CheckedAction<Action> }
    : unknown);
type Members<P extends Protocol> =
  | 'label'
  | 'requests'
  | 'when'
  | 'facts'
  | (P extends PublishedProtocol ? 'order' : never)
  | keyof KindOptions<P>;
type IsUnion<T, All = T> = T extends unknown ? ([All] extends [T] ? false : true) : never;
// The offer as its author wrote it, with its point and what it asks for. The packager lowers `when`, `linked` and `value` to what the manifest says.
type Offered<T extends PointRef, A> = Omit<A, 'requests'> & {
  readonly requests: Requested<A>;
  readonly protocol: T['protocol'];
  readonly targets: readonly [T];
};

/**
 * An offer: what a plugin adds at a point, the host's (`hostPoints`) or one that a plugin declares. The point gives it its kind, and the kind its options. `when` narrows what it applies to and `order` places it among the others at a point of the host.
 * A view's Body and a section's feature are exported under the offer's id, as is the feature of an item and, with the word `Command` after it, the command an item's action runs. A column is data alone: the host reads its value, and it exports nothing.
 */
export function defineOffer<
  const T extends PointRef,
  const A extends OfferOptions<NoInfer<T>['protocol']> &
    (OwnFacts<NoInfer<T>['protocol']> | SetFacts<NoInfer<T>['protocol']>),
>(
  point: T & CheckedPoint<NoInfer<T>>,
  // One of two points is none: what a union would let through fits neither.
  options: A &
    Declaration<NoInfer<A>, Members<NoInfer<T>['protocol']>> &
    CheckOffer<NoInfer<T>['protocol'], NoInfer<A>> &
    Reads<NoInfer<T>, NoInfer<A>> &
    (false extends IsUnion<T> ? unknown : never),
): Offered<T, A> {
  // Nothing asked for is an empty list, which an author's own takes the place of.
  const offered: Readonly<Record<string, unknown>> = options;
  return {
    protocol: point.protocol,
    targets: [point],
    requests: [],
    ...offered,
  } as unknown as Offered<T, A>;
}

/** The points the host declares of one kind. */
type HostPointOf<K extends Kind> = Extract<HostPoint, { readonly protocol: { readonly kind: K } }>;

/** The points the host declares (`defineOffer(hostPoints.resourceTab, …)`). Generated from the catalogue, so a point added there is here. A plugin declares none of them. */
export const hostPoints = HOST_POINTS satisfies { readonly [name: string]: PointRef };

/** A label of the row's own resource. The host has it: no plugin is asked, the column can be sorted, and a label that may not be told is drawn as not shared. */
export type LabelValueV1 = { readonly label: string; readonly linked?: never };
/** The names of what the row is linked to, of a type of the contributor's own plugin, or, with `of`, of the plugin whose lists the column is on, which lends it: `requires` of `plugin.yaml` asks `get` for it. `kind` is one type, not a pattern. */
export type LinkedValueV1 = {
  readonly linked: { readonly of?: string; readonly kind: string };
  readonly label?: never;
};
export type ColumnValueV1 = LabelValueV1 | LinkedValueV1;
export type ColumnWidthV1 = (typeof CELLS)['host/column@1']['widths'][number];
/** Where a column's value comes from, as an author writes it: a label of the row, or the type whose names it is linked to. */
export type ColumnSourceV2 =
  | { readonly label: string; readonly linked?: never }
  | { readonly linked: NamedTypeV2; readonly label?: never };

type Offer = RequestTargets & { readonly label: string; readonly protocol: Protocol };
type Offers = Readonly<Record<string, Offer>>;
type Plugin = {
  readonly id: string;
  readonly points?: readonly PointRef[];
  readonly offers?: Offers;
  readonly facts?: readonly TypeFactsV1[];
};
type ViewKeys<R extends Offers> = {
  [K in keyof R]: R[K]['protocol']['kind'] extends 'view' ? K : never;
}[keyof R];
// What a panel's heading opens is a view at a point of a plugin, which needs no resource; on the page of a resource it may be a tab the plugin adds to it.
type TabFor<Opener, Opened> = Opener extends { readonly id: 'host/resource-panel@1' }
  ? Opened extends { readonly id: 'host/resource-tab@1' }
    ? true
    : false
  : false;
type OwnViewKeys<R extends Offers, Opener> = {
  [K in keyof R]: TabFor<Opener, R[K]['protocol']> extends true
    ? K
    : R[K]['protocol'] extends PublishedProtocol
      ? never
      : R[K]['protocol']['kind'] extends 'view'
        ? K
        : never;
}[keyof R];
// What an offer opens is another offer of the same descriptor, a view: of a panel, one that needs no resource or its tab of the page's resource. The build checks the destination against the actual bindings.
type PluginOffers<R extends Offers> = ClosedMap<R> & {
  // The editor can mark only the offer here, so the member that it says is missing is the sentence.
  readonly [K in keyof R]: R[K] extends { readonly opens: infer O }
    ? O extends (
        R[K]['protocol'] extends { readonly id: PanelProtocol }
          ? OwnViewKeys<R, R[K]['protocol']>
          : ViewKeys<R>
      )
      ? unknown
      : { readonly opensNamesNoViewOfThisPlugin: O }
    : unknown;
};
type PluginPoints<Id extends string, T extends readonly PointRef[]> = {
  readonly [I in keyof T]: CheckedPoint<T[I]> & { readonly owner: Id };
};
type CheckPlugin<D extends Plugin> = { readonly id: Literal<D['id']> } & (D extends {
  readonly points: infer T extends readonly PointRef[];
}
  ? { readonly points: PluginPoints<D['id'], T> }
  : unknown) &
  (D extends { readonly offers: infer R extends Offers }
    ? { readonly offers: PluginOffers<R> }
    : unknown) &
  // A plugin states facts of its own types alone.
  (D extends { readonly facts: infer F extends readonly TypeFactsV1[] }
    ? { readonly facts: { readonly [I in keyof F]: { readonly id: `${D['id']}/${string}` } } }
    : unknown);

export function definePlugin<const D extends Plugin>(
  descriptor: D & Declaration<NoInfer<D>, keyof Plugin> & CheckPlugin<NoInfer<D>>,
): D {
  return descriptor;
}

/**
 * What the feature of an item offer is: it calls `emit` with its value whenever that changes (`undefined` hides the item) and stops when `signal` aborts. The host runs it only while the item is drawn, and checks what it emits against the `result` of the point in the catalogue.
 */
export type ItemWatchV1<O extends Offer> = (
  input: OfferInput<O>,
  emit: (
    value: (O['protocol'] extends PublishedProtocol ? ResultOf<O['protocol']> : never) | undefined,
  ) => void,
  signal: Signal,
) => void;

/**
 * What the command of an item is: the function a person's press on the item runs, exported under the item's id and the word `Command` (`pulseCommand` for the offer `pulse`). It is the command of a menu offer, with the same context and the same outcome: the host asks the offer's `confirm`
 * first when it declares one, runs it once for the press with the facts the item asked for, and tells the person what came of it as a notice in the plugin's name. It runs for a press and for nothing else.
 */
export type ItemCommandV1<O extends Offer> = (
  input: OfferInput<O>,
  context: CommandContextV1,
) => Promise<CommandResultV1>;

/** The host can grant any subset of the requested fields. A match does not make a prop required. */
export type OfferInput<O extends Offer> = Partial<
  Pick<
    Values<O['protocol']['fields']>,
    Extract<O['requests'][number], keyof O['protocol']['fields']>
  >
> &
  // And those of the set of facts that the offer names.
  (O extends { readonly facts: { readonly fields: infer F extends Fields } }
    ? Partial<Pick<Values<F>, Extract<O['requests'][number], keyof F>>>
    : unknown);
/** Only scalar features and commands return data. Views mount as components; openView and action have no executable export. */
export type OfferResult<O extends Offer> = O extends {
  readonly protocol: { readonly kind: 'section' };
}
  ? Values<FactSchema>
  : O extends {
        readonly protocol: { readonly kind: 'menu' };
        readonly action: { readonly kind: 'info' };
      }
    ? { readonly text: string }
    : O extends {
          readonly protocol: { readonly kind: 'menu' };
          readonly action: { readonly kind: 'command' };
        }
      ? Promise<CommandResultV1>
      : never;

// The platform's `AbortSignal`, wherever the author's project has one (the DOM or the Node types). This file is checked with neither, so it cannot name the type; where the project has none the member is `never`.
/**
 * What the host hands a command besides the facts of the point. It is all a command can do to the window: the owner's page, credentials and connection are not here, and what a command reads of its own plugin it reads through `@omniviewdev/runtime/ui/v2`.
 * `signal` aborts when the host stops the run: its contributor's load ends (it was reloaded or removed, or the window is going), its offer or every offer is turned off, the window's connection to the host is lost, or 60 s pass. Once the run has started, leaving the page it was chosen in,
 * another tab, a closed menu and a change of the facts, even of the fact that gates the command's own offer, do not end it, and what it came to is told wherever the person is by then. `openPage` opens the contributor's OWN page in a new tab that does not
 * take the focus, so that a command which answers some time after it was chosen never takes the person off the page it was chosen in (`connection` is the connection it is read in; at most 8 pages for a run), and throws when the contributor has no such page. `copyText` puts at most 64 KiB on the clipboard, once for a run.
 */
export type CommandContextV1 = {
  readonly signal: Signal;
  readonly openPage: (
    page: string,
    params?: Readonly<Record<string, string>>,
    connection?: string,
  ) => void;
  readonly copyText: (text: string) => Promise<void>;
};
/** How a command ended. The host tells the person: `message` (else "<label> finished.") or `reason`, each at most 512 characters, as a notice in the contributor's name. */
export type CommandResultV1 =
  | { readonly ok: true; readonly message?: string }
  | { readonly ok: false; readonly reason: string };

/** One resource that the page's resource is linked to: of the contributor's plugin, or of a type that the page's plugin lends it. It carries the handle that opens it, and no address. It has no time: the answer says what is linked now, and the links are read from an index that keeps none. */
export type LinkedRowV2 = {
  readonly relationship: string;
  /** Which way the relationship reads: `outgoing` from the page's resource to this one, `incoming` from this one to it. */
  readonly sense: 'outgoing' | 'incoming';
  /** What joined the two, for a link that keys made. A key value the window is never told is left out. */
  readonly via?: {
    readonly kind: string;
    readonly rule: string;
    readonly strength: string;
    readonly value?: string;
  };
  readonly plugin: string;
  readonly type: string;
  /** The name of the connection of a resource of the contributor's own plugin, and empty for one of another plugin's. */
  readonly connectionLabel: string;
  readonly name: string;
  readonly displayName: string;
  readonly handle: string;
};
/** The rows of an offer that declares `linked`: a view's Body is given them as a prop, and a section's feature as its second argument. A `ready` answer that is `partial` is not all there is: `coverage` says what was not read, a type still being listed among it, or `historyOff`: the person records no resource history, or this build has none, so that links that keys make are not followed. `unavailable` says that the host refuses the links to this window. `not-recorded` says that nothing is recorded or listed of the page's resource, or that resource history is off and nothing that is declared links it. */
export type LinkedV2 =
  | { readonly state: 'unavailable' | 'loading' | 'failed' | 'not-recorded' }
  | {
      readonly state: 'ready';
      readonly rows: readonly LinkedRowV2[];
      readonly coverage: GraphCoverage;
      readonly truncated: boolean;
      /** The types of an offer that names `of` which are not shared with the contributor. The rows are of the others. */
      readonly notLent?: readonly string[];
    };
type LinkedMember<O> = O extends { readonly linked: unknown }
  ? { readonly linked: LinkedV2 }
  : unknown;
/** What a mounted Body reads the graph through: `graph` is `ctx.graph` for its plugin, and on the page of a resource `anchor` names that resource as the target of `graph.linked`, which answers the plugin's own resources that a key links to it. */
export type ViewGraphV2 = { readonly graph: GraphHostV1; readonly anchor?: GraphAnchorV1 };
/** Props of a synchronous mounted Body. An offer that declares no `linked` has no linked member. */
export type ViewProps<O extends Offer> = O extends { readonly protocol: { readonly kind: 'view' } }
  ? { readonly input: OfferInput<O> } & ViewGraphV2 & LinkedMember<O>
  : never;
/** Props of a panel's Body: a view's, and how often the person pressed the page's Refresh, for what is read once. */
export type PanelProps<O extends Offer> = ViewProps<O> & { readonly refreshes: number };
