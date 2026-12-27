import type { GraphCoverage } from '../../resource/v2/graph-history.js';
import type { GraphAnchorV1, GraphHostV1, Signal } from '../graphHost.js';
import type { PANELS, CELLS, NamingPointId } from './outlets.gen.js';
import type { Selector } from './typeselect.js';
import { HOST_POINTS, type HostPoint, type Placement, type PLACEMENTS, type PlacementOf, type PublishedProtocol, type ResultOf } from './placements.js';

export type { ItemV1, TopItemV1 } from './placements.js';
export type {
  ScopedSettingReadV1, ScopedSettingsV1, ScopedSetResultV1, SettingsEditorMetadataV2, SettingsEditorPropsV2, SettingsEditorV2, SettingsPagePropsV1, SettingsPageV1, SettingsFocusTarget, SettingsViewComponent,
} from './settingsViews.js';

/** Pure authoring data. These builders do not register, discover or authorize anything. */
type Fields = Readonly<Record<string, 'number' | 'string' | 'list'>>;
type Key<F extends Fields> = Extract<keyof F, string>;
type Scalar<Tag> = Tag extends 'number' ? number : Tag extends 'string' ? string : Tag extends 'list' ? readonly string[] : never;
type Values<F extends Fields> = { readonly [K in keyof F]: Scalar<F[K]> };
type FactSchema = { readonly label: 'string'; readonly value: 'string' };
type Versioned = `${string}/${string}@${number}`;

/**
 * What a view or a section reads through the links of the page's resource. `kinds` are types of the contributor's own plugin, or, with `of`, types of the plugin of the page's connection, which lends them: the contributor's manifest requires them (`get`) and that plugin exports
 * them. A type of another plugin than `of` or the contributor's matches nothing, and one of the host is refused when the plugin loads. `relationships` keeps the links of those
 * relationships alone. `includeWeak` asks for the links of weak keys too, which the host reads only while the person's setting allows them. The links are those that keys make; for types of the page's plugin (`of`, or your own on your own plugin's page) also the relationships that it declares between them and that name their target. A selector match is none.
 */
export type OfferLinkedV2 = { readonly of?: string; readonly kinds: readonly [string, ...string[]]; readonly relationships?: readonly [string, ...string[]]; readonly includeWeak?: true };

// What an owner defines for the points it declares. A protocol of kind `item` is the host's alone: it is published (`PUBLISHED_PROTOCOLS`), and an owner has no `defineProtocol` of that kind.
type OwnerDefinition =
  | { readonly kind: 'section'; readonly fields: Fields; readonly optional?: readonly string[]; readonly schema: FactSchema }
  | { readonly kind: 'menu'; readonly fields: Fields; readonly optional?: readonly string[] }
  | { readonly kind: 'view'; readonly fields: Fields; readonly optional?: readonly string[] };
type Definition = OwnerDefinition | { readonly kind: 'item' | 'cell'; readonly fields: Fields; readonly optional?: readonly string[] };
/** What a plugin states of types of its own: the types, and the facts of them that others may test and read. A name is a fact that the plugin's catalog declares for those types. */
type FactsDefinition = { readonly kind: 'facts'; readonly types: Selectors; readonly fields: Fields };
/**
 * A set of facts of types, made by `defineProtocol` and published by its plugin (`definePlugin({ facts })`). An offer at a point of the host that is at a resource names one (`facts: rowFacts`): it applies to the set's types of that
 * plugin, and may request and test the set's fields. The host reads them from what it holds of the object, so they are the same on a page and in a row. Within a major of its id a set may gain fields and types; none is removed and none changes its kind.
 */
export type TypeFactsV1 = FactsDefinition & { readonly id: string; readonly published: false };

/** A protocol the host publishes (the catalogue is its definition), or the complete definition of a private protocol. Preserve literals in named point exports. */
export type Protocol = PublishedProtocol | (OwnerDefinition & { readonly id: string; readonly published: false });
/** A protocol a plugin defines: what the host publishes is a point of its own, and no plugin declares a point with it. */
type OwnerProtocol = Extract<Protocol, { readonly published: false }>;
type Kind = Protocol['kind'];
type ProtocolOf<K extends Kind> = Extract<Protocol, { readonly kind: K }>;
// Where each kind of protocol can be placed is the catalogue's (`placements.v2.json`), not a list of this file's.
type Placements = { [K in Kind]: { readonly placement: PlacementOf<K> } };
/** Where a point of a plugin can be: the placement of a point the host declares is the host's alone. */
type OwnerPointOptions<P extends Protocol> = { readonly label: string; readonly placement: Exclude<PlacementOf<P['kind']>, HostPoint['placement']> };
type PointOptions<P extends Protocol> = { readonly label: string } & Placements[P['kind']];

/** A reference, not a handle. Annotations of this broad type erase a point's public contract. */
export type PointRef<P extends Protocol = Protocol> = P extends Protocol
  ? { readonly owner: string; readonly id: string; readonly protocol: P } & PointOptions<P>
  : never;

