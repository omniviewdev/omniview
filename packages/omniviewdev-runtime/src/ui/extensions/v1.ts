import { HOST_POINTS, type HostPoint, type Placement, type PLACEMENTS, type PlacementOf, type PublishedProtocol, type ResultOf } from './placements.js';

export type { ItemV1, TopItemV1 } from './placements.js';
export type {
  ScopedSettingReadV1, ScopedSettingsV1, ScopedSetResultV1, SettingsEditorMetadataV2, SettingsEditorPropsV2, SettingsEditorV2, SettingsPagePropsV1, SettingsPageV1, SettingsFocusTarget, SettingsViewComponent,
} from './settingsViews.js';

/** Pure authoring data. These builders do not register, discover or authorize anything. */
type Fields = Readonly<Record<string, 'number' | 'string' | 'list'>>;
// A read row holds scalars only; a fact may also be a list of strings.
type RowFields = Readonly<Record<string, 'number' | 'string'>>;
type Key<F extends Fields> = Extract<keyof F, string>;
type Scalar<Tag> = Tag extends 'number' ? number : Tag extends 'string' ? string : Tag extends 'list' ? readonly string[] : never;
type Values<F extends Fields> = { readonly [K in keyof F]: Scalar<F[K]> };
type FactSchema = { readonly label: 'string'; readonly value: 'string' };
type Versioned = `${string}/${string}@${number}`;
type ReadRef = { readonly id: string; readonly row: RowFields };

// What an owner defines for the points it declares. A protocol of kind `item` is the host's alone: it is published (`PUBLISHED_PROTOCOLS`), and an owner has no `defineProtocol` of that kind.
type OwnerDefinition =
  | { readonly kind: 'section'; readonly fields: Fields; readonly optional?: readonly string[]; readonly schema: FactSchema }
  | { readonly kind: 'menu'; readonly fields: Fields; readonly optional?: readonly string[] }
  | { readonly kind: 'view'; readonly fields: Fields; readonly optional?: readonly string[]; readonly read?: ReadRef };
type Definition = OwnerDefinition | { readonly kind: 'item'; readonly fields: Fields; readonly optional?: readonly string[] };

/** A protocol the host publishes (the catalogue is its definition), or the complete definition of a private protocol. Preserve literals in named point exports. */
export type Protocol = PublishedProtocol | (OwnerDefinition & { readonly id: string; readonly published: false });
type OwnerProtocol = Extract<Protocol, { readonly kind: OwnerDefinition['kind'] }>;
type Kind = Protocol['kind'];
type ProtocolOf<K extends Kind> = Extract<Protocol, { readonly kind: K }>;
// Where each kind of protocol can be placed is the catalogue's (`placements.v1.json`), not a list of this file's.
type Placements = { [K in Kind]: { readonly placement: PlacementOf<K> } };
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
type Row<F extends Fields> = keyof F extends never ? never : ClosedMap<F>;
type Literal<S extends string> = string extends S ? never : S;
type ConcreteProtocol<P extends Protocol> = { readonly id: Literal<P['id']> } & CheckedDefinition<P, 'id' | 'published'>
  & (P extends PublishedProtocol ? { readonly fields: Declaration<P['fields'], keyof P['fields']> } : unknown);
type Distinct<Tuple extends readonly string[], Seen extends string = never> = number extends Tuple['length'] ? never
  : Tuple extends readonly [infer First extends string, ...infer Rest extends readonly string[]]
    ? First extends Seen ? never : Distinct<Rest, Seen | First>
    : unknown;

/** Declare a fixed read with a closed, nonempty scalar row. */
export function defineRead<const Id extends Versioned, const D extends { readonly row: RowFields }>(
  id: Id, definition: D & Declaration<NoInfer<D>, 'row'> & { readonly row: Row<NoInfer<D['row']>> },
): { readonly id: Id; readonly row: D['row'] } {
  return { id, row: definition.row };
}

type CheckedDefinition<D extends Definition, Extra extends PropertyKey = never> = Declaration<D, Extra | keyof Extract<Definition, { readonly kind: D['kind'] }>>
  & { readonly fields: ClosedMap<D['fields']> }
  & (D extends { readonly schema: infer S } ? { readonly schema: Declaration<S, keyof FactSchema> } : unknown)
  & (D extends { readonly optional: infer O extends readonly string[] }
    ? { readonly optional: readonly Key<D['fields']>[] } & Distinct<O> : unknown)
  & (D extends { readonly read: infer R extends ReadRef }
    ? { readonly read: Declaration<R, keyof ReadRef> & { readonly row: Row<R['row']> } } : unknown);

export function defineProtocol<const Id extends Versioned, const D extends OwnerDefinition>(
  id: Id, definition: D & CheckedDefinition<NoInfer<D>>,
): D & { readonly id: Id; readonly published: false } {
  return { ...definition, id, published: false };
}

// Whether a placement takes a read is the catalogue's (`read` in `placements.v1.json`), not a list of this file's: a point placed where the catalogue gives none may publish facts, never a read.
type ReadFree = { [P in Placement]: (typeof PLACEMENTS)[P]['read'] extends true ? never : P }[Placement];
type ReadCheck<P extends Protocol, At extends string> = [Extract<ReadFree, At>] extends [never]
  ? unknown
  : 'read' extends keyof P ? never : unknown;