type Only<A, K extends PropertyKey> = A & Record<Exclude<keyof A, K>, never>;
// Unlike optional owner input, descriptor members must be definitely present or definitely absent.
type Declaration<A, K extends PropertyKey> = Only<Required<A>, K>;
type ClosedMap<M> = string extends keyof M ? never
  : Exclude<keyof M, string> extends never ? Required<M> : never;
type Literal<S extends string> = string extends S ? never : S;
type ConcreteProtocol<P extends Protocol> = { readonly id: Literal<P['id']> } & CheckedDefinition<P, 'id' | 'published'>
  & (P extends PublishedProtocol ? { readonly fields: Declaration<P['fields'], keyof P['fields']> } : unknown);
type Distinct<Tuple extends readonly string[], Seen extends string = never> = number extends Tuple['length'] ? never
  : Tuple extends readonly [infer First extends string, ...infer Rest extends readonly string[]]
    ? First extends Seen ? never : Distinct<Rest, Seen | First>
    : unknown;

type CheckedDefinition<D extends Definition | PublishedProtocol, Extra extends PropertyKey = never> = Declaration<D, Extra | keyof Extract<Definition, { readonly kind: D['kind'] }>>
  & { readonly fields: ClosedMap<D['fields']> }
  & (D extends { readonly schema: infer S } ? { readonly schema: Declaration<S, keyof FactSchema> } : unknown)
  & (D extends { readonly optional: infer O extends readonly string[] }
    ? { readonly optional: readonly Key<D['fields']>[] } & Distinct<O> : unknown);

export function defineProtocol<const Id extends Versioned, const D extends OwnerDefinition>(
  id: Id, definition: D & CheckedDefinition<NoInfer<D>>,
): D & { readonly id: Id; readonly published: false };
/** A set of facts of types of the plugin's own (`TypeFactsV1`): the protocol of no point. */
export function defineProtocol<const Id extends Versioned, const D extends FactsDefinition>(
  id: Id, definition: D & Declaration<NoInfer<D>, keyof FactsDefinition> & { readonly fields: ClosedMap<D['fields']> },
): D & { readonly id: Id; readonly published: false };
export function defineProtocol(id: string, definition: object): object {
  return { ...definition, id, published: false };
}

export function definePoint<
  const Owner extends string, const Id extends string, const P extends OwnerProtocol, const A extends OwnerPointOptions<NoInfer<P>>,
>(
  owner: Owner & Literal<NoInfer<Owner>>, id: Id & Literal<NoInfer<Id>>, protocol: P & ConcreteProtocol<NoInfer<P>>,
  options: A & Declaration<NoInfer<A>, keyof OwnerPointOptions<NoInfer<P>>>,
): A & { readonly owner: Owner; readonly id: Id; readonly protocol: P } {
  return { owner, id, protocol, ...options };
}

type OptionalKeys<P extends Protocol> = P extends { readonly optional: readonly (infer K)[] } ? Extract<K, keyof P['fields']> : never;
type Context<P extends Protocol> = Omit<Values<P['fields']>, OptionalKeys<P>> & Partial<Pick<Values<P['fields']>, OptionalKeys<P>>>;
/** The owner's complete projection of strings, numbers and string lists; only the declared optional keys can be omitted. */
export type PointContext<T extends PointRef> = Context<T['protocol']>;
/** What the owner's sidebar hook (`useOutletContext`) answers: the facts of a sidebar point, which no outlet builder places. */
export type SidebarFacts<T extends PointRef & { readonly placement: 'sidebar' }> = Context<T['protocol']>;

type ConcretePoint<T extends PointRef> = {
  readonly owner: Literal<T['owner']>;
  readonly id: Literal<T['id']>;
  readonly protocol: ConcreteProtocol<T['protocol']>;
};
type OutletBuilder<Base extends PointRef> = <const T extends Base, const C extends PointContext<NoInfer<T>> & object>(
  point: T & CheckedPoint<NoInfer<T>>,
  context: Only<C, keyof PointContext<NoInfer<T>>> & (C extends (...args: never[]) => unknown ? never : unknown),
) => { readonly point: T['id']; readonly context: Readonly<C> };

function place<T extends PointRef, C extends object>(point: T, context: C): { readonly point: T['id']; readonly context: Readonly<C> } {
  return { point: point.id, context };
}

export const outlet: OutletBuilder<PointRef<Extract<OwnerProtocol, { readonly kind: 'section' }>>> = place;
export const tabOutlet: OutletBuilder<PointRef<Extract<OwnerProtocol, { readonly kind: 'view' }>> & { readonly placement: 'detail-tab' }> = place;
export const menuOutlet: OutletBuilder<PointRef<Extract<OwnerProtocol, { readonly kind: 'menu' }>>> = place;

type NonEmpty<T> = readonly [T, ...T[]];
type OneToFour<T> = readonly [T] | readonly [T, T] | readonly [T, T, T] | readonly [T, T, T, T];
type Match<F extends Fields, Requested extends Key<F>> = {
  [N in Requested]: F[N] extends 'list' ? { readonly field: N; readonly includes: string } : { readonly field: N; readonly equals: Scalar<F[N]> }
}[Requested] | LinkedConditionV2 | ServesConditionV2;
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

/** A selector, written once and used in more than one test: `types({ provider: 'acme', type: 'widgets:acme.io/*' })`. */
export function types<const S extends SelectorV2>(selector: S): S {
  return selector;
}
/** A test of the resource an outlet is at. Only the points of the host that the catalogue says name one are at one. */
type ResourceTest<P extends Protocol> = P extends Extract<HostPoint, { readonly id: NamingPointId }>['protocol'] ? TypeConditionV2 | LabelConditionV2 : never;
type Target<P extends Protocol, K extends Key<P['fields']>> = PointRef<P> | {
  readonly point: PointRef<P>;
  readonly when: OneToFour<Match<P['fields'], K> | ResourceTest<P>>;
};
/**
 * What the host asks a person before it runs a command, in words the manifest declares: the question is the host's, drawn before any code of the contributor runs, so a command can neither skip it nor change how it looks. `destructive` draws the confirm command in the danger
 * tone and starts the focus on Cancel. The words are bounded: `title` at most 120 UTF-16 units, `body` 1,024 and `verb` 32, none blank.
 */
export type CommandConfirmV1 = { readonly title: string; readonly body: string; readonly verb: string; readonly destructive?: true };
/**
 * A fact of the object a menu is on that can fill a parameter of an action: its `id` in its address, the `key` the host has for that address, its `incarnation`, or the value of one dimension of its scope
 * (`scope.<dimension>`).
 */
export type FilledFactV1 = 'id' | 'key' | 'incarnation' | `scope.${string}`;
/**
 * Names a backend action. The host resolves its target and handles inputs and consent; no contributor code runs.
 *
 * `fill` is for an action on a connection that the page's plugin lends (`connectionOwner`): by the name of a text parameter, the fact of the menu's object that the host puts there. The form does not ask for it, and the
 * host's question says the value was taken from the object. The item is offered only where the menu is on an object that has every fact named. An older host leaves an item with `fill` out.
 */
export type MenuActionItemV1 = { readonly kind: 'action'; readonly id: string; readonly fill?: Readonly<Record<string, FilledFactV1>> };
type MenuAction = { readonly kind: 'info' } | { readonly kind: 'openView'; readonly point: PointRef<ProtocolOf<'view'>>; readonly offer: string }
  | { readonly kind: 'command'; readonly confirm?: CommandConfirmV1 }
  | { readonly kind: 'openLinked' }
  | MenuActionItemV1;
// The kinds of action an item may carry are the catalogue's (`actions`) at the point its protocol is published for. The choice is among the points of items alone: before the point is known the compiler reads it as any of those it is chosen among.
type ItemAction<P extends ProtocolOf<'item'>> = Extract<MenuAction, { readonly kind: (typeof PLACEMENTS)[Extract<HostPointOf<'item'>, { readonly protocol: P }>['placement']]['actions'][number] }>;
type Options<P extends Protocol> = {
  readonly label: string;
  readonly requests: readonly Key<P['fields']>[];
  readonly targets: NonEmpty<Target<P, Key<P['fields']>>>;
} & (P extends ProtocolOf<'menu'> ? { readonly action: MenuAction }
  : P extends ProtocolOf<'view'> | ProtocolOf<'section'> ? { readonly linked?: OfferLinkedV2 }
  : P extends ProtocolOf<'item'> ? { readonly order?: number; readonly action?: ItemAction<P> }
  // A column says where its value comes from: the host reads it.
  : P extends ProtocolOf<'cell'> ? { readonly value: ColumnValueV1; readonly width?: ColumnWidthV1; readonly align?: 'end' }
  : unknown)
  // What is offered to a point of the host has a place among the offers there.
  & (P extends PublishedProtocol ? { readonly order?: number } : unknown)
  & (P['id'] extends PanelProtocol ? PanelOptions : unknown);

type CheckedPoint<T extends PointRef> = ConcretePoint<T>
  & Declaration<T, 'id' | 'owner' | 'protocol' | keyof PointOptions<T['protocol']>>;
type Condition<C> = C extends { readonly linked: unknown } ? Declaration<C, 'linked' | 'of'>
  : C extends { readonly type: unknown } ? Declaration<C, 'type'>
  : C extends { readonly serves: unknown } ? Declaration<C, 'serves'>
  : C extends { readonly label: unknown } ? Declaration<C, 'label' | 'equals'>
  : C extends { readonly includes: unknown } ? Declaration<C, 'field' | 'includes'> : Declaration<C, 'field' | 'equals'>;