export function definePoint<
  const Owner extends string, const Id extends string, const P extends OwnerProtocol, const A extends PointOptions<NoInfer<P>>,
>(
  owner: Owner & Literal<NoInfer<Owner>>, id: Id & Literal<NoInfer<Id>>, protocol: P & ConcreteProtocol<NoInfer<P>>,
  options: A & Declaration<NoInfer<A>, keyof PointOptions<NoInfer<P>>> & ReadCheck<NoInfer<P>, NoInfer<A['placement']>>,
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

export const outlet: OutletBuilder<PointRef<ProtocolOf<'section'>>> = place;
export const tabOutlet: OutletBuilder<PointRef<ProtocolOf<'view'>> & { readonly placement: 'detail-tab' }> = place;
export const menuOutlet: OutletBuilder<PointRef<ProtocolOf<'menu'>>> = place;

type NonEmpty<T> = readonly [T, ...T[]];
type OneToFour<T> = readonly [T] | readonly [T, T] | readonly [T, T, T] | readonly [T, T, T, T];
type Match<F extends Fields, Requested extends Key<F>> = {
  [N in Requested]: F[N] extends 'list' ? { readonly field: N; readonly includes: string } : { readonly field: N; readonly equals: Scalar<F[N]> }
}[Requested];
type Target<P extends Protocol, K extends Key<P['fields']>> = PointRef<P> | {
  readonly point: PointRef<P>;
  readonly when: OneToFour<Match<P['fields'], K>>;
};
/**
 * What the host asks a person before it runs a command, in words the manifest declares: the question is the host's, drawn before any code of the contributor runs, so a command can neither skip it nor change how it looks. `destructive` draws the confirm command in the danger
 * tone and starts the focus on Cancel. The words are bounded: `title` at most 120 UTF-16 units, `body` 1,024 and `verb` 32, none blank.
 */
export type CommandConfirmV1 = { readonly title: string; readonly body: string; readonly verb: string; readonly destructive?: true };
/** Names a backend action. The host resolves its target and handles inputs and consent; no contributor code runs. */
export type MenuActionItemV1 = { readonly kind: 'action'; readonly id: string };
type MenuAction = { readonly kind: 'info' } | { readonly kind: 'openView'; readonly point: PointRef<ProtocolOf<'view'>>; readonly offer: string }
  | { readonly kind: 'command'; readonly confirm?: CommandConfirmV1 }
  | MenuActionItemV1;
// The kinds of action an item may carry are the catalogue's (`actions`) at the point its protocol is published for.
type ItemAction<P extends ProtocolOf<'item'>> = Extract<MenuAction, { readonly kind: (typeof PLACEMENTS)[Extract<HostPoint, { readonly protocol: P }>['placement']]['actions'][number] }>;
type Options<P extends Protocol> = {
  readonly label: string;
  readonly requests: readonly Key<P['fields']>[];
  readonly targets: NonEmpty<Target<P, Key<P['fields']>>>;
} & (P extends ProtocolOf<'menu'> ? { readonly action: MenuAction }
  : P extends ProtocolOf<'view'> ? { readonly requestRead?: P extends { readonly read: ReadRef } ? true : never }
  : P extends ProtocolOf<'item'> ? { readonly order?: number; readonly action?: ItemAction<P> }
  : unknown);

type CheckedPoint<T extends PointRef> = ConcretePoint<T> & ReadCheck<T['protocol'], T['placement']>
  & Declaration<T, 'id' | 'owner' | 'protocol' | keyof PointOptions<T['protocol']>>;
type Condition<C> = C extends { readonly includes: unknown } ? Declaration<C, 'field' | 'includes'> : Declaration<C, 'field' | 'equals'>;
type Conditions<W extends readonly unknown[]> = { readonly [I in keyof W]: Condition<W[I]> };
type MatchFields<W extends readonly unknown[]> = { [I in keyof W]: W[I] extends { readonly field: infer K extends string } ? K : never };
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
// Infer the offer first. Its predicates can use its requested keys, never add to them through inference.
type CheckOptions<P extends Protocol, A extends RequestTargets> = Distinct<A['requests']> & {
  readonly targets: CheckedTargets<P, Extract<A['requests'][number], Key<P['fields']>>, A['targets']>;
} & (A extends { readonly action: infer Action } ? { readonly action: CheckedAction<Action> } : unknown);
type OfferBuilder<Base extends Protocol> = <const P extends Base, const A extends Options<NoInfer<P>>>(
  protocol: P & ConcreteProtocol<NoInfer<P>>,
  options: A & Declaration<NoInfer<A>, keyof Options<NoInfer<P>>> & CheckOptions<NoInfer<P>, NoInfer<A>>,
) => A & { readonly protocol: P };

function offer<P extends Protocol, A extends object>(protocol: P, options: A): A & { readonly protocol: P } {
  return { protocol, ...options };
}

export const defineOffer: OfferBuilder<ProtocolOf<'section'>> = offer;
export const defineViewOffer: OfferBuilder<ProtocolOf<'view'>> = offer;
export const defineMenuOffer: OfferBuilder<ProtocolOf<'menu'>> = offer;

/** The points the host declares, which an item offer binds to (`defineItemOffer(hostPoints.statusBar, …)`). Generated from the catalogue, so a point added there is here. A plugin declares none of them. */
export const hostPoints = HOST_POINTS satisfies { readonly [name: string]: PointRef<ProtocolOf<'item'>> };

type ItemOptions<P extends ProtocolOf<'item'>> = {
  readonly label: string;
  readonly requests: readonly Key<P['fields']>[];
  readonly when?: OneToFour<Match<P['fields'], Key<P['fields']>>>;
  /** A whole number of the range the catalogue gives (`OFFER_ORDER`: 0 to 100, and 50 where there is none): the place among the offers at the point, before the person's own order. */
  readonly order?: number;
  readonly action?: ItemAction<P>;
};
// Infer the offer first. Its conditions can use its requested keys, never add to them through inference.
type CheckItem<P extends ProtocolOf<'item'>, A extends { readonly requests: readonly string[] }> = Distinct<A['requests']>
  & (A extends { readonly when: infer W extends readonly unknown[] }
    ? { readonly when: Conditions<W> & OneToFour<Match<P['fields'], Extract<A['requests'][number], Key<P['fields']>>>> } & Distinct<MatchFields<W>>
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
export function defineItemOffer<const T extends HostPoint, const A extends ItemOptions<NoInfer<T>['protocol']>>(
  point: T,
  options: A & Declaration<NoInfer<A>, keyof ItemOptions<NoInfer<T>['protocol']>> & CheckItem<NoInfer<T>['protocol'], NoInfer<A>>,
): ItemOffer<T, A> {
  const { when, ...rest } = options;
  return { protocol: point.protocol, targets: [when === undefined ? point : { point, when }], ...rest } as unknown as ItemOffer<T, A>;
}

type Offer = RequestTargets & { readonly label: string; readonly protocol: Protocol };
type Offers = Readonly<Record<string, Offer>>;
type Plugin = { readonly id: string; readonly points?: readonly PointRef[]; readonly offers?: Offers };
type ViewKeys<R extends Offers> = { [K in keyof R]: R[K]['protocol']['kind'] extends 'view' ? K : never }[keyof R];
// openView is local to this descriptor. The build checks the destination point and owner against the actual bindings.
type PluginOffers<R extends Offers> = ClosedMap<R> & {
  readonly [K in keyof R]: Declaration<R[K], 'protocol' | keyof Options<R[K]['protocol']>>
    & Options<R[K]['protocol']> & CheckOptions<R[K]['protocol'], R[K]>
    & (R[K] extends { readonly action: { readonly kind: 'openView' } } ? { readonly action: { readonly offer: ViewKeys<R> } } : unknown)
};
type PluginPoints<Id extends string, T extends readonly PointRef[]> = { readonly [I in keyof T]: CheckedPoint<T[I]> & { readonly owner: Id } };
type CheckPlugin<D extends Plugin> = { readonly id: Literal<D['id']> }
  & (D extends { readonly points: infer T extends readonly PointRef[] } ? { readonly points: PluginPoints<D['id'], T> } : unknown)
  & (D extends { readonly offers: infer R extends Offers } ? { readonly offers: PluginOffers<R> } : unknown);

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
export type OfferInput<O extends Offer> = Partial<Pick<Values<O['protocol']['fields']>, Extract<O['requests'][number], keyof O['protocol']['fields']>>>;
/** Only scalar features and commands return data. Views mount as components; openView and action have no executable export. */
export type OfferResult<O extends Offer> = O extends { readonly protocol: { readonly kind: 'section' } } ? Values<FactSchema>
  : O extends { readonly protocol: { readonly kind: 'menu' }; readonly action: { readonly kind: 'info' } } ? { readonly text: string }
  : O extends { readonly protocol: { readonly kind: 'menu' }; readonly action: { readonly kind: 'command' } } ? Promise<CommandResultV1>
  : never;

// The platform's `AbortSignal`, wherever the author's project has one (the DOM or the Node types). This file is checked with neither, so it cannot name the type; where the project has none the member is `never`.
type Signal = typeof globalThis extends { readonly AbortSignal: { readonly prototype: infer S } } ? S : never;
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

type Related<F extends Fields> = { readonly state: 'unavailable' | 'loading' | 'failed' } | {
  readonly state: 'ready';
  readonly rows: readonly Values<F>[];
  readonly coverage: 'complete' | 'partial';
  readonly truncated: boolean;
};
/** Props of a synchronous mounted Body. A scalar-only view has no related member. */
export type ViewProps<O extends Offer> = O extends { readonly protocol: { readonly kind: 'view' } }
  ? { readonly input: OfferInput<O> } & (
    O extends { readonly requestRead: true; readonly protocol: { readonly read: { readonly row: infer F extends Fields } } }
      ? { readonly related: Related<F> } : unknown
  ) : never;