type Conditions<W extends readonly unknown[]> = { readonly [I in keyof W]: Condition<W[I]> };
type MatchFields<W extends readonly unknown[]> = {
  [I in keyof W]: W[I] extends { readonly field: infer K extends string } ? K : W[I] extends { readonly linked: infer K extends string; readonly of: infer O extends string } ? `lent:${O}/${K}`
    : W[I] extends { readonly linked: infer K extends string } ? `linked:${K}`
    : W[I] extends { readonly label: infer K extends string } ? `label:${K}` : W[I] extends { readonly type: unknown } ? ':type' : W[I] extends { readonly serves: unknown } ? ':serves' : never
};
type BoundPoint<P extends Protocol, T extends PointRef> = P extends T['protocol'] ? CheckedPoint<T> : never;
type CheckedTarget<P extends Protocol, T> = T extends { readonly point: infer Ref extends PointRef; readonly when: infer W extends readonly unknown[] }
  ? Declaration<T, 'point' | 'when'> & { readonly point: BoundPoint<P, Ref>; readonly when: Conditions<W> } & Distinct<MatchFields<W>>
  : T extends PointRef ? BoundPoint<P, T> : never;
type CheckedAction<A> = A extends { readonly kind: 'openView'; readonly point: infer Ref extends PointRef }
  ? Declaration<A, 'kind' | 'offer' | 'point'> & { readonly point: CheckedPoint<Ref> }
  : A extends { readonly kind: 'command'; readonly confirm: infer C }
    ? Declaration<A, 'kind' | 'confirm'> & { readonly confirm: Declaration<C, keyof CommandConfirmV1> }
    : A extends MenuActionItemV1
      ? Declaration<A, keyof MenuActionItemV1> & { readonly id: Exclude<A['id'], ''> }
      : Declaration<A, 'kind'>;
type RequestTargets = { readonly requests: readonly string[]; readonly targets: readonly unknown[] };
type CheckedTargets<P extends Protocol, K extends Key<P['fields']>, Targets extends readonly unknown[]> = {
  readonly [I in keyof Targets]: Target<P, K> & CheckedTarget<P, Targets[I]>
};
// Whether an offer at a placement reads links is the catalogue's (`linked` in `placements.v2.json`), not a list of this file's.
type LinkFree = { [P in Placement]: (typeof PLACEMENTS)[P]['linked'] extends true ? never : P }[Placement];
type PlacementsOf<T> = T extends { readonly point: infer R extends PointRef } ? R['placement'] : T extends PointRef ? T['placement'] : never;
type CheckLinked<A> = A extends { readonly linked: infer L; readonly targets: readonly (infer T)[] }
  ? [Extract<PlacementsOf<T>, LinkFree>] extends [never] ? { readonly linked: Declaration<L, keyof OfferLinkedV2> } : never
  : unknown;
// Infer the offer first. Its predicates can use its requested keys, never add to them through inference.
type CheckOptions<P extends Protocol, A extends RequestTargets> = Distinct<A['requests']> & {
  readonly targets: CheckedTargets<P, Extract<A['requests'][number], Key<P['fields']>>, A['targets']>;
} & (A extends { readonly action: infer Action } ? { readonly action: CheckedAction<Action> } : unknown) & CheckLinked<A>;
type OfferBuilder<Base extends Protocol> = <const P extends Base, const A extends Options<NoInfer<P>>>(
  protocol: P & ConcreteProtocol<NoInfer<P>>,
  options: A & Declaration<NoInfer<A>, keyof Options<NoInfer<P>>> & CheckOptions<NoInfer<P>, NoInfer<A>>,
) => A & { readonly protocol: P };

/** The points the host declares of one kind. */
type HostPointOf<K extends Kind> = Extract<HostPoint, { readonly protocol: { readonly kind: K } }>;
/** A panel's points: an offer there says how high its body is, may open a view of its own from its heading, and asks for nothing where it says nothing. */
type PanelProtocol = 'host/resource-panel@1' | 'host/connection-panel@1';
/** The height a panel's body keeps: 5, 10 or 15 rows of the window's density. */
export type PanelSizeV1 = (typeof PANELS)['host/resource-panel@1']['sizes'][number];
type PanelOptions = { readonly linked?: OfferLinkedV2; readonly size: PanelSizeV1; readonly opens?: string };
type HostOptions<P extends PublishedProtocol> = {
  readonly label: string;
  /** A point of the host is at a resource and in a connection, so a condition here may test the type and the labels besides. */
  readonly when?: OneToFour<Match<P['fields'], Key<P['fields']>> | ResourceTest<P>>;
  /** A whole number of the range the catalogue gives (`OFFER_ORDER`: 0 to 100, and 50 where there is none): the place among the offers at the point, before the person's own order. */
  readonly order?: number;
} & (P['id'] extends PanelProtocol ? { readonly requests?: readonly Key<P['fields']>[] } : { readonly requests: readonly Key<P['fields']>[] })
  // A panel of a resource names the types of its pages, first, as a column names those of its lists.
  & (P['id'] extends 'host/resource-panel@1' ? { readonly when: readonly [TypeConditionV2, ...(Match<P['fields'], Key<P['fields']>> | ResourceTest<P>)[]] } : unknown)
  // A panel of a connection says which connections: it is never on the Overview of every one.
  & (P['id'] extends 'host/connection-panel@1' ? { readonly when: OneToFour<Match<P['fields'], Key<P['fields']>> | ResourceTest<P>> } : unknown)
  & (P['kind'] extends 'menu' ? { readonly action: MenuAction } : P['id'] extends PanelProtocol ? PanelOptions : { readonly linked?: OfferLinkedV2 });
// Infer the offer first. Its conditions can use its requested keys, never add to them through inference.
type Requested<A> = A extends { readonly requests: infer R extends readonly string[] } ? R : readonly [];
type CheckHost<P extends PublishedProtocol, A extends { readonly requests?: readonly string[] }> = Distinct<Requested<A>>
  & (A extends { readonly when: infer W extends readonly unknown[] }
    ? { readonly when: Conditions<W> & OneToFour<Match<P['fields'], Extract<Requested<A>[number], Key<P['fields']>>> | ResourceTest<P>> } & Distinct<MatchFields<W>>
    : unknown)
  & (A extends { readonly action: infer Action } ? { readonly action: CheckedAction<Action> } : unknown);
type HostOffer<T extends HostPoint, A> = Omit<A, 'when' | 'requests'> & {
  readonly requests: Requested<A>;
  readonly protocol: T['protocol'];
  readonly targets: readonly [A extends { readonly when: infer W } ? { readonly point: T; readonly when: W } : T];
};
type HostBuilder<K extends Kind> = <const T extends HostPointOf<K>, const A extends HostOptions<NoInfer<T>['protocol']>>(
  point: T,
  options: A & Declaration<NoInfer<A>, keyof HostOptions<NoInfer<T>['protocol']>> & CheckHost<NoInfer<T>['protocol'], NoInfer<A>>,
) => HostOffer<T, A>;
// An offer that names a set of facts has the fields of its point and of the set, and is at a point whose facts say which resource it is at: a form of its own, so that the others are held as they were.
type ResourcePointOf<K extends Kind> = Extract<HostPointOf<K>, { readonly protocol: { readonly fields: { readonly id: unknown } } }>;
/** A test of a field before the set of facts is known. */
type AnyFieldTest = { readonly field: string } & ({ readonly equals: string | number } | { readonly includes: string }) | LinkedConditionV2 | ServesConditionV2;
type FactOptions<P extends PublishedProtocol> = {
  readonly label: string;
  readonly facts: TypeFactsV1;
  readonly when?: OneToFour<AnyFieldTest | ResourceTest<P>>;
  readonly order?: number;
} & (P['id'] extends PanelProtocol ? { readonly requests?: readonly string[] } : { readonly requests: readonly string[] })
  & (P['id'] extends 'host/resource-panel@1' ? { readonly when: readonly [TypeConditionV2, ...(AnyFieldTest | ResourceTest<P>)[]] } : unknown)
  & (P['kind'] extends 'menu' ? { readonly action: MenuAction } : P['id'] extends PanelProtocol ? PanelOptions : { readonly linked?: OfferLinkedV2 });
/** The fields of the set of facts that an offer names. */
type FactFields<O> = O extends { readonly facts: { readonly fields: infer F extends Fields } } ? F : Record<never, never>;
type CheckFacts<P extends PublishedProtocol, A extends { readonly requests?: readonly string[] }, F extends Fields = P['fields'] & FactFields<A>> = Distinct<Requested<A>>
  & { readonly requests?: readonly Key<F>[] }
  & (A extends { readonly when: infer W extends readonly unknown[] }
    ? { readonly when: Conditions<W> & OneToFour<Match<F, Extract<Requested<A>[number], Key<F>>> | ResourceTest<P>> } & Distinct<MatchFields<W>>
    : unknown)
  & (A extends { readonly action: infer Action } ? { readonly action: CheckedAction<Action> } : unknown)
  & (A extends { readonly facts: infer S } ? { readonly facts: Declaration<S, keyof TypeFactsV1> } : unknown);
type FactBuilder<K extends Kind> = <const T extends ResourcePointOf<K>, const A extends FactOptions<NoInfer<T>['protocol']>>(
  point: T,
  options: A & Declaration<NoInfer<A>, keyof FactOptions<NoInfer<T>['protocol']>> & CheckFacts<NoInfer<T>['protocol'], NoInfer<A>>,
) => HostOffer<T, A>;
/** A builder of the offers of one kind: at a point the host declares, which it is given, also with a set of facts of the resource's type, or to a protocol of a plugin and the points it names. */
type KindBuilder<K extends OwnerDefinition['kind']> = HostBuilder<K> & FactBuilder<K> & OfferBuilder<Extract<OwnerProtocol, { readonly kind: K }>>;

// A point of the host gives its offer the protocol and the one binding, so there is nothing to name twice.
function atHost(point: HostPoint, { when, ...rest }: Readonly<Record<string, unknown>>): object {
  return { protocol: point.protocol, targets: [when === undefined ? point : { point, when }], requests: [], ...rest };
}

function offer(to: Protocol | HostPoint, options: Readonly<Record<string, unknown>>): object {
  return 'owner' in to ? atHost(to, options) : { protocol: to, ...options };
}

/**
 * An offer of a card, a view or a menu item. At a point the host declares (`defineViewOffer(hostPoints.resourceTab, …)`) `when` narrows what the offer applies to, as a target's does, and `order` places it among the others;
 * to a protocol of a plugin it names its `targets`. A view's Body and a section's feature are exported under the offer's id.
 */
export const defineOffer = offer as unknown as KindBuilder<'section'>;
export const defineViewOffer = offer as unknown as KindBuilder<'view'>;
export const defineMenuOffer = offer as unknown as KindBuilder<'menu'>;

/** The points the host declares (`defineItemOffer(hostPoints.statusBar, …)`, `defineViewOffer(hostPoints.resourceTab, …)`). Generated from the catalogue, so a point added there is here. A plugin declares none of them. */
export const hostPoints = HOST_POINTS satisfies { readonly [name: string]: PointRef };

type ItemOptions<P extends ProtocolOf<'item'>> = {
  readonly label: string;
  readonly requests: readonly Key<P['fields']>[];
  /** A point of the host is at a resource and in a connection, so a condition here may test the type and the labels besides. */
  readonly when?: OneToFour<Match<P['fields'], Key<P['fields']>> | ResourceTest<P>>;
  /** A whole number of the range the catalogue gives (`OFFER_ORDER`: 0 to 100, and 50 where there is none): the place among the offers at the point, before the person's own order. */
  readonly order?: number;
  readonly action?: ItemAction<P>;
};
// Infer the offer first. Its conditions can use its requested keys, never add to them through inference.
type CheckItem<P extends ProtocolOf<'item'>, A extends { readonly requests: readonly string[] }> = Distinct<A['requests']>
  & (A extends { readonly when: infer W extends readonly unknown[] }
    ? { readonly when: Conditions<W> & OneToFour<Match<P['fields'], Extract<A['requests'][number], Key<P['fields']>>> | ResourceTest<P>> } & Distinct<MatchFields<W>>
    : unknown)
  & (A extends { readonly action: infer Action } ? { readonly action: CheckedAction<Action> } : unknown);
type ItemOffer<T extends HostPoint, A> = Omit<A, 'when'> & {
  readonly protocol: T['protocol'];
  readonly targets: readonly [A extends { readonly when: infer W } ? { readonly point: T; readonly when: W } : T];
};

/**
 * An offer of an item at a point the host declares. The point gives it its protocol and its one binding, so there is nothing to name twice; `when` narrows what the offer applies to, as a target's does.
 * Its feature is exported under its id and is an `ItemWatchV1`. An item whose action is a `command` exports the command too, under `<id>Command`, as an `ItemCommandV1`. An item whose action is `openView` names a view offer of its own plugin, bound to the sidebar point it names, and
 * the window opens it in the sidebar it has mounted, for the connection of the tab on screen, when the item is pressed; where it has none the item is a mark. It exports nothing for the view.
 */
export function defineItemOffer<const T extends HostPointOf<'item'>, const A extends ItemOptions<NoInfer<T>['protocol']>>(
  point: T,
  options: A & Declaration<NoInfer<A>, keyof ItemOptions<NoInfer<T>['protocol']>> & CheckItem<NoInfer<T>['protocol'], NoInfer<A>>,
): ItemOffer<T, A> {
  return atHost(point, options) as ItemOffer<T, A>;
}

/** A label of the row's own resource. The host has it: no plugin is asked, the column can be sorted, and a label that may not be told is drawn as not shared. */
export type LabelValueV1 = { readonly label: string; readonly linked?: never };
/** The names of what the row is linked to, of a type of the contributor's own plugin, or, with `of`, of the plugin whose lists the column is on, which lends it: `requires` of `plugin.yaml` asks `get` for it. `kind` is one type, not a pattern. */
export type LinkedValueV1 = { readonly linked: { readonly of?: string; readonly kind: string }; readonly label?: never };
export type ColumnValueV1 = LabelValueV1 | LinkedValueV1;
export type ColumnWidthV1 = (typeof CELLS)['host/column@1']['widths'][number];
type CellTest = ServesConditionV2 | LabelConditionV2;
/** The condition of a column: the types of the lists it is in, first, and up to three tests more, of a label of the row or of what the connection serves. */
export type CellWhenV1 =
  | readonly [TypeConditionV2] | readonly [TypeConditionV2, CellTest] | readonly [TypeConditionV2, CellTest, CellTest] | readonly [TypeConditionV2, CellTest, CellTest, CellTest];
/** A column a plugin adds to the lists of types it need not own. It is off until a person ticks it. */
export type ColumnOfferV1 = {
  /** The header, 1 to 24 UTF-16 units, with no control or format character. */
  readonly label: string;
  readonly value: ColumnValueV1;
  readonly when: CellWhenV1;
  /** 88, 144 or 200 px; `normal` where there is none. A value never changes it. */
  readonly width?: ColumnWidthV1;
  readonly align?: 'end';
  /** 0 to 100: the place among the columns of the plugin in the chooser. */
  readonly order?: number;
};

type CellPoint = HostPointOf<'cell'>;
type CellOffer<T extends CellPoint, A> = Omit<A, 'when'> & {
  readonly protocol: T['protocol'];
  readonly requests: readonly [];
  readonly targets: readonly [{ readonly point: T; readonly when: A extends { readonly when: infer W } ? W : never }];
};

/**
 * An offer of a column (`defineCellOffer(hostPoints.listColumn, …)`). It is data alone: it names where the value comes from, a label of the row or what the row is linked to, and the host reads it, so it exports nothing and no code of the plugin runs in the window for it.
 * A value that only the plugin's own backend could work out is not offered here. The offer's id is what a person's saved columns keep: an offer under another id is another column.
 */
export function defineCellOffer<const T extends CellPoint, const A extends ColumnOfferV1>(
  point: T,
  options: A & Declaration<NoInfer<A>, keyof ColumnOfferV1>,
): CellOffer<T, A> {
  return atHost(point, { ...options, requests: [] }) as CellOffer<T, A>;
}

type Offer = RequestTargets & { readonly label: string; readonly protocol: Protocol };
type Offers = Readonly<Record<string, Offer>>;
type Plugin = { readonly id: string; readonly points?: readonly PointRef[]; readonly offers?: Offers; readonly facts?: readonly TypeFactsV1[] };
type ViewKeys<R extends Offers> = { [K in keyof R]: R[K]['protocol']['kind'] extends 'view' ? K : never }[keyof R];
// What a panel's heading opens is a view at a point of a plugin, which needs no resource; on the page of a resource it may be a tab the plugin adds to it.
type TabFor<Opener, Opened> = Opener extends { readonly id: 'host/resource-panel@1' } ? Opened extends { readonly id: 'host/resource-tab@1' } ? true : false : false;
type OwnViewKeys<R extends Offers, Opener> = {
  [K in keyof R]: TabFor<Opener, R[K]['protocol']> extends true ? K : R[K]['protocol'] extends PublishedProtocol ? never : R[K]['protocol']['kind'] extends 'view' ? K : never
}[keyof R];
// openView is local to this descriptor. The build checks the destination point and owner against the actual bindings.
type PluginOffers<R extends Offers> = ClosedMap<R> & {
  // An offer that names a set of facts has its fields besides its protocol's: the builder that made it held it to both.
  readonly [K in keyof R]: (R[K] extends { readonly facts: TypeFactsV1 } ? unknown
    : Declaration<R[K], 'protocol' | keyof Options<R[K]['protocol']>> & Options<R[K]['protocol']> & CheckOptions<R[K]['protocol'], R[K]>)
    & (R[K] extends { readonly action: { readonly kind: 'openView' } } ? { readonly action: { readonly offer: ViewKeys<R> } } : unknown)
    & (R[K] extends { readonly opens: string } ? { readonly opens: OwnViewKeys<R, R[K]['protocol']> } : unknown)
};
type PluginPoints<Id extends string, T extends readonly PointRef[]> = { readonly [I in keyof T]: CheckedPoint<T[I]> & { readonly owner: Id } };
type CheckPlugin<D extends Plugin> = { readonly id: Literal<D['id']> }
  & (D extends { readonly points: infer T extends readonly PointRef[] } ? { readonly points: PluginPoints<D['id'], T> } : unknown)
  & (D extends { readonly offers: infer R extends Offers } ? { readonly offers: PluginOffers<R> } : unknown)
  // A plugin states facts of its own types alone.
  & (D extends { readonly facts: infer F extends readonly TypeFactsV1[] } ? { readonly facts: { readonly [I in keyof F]: { readonly id: `${D['id']}/${string}` } } } : unknown);

export function definePlugin<const D extends Plugin>(descriptor: D & Declaration<NoInfer<D>, keyof Plugin> & CheckPlugin<NoInfer<D>>): D {
  return descriptor;
}

/**
 * What the feature of an item offer is: it calls `emit` with its value whenever that changes (`undefined` hides the item) and stops when `signal` aborts. The host runs it only while the item is drawn, and checks what it emits against the `result` of the point in the catalogue.
 */
export type ItemWatchV1<O extends Offer> = (
  input: OfferInput<O>, emit: (value: (O['protocol'] extends PublishedProtocol ? ResultOf<O['protocol']> : never) | undefined) => void, signal: Signal,
) => void;

/**
 * What the command of an item is: the function a person's press on the item runs, exported under the item's id and the word `Command` (`pulseCommand` for the offer `pulse`). It is the command of a menu offer, with the same context and the same outcome: the host asks the offer's `confirm`
 * first when it declares one, runs it once for the press with the facts the item asked for, and tells the person what came of it as a notice in the plugin's name. It runs for a press and for nothing else.
 */
export type ItemCommandV1<O extends Offer> = (input: OfferInput<O>, context: CommandContextV1) => Promise<CommandResultV1>;

/** The host can grant any subset of the requested fields. A match does not make a prop required. */
export type OfferInput<O extends Offer> = Partial<Pick<Values<O['protocol']['fields']>, Extract<O['requests'][number], keyof O['protocol']['fields']>>>
  // And those of the set of facts that the offer names.
  & (O extends { readonly facts: { readonly fields: infer F extends Fields } } ? Partial<Pick<Values<F>, Extract<O['requests'][number], keyof F>>> : unknown);
/** Only scalar features and commands return data. Views mount as components; openView and action have no executable export. */
export type OfferResult<O extends Offer> = O extends { readonly protocol: { readonly kind: 'section' } } ? Values<FactSchema>
  : O extends { readonly protocol: { readonly kind: 'menu' }; readonly action: { readonly kind: 'info' } } ? { readonly text: string }
  : O extends { readonly protocol: { readonly kind: 'menu' }; readonly action: { readonly kind: 'command' } } ? Promise<CommandResultV1>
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
  readonly openPage: (page: string, params?: Readonly<Record<string, string>>, connection?: string) => void;
  readonly copyText: (text: string) => Promise<void>;
};
/** How a command ended. The host tells the person: `message` (else "<label> finished.") or `reason`, each at most 512 characters, as a notice in the contributor's name. */
export type CommandResultV1 = { readonly ok: true; readonly message?: string } | { readonly ok: false; readonly reason: string };

/** One resource that the page's resource is linked to: of the contributor's plugin, or of a type that the page's plugin lends it. It carries the handle that opens it, and no address. It has no time: the answer says what is linked now, and the links are read from an index that keeps none. */
export type LinkedRowV2 = {
  readonly relationship: string;
  /** Which way the relationship reads: `outgoing` from the page's resource to this one, `incoming` from this one to it. */
  readonly sense: 'outgoing' | 'incoming';
  /** What joined the two, for a link that keys made. A key value the window is never told is left out. */
  readonly via?: { readonly kind: string; readonly rule: string; readonly strength: string; readonly value?: string };
  readonly plugin: string;
  readonly type: string;
  /** The name of the connection of a resource of the contributor's own plugin, and empty for one of another plugin's. */
  readonly connectionLabel: string;
  readonly name: string;
  readonly displayName: string;
  readonly handle: string;
};
/** The rows of an offer that declares `linked`: a view's Body is given them as a prop, and a section's feature as its second argument. A `ready` answer that is `partial` is not all there is: `coverage` says what was not read, a type still being listed among it, or `historyOff`: the person records no resource history, or this build has none, so that links that keys make are not followed. `unavailable` says that the host refuses the links to this window. `not-recorded` says that nothing is recorded or listed of the page's resource, or that resource history is off and nothing that is declared links it. */
export type LinkedV2 = { readonly state: 'unavailable' | 'loading' | 'failed' | 'not-recorded' } | {
  readonly state: 'ready';
  readonly rows: readonly LinkedRowV2[];
  readonly coverage: GraphCoverage;
  readonly truncated: boolean;
  /** The types of an offer that names `of` which are not shared with the contributor. The rows are of the others. */
  readonly notLent?: readonly string[];
};
type LinkedMember<O> = O extends { readonly linked: OfferLinkedV2 } ? { readonly linked: LinkedV2 } : unknown;
/** What a mounted Body reads the graph through: `graph` is `ctx.graph` for its plugin, and on the page of a resource `anchor` names that resource as the target of `graph.linked`, which answers the plugin's own resources that a key links to it. */
export type ViewGraphV2 = { readonly graph: GraphHostV1; readonly anchor?: GraphAnchorV1 };
/** Props of a synchronous mounted Body. An offer that declares no `linked` has no linked member. */
export type ViewProps<O extends Offer> = O extends { readonly protocol: { readonly kind: 'view' } }
  ? { readonly input: OfferInput<O> } & ViewGraphV2 & LinkedMember<O> : never;
/** Props of a panel's Body: a view's, and how often the person pressed the page's Refresh, for what is read once. */
export type PanelProps<O extends Offer> = ViewProps<O> & { readonly refreshes: number };
