import type { DetailScope } from '../detail/detailScope';
import type { ShownReading } from '../../../../packages/omniviewdev-runtime/src/resource/v2/shown';
import {
  HOST_GENERATION,
  HOST_OWNER,
  isExtensionOwnerId,
  isPlacementOf,
  PLACEMENTS,
  placementTakes,
  type Connected,
  type Selector,
  type Placement,
} from '@omniviewdev/runtime/internal/extensions-v2';
import {
  conditionsOf,
  factsOf,
  prepareExtensionSource,
  type DeclaredExtensionPoint,
  type ExtensionFactSet,
  type ExtensionOffer,
  type ExtensionSource,
  type PreparedPoint,
  type PreparedSource,
  type SourceMark,
} from './extensionContract';
import { type PreparedEdge } from '../../../shell/plugins-page/extensionTypes';
import {
  holdsLink,
  wantsOf,
  type LinkedAnswer,
  type LinkedUse,
  type LinkedWant,
} from './extensionLinked';
import {
  asksOf,
  matchesExtension,
  projectExtension,
  sameInput,
  type ExtensionInput,
  type ProjectionRule,
} from './extensionProjection';
import { addressOfKey } from '../../../../packages/omniviewdev-runtime/src/resource/v2/addressKey';
import { crowdOf, namesOf, type Offered as LimitOffered } from './extensionLimit';
import {
  arranged,
  arrangedView,
  hintOf,
  hostOrder,
  sameHidden,
  sameOrder,
  type Arranged,
  type Arrangement,
} from './extensionOrder';
import { hostSource } from '../placements/catalogue';
import { line } from '../../../shell/core/notices/text';
import { dropDrafts } from '../../../shell/core/keptDrafts';
import type { RuntimeCalls, RuntimeScope } from './extensionRuntime';
import { ExtensionDiagnostics, recordKey, tell, type ExtensionNames } from './extensionDiagnostics';
import {
  actionOf,
  commandActionOf,
  contributedOffers,
  declaredPoints,
  linkedOfferOf,
  pluginOf,
  opensLinked,
} from './extensionDeclarations';
import { type OfferAction, type PointPlacement } from '../../../shell/plugins-page/extensionTypes';
import { addListener } from '../../../listen';
import type { PluginExtensions, ExtensionState } from '../../../shell/plugins-page/extensionTypes';

export type { ExtensionSource, DeclaredExtensionPoint } from './extensionContract';
export type { Arrangement, Selector };

type ExtensionPair = { readonly point: string; readonly offer: string };

export type ExtensionBinding = ExtensionPair & {
  readonly ownerGeneration: string;
  readonly contributorGeneration: string;
  /** The offers whose code is in each role module: frozen, and unique to the contributor's load and to this window, so they key the code loaded for the binding. */
  readonly featureExports: readonly string[];
  readonly viewExports: readonly string[];
  /** New on every admission, even for the same generations and effective fields. */
  readonly generation: number;
  readonly declaration: ExtensionOffer;
  readonly placement: PointPlacement;
  readonly fields: readonly string[];
};

/** Host-only proof from the displayed owner adapter. The caller has verified the subject/connection, not inferred them from a route. */
export type ExtensionOutlet = {
  readonly owner: string;
  readonly point: string;
  readonly placement: PointPlacement;
  readonly visible: boolean;
  readonly ready: boolean;
  readonly visit: Record<string, unknown>;
  readonly subject: string;
  readonly connection?: string;
  readonly scopeKey?: string;
  /** What a person's arrangement is filed under (`setArrangement`): an opaque key the placer sets and the authority never parses. Without one the placement shows what is offered in the host's order. */
  readonly place?: string;
  /** The resource a point of the host is at, as the host names it: what a command of its menu is asked for. */
  readonly resource?: { readonly plugin: string; readonly key: string } | undefined;
  readonly context: unknown;
};

/** Opaque by identity. Neither a lease nor any part of the host's scope proof is a contributor prop. */
export type ExtensionPlacement = { readonly point: string; readonly generation: number };
export type ExtensionDemand = {
  readonly binding: ExtensionBinding;
  readonly placement: ExtensionPlacement;
  readonly generation: number;
  readonly input: ExtensionInput;
  readonly signal: AbortSignal;
};

/** Only a fresh publication from this same live holder can signal an eligible replacement projection. Never replay a menu choice. */
export const EXTENSION_INPUT_CHANGED = Symbol('extension input changed');

type Source = {
  /** Who the source is and how this load of it came, as the inventory says. */
  readonly row: Omit<ExtensionSource, 'manifest'>;
  /** The manifest this load was read from, and whether it still is the one the inventory lists. The host's own source has none: it is built from the catalogue. */
  readonly manifest?: string;
  /** The host's own source: the inventory neither lists it nor withdraws it, and it is withdrawn with the authority and not before. */
  readonly builtin?: true;
  ordinaryReady: boolean;
  refused: boolean;
  /** Why it was refused, in the host's words (the decoder's, the native inventory's): never a plugin's. */
  refusal?: string;
  pending?: Promise<void>;
  prepared?: PreparedSource;
  /** Ends when the window withdraws this load of the plugin (`contributorOf`): what runs for the contributor's code stops with it. */
  readonly life: AbortController;
  /** What the contributor's code asked of its runtime during this load (`backendCalls`). */
  readonly calls: RuntimeCalls;
};
type Published = { readonly point: PreparedPoint; readonly source: Source };
type Offered = { readonly edge: PreparedEdge; readonly source: Source };
type Row = {
  readonly binding: ExtensionBinding;
  readonly owner: Published;
  readonly peer: Offered;
  readonly rule: ProjectionRule;
};
type PointSnapshot = {
  readonly declared: Published | undefined;
  readonly owner: Published | undefined;
  readonly bindings: readonly ExtensionBinding[];
  readonly rows: ReadonlyMap<string, Row>;
  /** The rows in the host's order: `bindings` as rows. */
  readonly list: readonly Row[];
  /** The edges that fit the owner's protocol and lie beyond their contributor's window (the placement's `edgeWindow`): no row of theirs can ever be eligible. */
  readonly limited: ReadonlySet<string>;
};
/** What a person arranged at one place, with the rows of each point as that place takes them: made once for each snapshot, and with the arrangement that is replaced when it changes. */
type Held = Arranged & { readonly views: WeakMap<PointSnapshot, readonly Row[]> };
type Lease = {
  readonly token: ExtensionPlacement;
  readonly holder: Record<string, unknown>;
  readonly owner: Published;
  readonly demands: Map<ExtensionBinding, Demand>;
  outlet: ExtensionOutlet;
  version: number;
  /** The offers a place of cards of a resource shows, in the order they are drawn: each keeps its place while it applies (`#view`). */
  kept?: readonly string[];
};
/** Host-only lookup of independently eligible menu destinations. Never a callback supplied by an extension. */
type MenuScreen = (binding: ExtensionBinding) => boolean;
type Demand = {
  readonly controller: AbortController;
  readonly lease: Lease;
  readonly row: Row;
  readonly menuScreen?: MenuScreen;
  checking: boolean;
  token?: ExtensionDemand;
};
/** A command that has started: the signal that says when it must stop, and its own end (`ExtensionAuthority.beginRun`). */
export type ExtensionRun = { readonly signal: AbortSignal; readonly end: () => void };
/** A sentence said in the room a row has: what is wrong, and what to do about it. */
export type Brief = { readonly problem: string; readonly remedy?: string };
export type CatalogueEntry = {
  readonly point: string;
  readonly offer: string;
  readonly label: string;
  readonly version?: string;
  /** What a menu item does (`info`, `openView`, `command` or `action`), including a command's declared confirmation or a named backend action. Nothing for a card or a view. */
  readonly action?: OfferAction;
  readonly state: ExtensionState;
  /** Why it is not active; empty when it is. */
  readonly sentence: string;
  /** The same said in the room a row has, without the names the row already says (its own, its owner's, its point's): made where the sentence is, from the same parts, so that nothing is ever cut out of the sentence afterwards. Absent when the sentence is as short as it gets (an extension that is off). */
  readonly brief?: Brief;
  /** What decides whether it applies where its point is placed (`kind equals Thing and manager equals tools`); absent for an offer that applies wherever the point is. An active extension that has it shows only where it holds. */
  readonly when?: string;
  /** The types that each `type` and `serves` test of its condition names: a test holds for any of its own. Absent where there is no such test. */
  readonly selectors?: ReadonlyArray<readonly Selector[]>;
  /** The types that the `type` tests of its condition name, of which the object in view is. Absent where there is no such test. */
  readonly objectTypes?: readonly Selector[];
  /** The plugins whose connections its condition keeps it to, by the field `plugin` or a served provider: any of them. Absent where it names none. */
  readonly ofPlugins?: readonly string[];
  /** The label keys that its condition asks of the object in view. Absent where it asks none. */
  readonly labels?: readonly string[];
};
export type CataloguePoint = {
  readonly point: string;
  readonly owner: string;
  readonly version?: string;
  readonly label: string;
  readonly placement: PointPlacement;
  readonly protocol: string;
  readonly fields: readonly string[];
  /** Every offer bound to the point, in the order the host takes them. */
  readonly entries: readonly CatalogueEntry[];
};
export type ExtensionCatalogue = {
  /** Every point a running plugin declares. */
  readonly points: readonly CataloguePoint[];
  /** The offers bound to a point that no running plugin declares. */
  readonly waiting: readonly CatalogueEntry[];
  /** The plugins whose manifest could not be used, with the host's sentence. */
  readonly refusedSources: ReadonlyMap<string, string>;
  /** The plugins made in part for a later Omniview, each with the places of its manifest that were left out. */
  readonly newer: ReadonlyMap<string, string>;
  /** The installed plugins that could publish extensions and are not running, each with the sentence that says why. */
  readonly notRunning: readonly NotRunning[];
};
/** What is wrong with what plugins offer, from the static index alone: the cheap part of the catalogue, which the Problems tool reads. */
export type ExtensionRefusals = {
  /** The plugins whose manifest could not be used, with the host's sentence. */
  readonly refusedSources: ReadonlyMap<string, string>;
  /** The offers built against another definition than their owner's, in the order of the catalogue. An offer that a person turned off is not a problem, and is not among them. */
  readonly refusedOffers: readonly CatalogueEntry[];
  /** The plugins in development that are loaded in part, with what was left out and why. */
  readonly newer: ReadonlyMap<string, string>;
};

/** A decoded contributor's backend catalog lifetime, independent of ordinary page readiness. */
export type ExtensionActionProvider = {
  readonly pluginID: string;
  readonly generation: string;
  readonly signal: AbortSignal;
};

/** What the window knows of one plugin that publishes extensions, beside its points and its offers. */
export type SourceInfo = {
  readonly name: string;
  readonly version?: string;
  /** The token the host issued for this load of the plugin. */
  readonly generation: string;
  /** Linked to its source tree: its dev server serves it, and each edit of its source is another generation. */
  readonly dev: boolean;
};

/** An installed plugin that could publish extension points and offers and is not running (turned off, stopped, failed, incompatible): it is no source, so nothing of it is read. */
export type NotRunning = {
  readonly id: string;
  readonly name: string;
  readonly version?: string;
  readonly sentence: string;
  /** Where it stands: turned off (the default), did not start or cannot run, or on its way. */
  readonly state?: 'off' | 'failed' | 'starting';
};
/** Where a plugin's extensions stand for a view of one of them. */
export type Standing = 'starting' | 'off' | 'failed' | 'ready';

/** A point a live page of this window has placed or watches, and who fills it now. A menu is placed only while it is open, so it is listed then. */
export type LiveSlot = {
  readonly point: string;
  readonly owner: string;
  readonly ownerName: string;
  readonly label: string;
  readonly placement: PointPlacement;
  /** Whether a placement of it stands now: what is filled is what that placement shows. A point that is watched and has no contributor has none. */
  readonly placed: boolean;
  readonly filledBy: ReadonlyArray<{
    readonly offer: string;
    readonly contributor: string;
    readonly label: string;
  }>;
  /** Why nothing shows where offers are bound: `away`, their tests say no; `unknown`, a label is not known; else the connection that is not answered yet, `[plugin, connection]` as text, with a `!` in front where no answer is on its way. */
  readonly unfilled?: string | undefined;
};

/** What a person turned off, in Settings and on the Extensions page: every extension, or some offers by their qualified IDs. Nothing is off until it is said, and nothing asks. */
export type ExtensionSwitches = {
  readonly enabled: boolean;
  readonly disabled: ReadonlySet<string>;
};

export const sameSwitches = (a: ExtensionSwitches, b: ExtensionSwitches): boolean =>
  a.enabled === b.enabled &&
  a.disabled.size === b.disabled.size &&
  [...a.disabled].every((offer) => b.disabled.has(offer));

const NO_BINDINGS: readonly ExtensionBinding[] = Object.freeze([]);
const NO_ROWS: readonly Row[] = Object.freeze([]);
const EMPTY_POINT: PointSnapshot = {
  declared: undefined,
  owner: undefined,
  bindings: NO_BINDINGS,
  rows: new Map(),
  list: NO_ROWS,
  limited: new Set(),
};
// What one contributor can place at one point, and how much a surface shows in all, so that no plugin hides another's offers behind its own or fills a surface (`extension-runtime-v1.md`, "Bounds", "Visible fan-out"), is the placement's `caps` in the
// placement catalogue (`placements.v2.json`): a contributor's first `edgeWindow` bindings, in ASCII order of the qualified offer ID, are considered, and of those whose conditions hold, that a menu's destination screen allows and that the person did not hide, in the
// person's order where the placement is `orderable` and else the host's, a placement shows at most `contributor` of its kind and `surface` in all. The limit comes after the conditions and the hiding, so an offer that does not apply to what the person is looking at, or that
// they hid, takes no place.
/** What the catalogue says of an offer that a person turned off, and of every offer while they turned all of them off. */
const OFFER_OFF = 'Turned off on the Extensions page.';
const ALL_OFF = 'All extensions are turned off.';
/** What a person reads of a plugin's own text (its name, a label) in a sentence of the host's: through the host's text gate, so that no override, zero-width character or terminal escape of a plugin is in it. */
const said = (text: string): string => line(text, 256);
const NO_SETS: readonly never[] = Object.freeze([]);
const refusalOf = (source: Source): string | undefined => source.refusal;
// The reader of a later manifest made these words, of plain names and positions; what was wrong at each place is for the author of a plugin in development.
const leftOutOf = ({ prepared, row }: Source): string | undefined => prepared?.newer?.left(row.dev);
const nameOf = (source: Source): string => said(source.row.name ?? source.row.id);

/** What an offer is projected by at a point. One that names a set of facts has its fields besides the point's, none of them certain to be there, and is at the set's plugin and types alone. */
function ruleOf(
  protocol: PreparedPoint['protocol'],
  effective: readonly string[],
  offer: ExtensionOffer,
  when: PreparedEdge['edge']['when'],
): ProjectionRule {
  const set = factsOf(offer);
  return set
    ? {
        fields: { ...protocol.fields, ...set.fields },
        optional: [...protocol.optional, ...Object.keys(set.fields)],
        effective,
        when: conditionsOf(offer, when),
        facts: { owner: pluginOf(set.protocol), fields: set.fields, types: set.types },
      }
    : { fields: protocol.fields, optional: protocol.optional, effective, when };
}

/**
 * Whether the choice of an offer displaces the one that is open: a Body, and a menu item that shows information or opens a view, does; a card, an item of a bar and a command or a backend action, which run beside whatever is open, do not. Each kind is named, so that a kind added to the
 * catalogue is a decision here and never a foreground choice by default.
 */
/** A panel: a view in a frame of its own, many of which live at once. It is no choice of the foreground or of the view on screen, and ends none. */
const panelPlaced = (placement: Placement): boolean =>
  placement === 'resource-panel' || placement === 'connection-panel';

function isForeground(offer: ExtensionOffer): boolean {
  switch (offer.kind) {
    case 'section':
    case 'item':
    case 'cell':
      return false;
    case 'view':
      return true;
    case 'menu':
      return offer.action.kind === 'info' || offer.action.kind === 'openView';
  }

  return offer satisfies never;
}

function accepted(binding: ExtensionBinding, screen: MenuScreen | undefined): boolean {
  if (!screen) {
    return true;
  }

  try {
    return screen(binding);
  } catch {
    return false; // A failed host lookup costs this offer, not a sibling or the owner's menu.
  }
}

/** The data of what placements and pages ask of catalogs, and the two calls that read a point and ask placements again. */
export type Asking = readonly [
  leases: ReadonlyMap<ExtensionPlacement, Lease>,
  points: ReadonlyMap<string, Published>,
  shown: ReadonlyArray<readonly [owner: string, connection: string] | undefined>,
  served: Map<string, Connected>,
  snapshot: (point: string) => PointSnapshot,
  reanswer: (changed: (lease: Lease) => boolean) => void,
  wants: ReadonlyMap<string, number>,
  readings: Map<string, ShownReading | null>,
  askedFacts: Map<string, ReadonlySet<string>>,
  failedReads: Map<string, number>,
  readingAgain: Set<string>,
];

/** One authority per window. This class neither evaluates a module nor subscribes to a resource, terminal or renderer. */
export class ExtensionAuthority {
  /** What this window's contributions did: the failures, the slow loads and renders, attributed to `<plugin>/<offer>`. The authority answers the names of a binding it still admits. */
  readonly diagnostics = new ExtensionDiagnostics((binding) => this.#describe(binding));

  #disposed = false;
  #serial = 0;
  readonly #sources = new Map<string, Source>();
  readonly #points = new Map<string, Published>();
  readonly #edges = new Map<string, Map<string, Offered>>();
  readonly #cache = new Map<string, PointSnapshot>();
  readonly #listeners = new Map<string, Set<() => void>>();
  readonly #holders = new WeakMap<Record<string, unknown>, Lease>();
  readonly #leases = new Map<ExtensionPlacement, Lease>();
  readonly #placements = new Map<string, Set<Lease>>();
  readonly #demands = new WeakMap<ExtensionDemand, Demand>();
  #foreground?: Demand;
  /** The commands that have started (`beginRun`): each ends with its contributor's load, with its offer being turned off, or by its own end. */
  readonly #runs = new Set<{ readonly offer: string; readonly controller: AbortController }>();
  /** The loads that were withdrawn since the last refresh: their signals end once every demand bound to them is fenced. */
  readonly #ending: AbortController[] = [];
  /** By needed connection: what its catalog says, and the tests of it that were last answered yes. */
  readonly #served = new Map<string, Connected>();
  #retries = 0;
  #loads = 0;
  #unloaded = false;
  /** The page on screen: what the menus of its owner ask of the connection is needed before one opens. */
  #page: readonly [owner: string, connection: string] | undefined;
  readonly #shells = new Set<readonly [owner: string, connection: string]>();
  /** The resources that pages and rows stand at, `[plugin, connection, key]` as text, with how many want each; and what the host read of each, `null` while it holds none. */
  readonly #wants = new Map<string, number>();
  readonly #readings = new Map<string, ShownReading | null>();
  /** By wanted resource, the facts that the host was asked for when it last answered. */
  readonly #askedFacts = new Map<string, ReadonlySet<string>>();
  /** Told before what a plugin had is taken from the window, while it is all still drawn (`Still`). */
  readonly #leaving = new Set<(plugin: string) => void>();
  /** The wanted resources whose last read failed, and how often in a row: what the host holds of one is not known, which is not that it holds none of it. */
  readonly #failedReads = new Map<string, number>();
  /** The resources of which a read that a person asked for is under way. */
  readonly #readingAgain = new Set<string>();
  #selectedView?: Demand;
  /** What the host read of the subject of each visit, by contributor. */
  readonly #linked = new WeakMap<Record<string, unknown>, Map<string, LinkedAnswer>>();
  readonly #linkedListeners = new Set<() => void>();
  /** The bindings the host last refused a type of. */
  readonly #refused = new WeakSet<ExtensionBinding>();
  #viewVisit = 0;
  readonly #updatedViews = new WeakMap<
    ExtensionDemand,
    { readonly visit: number; readonly committed: boolean }
  >();

  readonly #watchers = new Set<() => void>();
  #refusals?: { readonly revision: number; readonly value: ExtensionRefusals };
  #catalogue?: { readonly revision: number; readonly value: ExtensionCatalogue };
  #revision = 0;
  #announced = 0;
  #failures = 0;
  #scheduled = false;
  /** What a person turned off: nothing, until `setSwitches` is told. `undefined`: not known yet (`awaitSwitches`), and no contribution is placed until it is. */
  #switches: ExtensionSwitches | undefined = { enabled: true, disabled: new Set() };
  /** What a person arranged, by the `place` of the placements it is for (`setArrangement`): kept whether or not a placement of that place stands, and whether or not anything offered there is known. */
  readonly #arrangements = new Map<string, Held>();
  /** The plugins that run and could publish extensions while the host reads none of any (`setNotRead`). */
  #notRead: readonly NotRunning[] = [];

  readonly #stopDiagnostics = this.diagnostics.subscribe(() => {
    const { failures } = this.diagnostics.getSnapshot();
    if (failures !== this.#failures) {
      this.#failures = failures;
      this.#changed();
    }
  });

  /** The installed plugins that could publish extensions and are not running, as the window's inventory says: they are no source, so nothing of theirs is read. */
  #listed: ReadonlyMap<string, boolean> | undefined;
  /** The plugins the host is replacing with another build, or starting again after a crash: for a while it lists none of them as running. */
  readonly #updating = new Map<string, 'updating' | 'restarting'>();
  #notRunning: readonly NotRunning[] = [];
  readonly #extensions = new Map<string, PluginExtensions | undefined>();
  #extensionsRevision = -1;
  /** The host started with every extension turned off (`OMNIVIEW_DISABLE_UI_EXTENSIONS`): it publishes no source, whatever the settings say. */
  #startupOff = false;
  readonly #slotWatchers = new Set<() => void>();
  #slotsScheduled = false;

  /** A window that reads the switches from the host asks to `awaitSwitches`: until `setSwitches` is first told, no row of a plugin's offer is made, so that nothing a person turned off is drawn for the moment the host takes to say so. */
  constructor(options: { readonly awaitSwitches?: boolean } = {}) {
    if (options.awaitSwitches === true) {
      this.#switches = undefined;
    }

    // The host is a source like any plugin, through the same index. It is ready by construction: it has no pages to draw, so none of its points is ever waiting.
    const prepared = hostSource();
    const host: Source = {
      row: { id: HOST_OWNER, generation: HOST_GENERATION, ordinaryReady: true, backend: false },
      builtin: true,
      ordinaryReady: true,
      refused: false,
      prepared,
      life: new AbortController(),
      calls: { calls: 0, failed: 0 },
    };
    this.#sources.set(HOST_OWNER, host);
    this.#index(host, prepared);
  }

  /** Replace the complete Running set. A source with another generation, or none, is withdrawn with everything bound to it before anything is awaited, and so is one whose replacement does not decode. */
  async replaceSources(rows: readonly ExtensionSource[]): Promise<void> {
    if (this.#disposed) {
      return;
    }

    const inventory = new Map<string, ExtensionSource | undefined>();
    for (const row of rows) {
      // An ID the host keeps to itself is no installed plugin's: the host's own source is not one of the inventory.
      const valid =
        !inventory.has(row.id) &&
        isExtensionOwnerId(row.id) &&
        typeof row.generation === 'string' &&
        row.generation !== '' &&
        typeof row.manifest === 'string' &&
        row.manifest.length <= 256 * 1024;
      inventory.set(row.id, valid ? row : undefined);
    }

    const dirty = new Set<string>();
    const reads: Array<Promise<void>> = [];
    let changed = false;
    for (const [id, source] of this.#sources) {
      if (source.builtin) {
        continue;
      }

      const next = inventory.get(id);
      if (next?.generation !== source.row.generation) {
        // A reload, an update or a rebuild is another load of the plugin: everything bound to the old one goes with it.
        this.#withdraw(source, dirty);
        this.#sources.delete(id);
        changed = true;
      } else if (next.manifest !== source.manifest) {
        // Other bytes under the same generation can never become a new authority.
        this.#withdraw(source, dirty);
        source.refused = true;
        source.refusal = 'Its extension manifest changed without a reload.';
        changed = true;
      }
    }

    for (const row of inventory.values()) {
      if (!row) {
        continue;
      }

      let source = this.#sources.get(row.id);
      if (source) {
        if (source.ordinaryReady !== row.ordinaryReady) {
          source.ordinaryReady = row.ordinaryReady;
          for (const point of source.prepared?.points ?? []) {
            dirty.add(point.info.point);
          }
        }
      } else {
        const { manifest, ...identity } = row;
        source = {
          row: identity,
          manifest,
          ordinaryReady: row.ordinaryReady,
          refused: false,
          life: new AbortController(),
          calls: { calls: 0, failed: 0 },
        };
        this.#sources.set(row.id, source);
        if (row.error === undefined) {
          source.pending = this.#prepare(source, manifest);
        } else {
          source.refused = true;
          source.refusal = row.error;
          changed = true;
        }
      }

      // A source that is neither read, being read nor refused is one whose manifest wanted rules that did not load: each inventory read asks again.
      if (!source.prepared && !source.pending && !source.refused) {
        source.pending = this.#prepare(source, row.manifest);
      }

      if (source.pending) {
        reads.push(source.pending);
      }
    }

    this.#refresh(dirty);
    if (changed) {
      this.#changed();
    }

    await Promise.all(reads);
  }

  retireSource(id: string): void {
    const source = this.#sources.get(id);
    if (!source) {
      return;
    }

    const dirty = new Set<string>();
    this.#withdraw(source, dirty);
    this.#sources.delete(id);
    this.#refresh(dirty);
    this.#changed();
  }

  clearSources(): void {
    this.#clear(false);
  }

  /** What the window itself offers now, at the points of the host (`placements/hostOffers.ts`). All of it, each time: what is not given is withdrawn, and an edge that is given again keeps its row and what runs for it. */
  setHostEdges(edges: readonly PreparedEdge[]): void {
    const source = this.#sources.get(HOST_OWNER);
    if (this.#disposed || source?.prepared === undefined) {
      return;
    }

    const before = source.prepared;
    const prepared = { ...before, edges };
    source.prepared = prepared;
    const dirty = new Set<string>();
    this.#unindex(
      before.edges.filter((edge) => !edges.includes(edge)),
      dirty,
    );
    this.#enter(
      source,
      edges.filter((edge) => !before.edges.includes(edge)),
      dirty,
    );
    this.#refresh(dirty);
  }

  /** The host began to install another build of a plugin or to start a crashed one again, or the window has read the list that says how that ended. */
  setUpdating(id: string, updating: boolean | 'restarting'): void {
    const next = updating === false ? undefined : updating === 'restarting' ? updating : 'updating';
    if (this.#updating.get(id) === next) {
      return;
    }

    if (next === undefined) {
      this.#updating.delete(id);
    } else {
      this.#updating.set(id, next);
    }

    this.#changed();
  }

  /** Whether the host is starting a plugin again that stopped by itself. */
  restarting(id: string): boolean {
    return this.#updating.get(id) === 'restarting';
  }

  /** An ordinary owner adapter is required for its points, never for a route-less contributor's offers. */
  setOrdinaryReady(id: string, ready: boolean): void {
    const source = this.#sources.get(id);
    if (!source || source.ordinaryReady === ready) {
      return;
    }

    source.ordinaryReady = ready;
    this.#refresh(new Set(source.prepared?.points.map((point) => point.info.point)));
  }

  /**
   * What a person turned off, of what plugins offer: no switch is for what the window itself offers. An offer that is off, and every offer while all of them are, is no row of its point: what was bound to it is withdrawn as a retired generation's is (its demands abort, a placement stops showing it, a view mounted from it is unavailable), and
   * turning it on again brings it back as installing it would, with no reload of the window. The sources, the declared points and the owner's placements stay, so that the catalogue says what is off and the owner's own page is as it was.
   * A window that waits for the switches (`awaitSwitches`) places nothing of a plugin until the first call, whatever it says.
   */
  setSwitches(next: ExtensionSwitches): void {
    if (this.#disposed || (this.#switches !== undefined && sameSwitches(next, this.#switches))) {
      return;
    }

    this.#switches = { enabled: next.enabled, disabled: new Set(next.disabled) };
    // A command that has started is out of every menu, and a person turning its offer off, or every offer, is the one thing left that says it must stop.
    for (const run of [...this.#runs]) {
      if (this.#off(run.offer) !== undefined) {
        run.controller.abort();
      }
    }

    // What was typed into a view of an offer that is off goes with it.
    dropDrafts((draft) => draft.offer !== undefined && this.#off(draft.offer) !== undefined);
    // The catalogue is made from the index of sources and edges, so it changes even when no point of it was ever read.
    this.#changed();
    this.#refresh(new Set(this.#cache.keys()));
  }

  /**
   * What a person arranged at one place (`ExtensionOutlet.place`): the offers they ordered, which come first in the order given, and the offers they hid, which are not selected and are never a demand. Where the catalogue says a placement is not `orderable`, or not `hideable`, that part does
   * nothing there, whatever the caller says; with no `place` there is no arrangement. An ID that nothing offers is ignored, and stays until the arrangement is replaced, so that an offer that arrives later is arranged as soon as it is here. `undefined` is no arrangement, and so is one that
   * orders and hides nothing. The same arrangement again is nothing.
   * An arrangement is a view over the rows of a point, never a rebuild of them: bindings and rows keep their identity, which keys the diagnostics and the code loaded for them, and an offer that is hidden and shown again is the same binding with nothing to read again. The leases of the place
   * (and only theirs) select again: a demand of an offer that is hidden ends as a withdrawn offer's does, and one that the order pushes beyond a cap ends as a demand does that a sibling pushes beyond it. Whoever draws them is told as it is told of any other change to what a point shows
   * (`subscribePoint`, `subscribeSlots`), and the catalogue is not: `subscribeCatalogue` listeners are not called, `catalogue()` is the same object, and a hidden offer is still `active` in it, for it is turned off on the Extensions page and nowhere else.
   */
  setArrangement(place: string, next: Arrangement | undefined): void {
    if (this.#disposed) {
      return;
    }

    const before = this.#arrangements.get(place);
    const after = arranged(next);
    const reordered = !sameOrder(before, after);
    const rehidden = !sameHidden(before, after);
    if (!reordered && !rehidden) {
      return;
    }

    if (after) {
      this.#arrangements.set(place, { ...after, views: new WeakMap() });
    } else {
      this.#arrangements.delete(place);
    }

    const leases = [...this.#leases.values()].filter((lease) => {
      const { orderable, hideable } = PLACEMENTS[lease.outlet.placement];
      return lease.outlet.place === place && ((reordered && orderable) || (rehidden && hideable));
    });
    const abort: AbortController[] = [];
    const checkVisibility: Demand[] = [];
    for (const lease of leases) {
      lease.version++; // What a selection that is in the middle of its reads was told no longer holds.
      const snapshot = this.#cache.get(lease.token.point);
      const view = snapshot && this.#view(lease, snapshot);
      for (const demand of lease.demands.values()) {
        if (this.#hidden(lease, demand.row.binding.offer)) {
          this.#retire(demand, abort);
        } else if (view && this.#crowdable(lease, view, demand.row)) {
          checkVisibility.push(demand);
        }
      }
    }

    // A demand that the order pushed beyond a cap is gone, as one that a sibling pushed is, before anything reentrant hears of any of them.
    for (const demand of checkVisibility) {
      if (demand.token && !demand.checking) {
        this.current(demand.token);
      }
    }

    for (const controller of abort) {
      controller.abort();
    }

    const notify = new Set<() => void>();
    for (const lease of leases) {
      for (const listener of this.#listeners.get(lease.token.point) ?? []) {
        notify.add(listener);
      }
    }

    if (leases.length) {
      this.#slotsChanged();
    }

    for (const listener of notify) {
      listener();
    }
  }

  /** Static catalogue data only. Absence, a declaration or an empty point is never an activation request. */
  declaredPoint(point: string): DeclaredExtensionPoint | undefined {
    return this.#points.get(point)?.point.info;
  }

  /**
   * The load of the contributor that a binding was issued from, as the contributor's own code sees it: a signal that ends when the window withdraws that load (a reload, an update, an uninstall, the window going), whether the plugin has a process to read data from, and the count of what it
   * asks of its runtime. Nothing once the window no longer has that load.
   */
  contributorOf(binding: ExtensionBinding): RuntimeScope | undefined {
    const source = this.#sources.get(binding.offer.slice(0, binding.offer.indexOf('/')));
    return source?.prepared && source.row.generation === binding.contributorGeneration
      ? {
          signal: source.life.signal,
          backend: source.row.backend,
          dev: source.row.dev,
          name: this.sourceName(source.row.id),
          calls: source.calls,
        }
      : undefined;
  }

  /** Read with subscribeCatalogue. The host can retain catalogs before a contributor's menu is opened. */
  actionProviders(): readonly ExtensionActionProvider[] {
    const providers: ExtensionActionProvider[] = [];
    for (const { row, life, prepared } of this.#sources.values()) {
      if (
        row.backend !== false &&
        !life.signal.aborted &&
        prepared?.edges.some(({ offer }) => offer.kind === 'menu' && offer.action.kind === 'action')
      ) {
        providers.push({ pluginID: row.id, generation: row.generation, signal: life.signal });
      }
    }

    return providers;
  }

  /** The named backend action comes from the installed contributor, never the owner placement. */
  backendActionOf(
    binding: ExtensionBinding,
  ):
    | {
        readonly pluginID: string;
        readonly id: string;
        readonly requires: ExtensionSource['requires'];
      }
    | undefined {
    const row = this.#cache.get(binding.point)?.rows.get(binding.offer);
    if (row?.binding !== binding) {
      return undefined;
    }

    const { declaration } = binding;
    if (declaration.kind !== 'menu' || declaration.action.kind !== 'action') {
      return undefined;
    }

    const { row: source, life } = row.peer.source;
    return source.backend === false || life.signal.aborted
      ? undefined
      : { pluginID: source.id, ...declaration.action, requires: source.requires };
  }

  /** What one plugin's code has asked of its runtime since this load of it began (`RuntimeCalls`): a live count that tells nobody when it moves, so the Extensions page shows it as of the last time it built its rows (it builds them again for every change it is told of), in the details of an extension's row. Nothing for a plugin that has no source. */
  backendCalls(id: string): Readonly<RuntimeCalls> | undefined {
    return this.#sources.get(id)?.calls;
  }

  /** The runtime told the window that a read failed for this contributor's view (`ExtensionView` tells it under the contributor's name): counted for the load the binding was issued from, if the window still has it. */
  countFailure(binding: ExtensionBinding): void {
    const calls = this.contributorOf(binding)?.calls;
    if (calls) {
      calls.failed++;
    }
  }

  point(point: string): readonly ExtensionBinding[] {
    return this.#snapshot(point).bindings;
  }

  /** A verified terminal can screen its owner before running an adapter. No session or resource data is consulted. */
  hasMenuBindings(owner: string, generation: string): boolean {
    const source = this.#sources.get(owner);
    return (
      source?.ordinaryReady === true &&
      source.row.generation === generation &&
      source.prepared?.points.some(
        ({ info }) =>
          isPlacementOf('menu', info.declaration.placement) &&
          this.#snapshot(info.point).bindings.length !== 0,
      ) === true
    );
  }

  /** A menu opening may ask its owner which local point it places. Watch that owner's menu points only until the opening retires. */
  subscribeMenuBindings(owner: string, generation: string, listener: () => void): () => void {
    const source = this.#sources.get(owner);
    const stops: Array<() => void> = [];
    if (source?.ordinaryReady && source.row.generation === generation && source.prepared) {
      for (const { info } of source.prepared.points) {
        if (isPlacementOf('menu', info.declaration.placement)) {
          stops.push(this.subscribePoint(info.point, listener));
        }
      }
    }

    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  }

  /** What is offered at the menu points an owner declares: what a list of its rows may be offered, before any row says which point it has. */
  menuBindings(owner: string, generation: string): readonly ExtensionBinding[] {
    const source = this.#sources.get(owner);
    return source?.ordinaryReady !== true || source.row.generation !== generation
      ? []
      : (source.prepared?.points.flatMap(({ info }) =>
          isPlacementOf('menu', info.declaration.placement)
            ? this.#snapshot(info.point).bindings
            : [],
        ) ?? []);
  }

  subscribePoint(point: string, listener: () => void): () => void {
    if (this.#disposed) {
      return () => undefined;
    }

    let listeners = this.#listeners.get(point);
    if (!listeners) {
      this.#listeners.set(point, (listeners = new Set()));
    }

    listeners.add(listener);
    this.#snapshot(point);
    this.#slotsChanged();
    return () => {
      listeners.delete(listener);
      if (!listeners.size && this.#listeners.get(point) === listeners) {
        this.#listeners.delete(point);
        if (!this.#points.has(point)) {
          this.#cache.delete(point);
        }
      }

      this.#slotsChanged();
    };
  }

  /**
   * Every point a running plugin declares and every offer bound to it, in the order the host takes them (ASCII order of the qualified IDs), each with the state it is in and, when it is not active, the sentence that says why; the offers bound to a point nobody
   * declares; and the plugins whose manifest was refused. It is made from the static index and the window's failures, runs, reads and imports nothing of a plugin, and is made when it is asked for (by the Extensions page) and never for a subscriber that does not ask.
   * The same object comes back until something in it changes (a time is nothing in it), so `subscribeCatalogue` and this are a store for `useSyncExternalStore`.
   */
  catalogue(): ExtensionCatalogue {
    if (this.#catalogue?.revision !== this.#revision) {
      this.#catalogue = { revision: this.#revision, value: this.#build() };
    }

    return this.#catalogue.value;
  }

  /** What is wrong with what plugins offer, from the index of sources and edges alone: no point is materialized and no placement is read. The Problems tool reads this, so that it costs nothing while nobody opens the Extensions page. */
  refusals(): ExtensionRefusals {
    if (this.#refusals?.revision !== this.#revision) {
      this.#refusals = {
        revision: this.#revision,
        value: {
          refusedSources: this.#perSource(refusalOf),
          refusedOffers: this.#refusedOffers(),
          newer: this.#perSource((source) => (source.row.dev ? leftOutOf(source) : undefined)),
        },
      };
    }

    return this.#refusals.value;
  }

  /** What a person calls an installed plugin that publishes extensions, as the inventory names it. Nothing for one that was given no name: its other name is the plugin list's. */
  sourceName(id: string): string | undefined {
    const name = this.#sources.get(id)?.row.name;
    return name === undefined ? undefined : said(name);
  }

  /** What the window knows of a plugin that publishes extensions, beyond its name: the token of this load and whether a dev server serves it. Nothing for one that has no source. */
  sourceInfo(id: string): SourceInfo | undefined {
    const source = this.#sources.get(id);
    return (
      source && {
        name: nameOf(source),
        ...(source.row.version ? { version: said(source.row.version) } : {}),
        generation: source.row.generation,
        dev: source.row.dev === true,
      }
    );
  }

  /** What the manifest of a source says it is drawn by. */
  sourceMark(id: string): SourceMark | undefined {
    return this.#sources.get(id)?.row.mark;
  }

  /** The host started with every extension turned off by `OMNIVIEW_DISABLE_UI_EXTENSIONS`, which wins over the switches: it publishes no source at all. */
  startupOverride(): boolean {
    return this.#startupOff;
  }

  setStartupOverride(on: boolean): void {
    if (!this.#disposed && this.#startupOff !== on) {
      this.#startupOff = on;
      this.#changed();
    }
  }

  /**
   * What a plugin lets others add to and what it adds to others, read from the manifest the window decoded: no module of the plugin is read or run, so it is there before anything of the plugin has been drawn. Nothing for a plugin with no source, or whose manifest is refused or not
   * read yet. The same object until something in the catalogue changes, so it is a store for `useSyncExternalStore` with `subscribeCatalogue`.
   */
  extensions(id: string): PluginExtensions | undefined {
    if (this.#extensionsRevision !== this.#revision) {
      this.#extensions.clear();
      this.#extensionsRevision = this.#revision;
    }

    if (!this.#extensions.has(id)) {
      this.#extensions.set(id, this.#describeSource(id));
    }

    return this.#extensions.get(id);
  }

  /** Told by the window from its inventory: the installed plugins that could publish extensions and are not running, each with the sentence that says why. They have no source, so the Extensions page lists them apart. */
  setNotRunning(plugins: readonly NotRunning[]): void {
    const next = this.#told(plugins);
    if (!this.#disposed && JSON.stringify(next) !== JSON.stringify(this.#notRunning)) {
      this.#notRunning = next;
      this.#changed();
    }
  }

  /** Told by the window from its inventory: the plugins that run and could publish extensions while the host was started with every extension off, which it does by publishing none of their manifests. Only `absence` says it (the Plugins page's card): the Extensions page says the override once, for every plugin. */
  setNotRead(plugins: readonly NotRunning[]): void {
    const next = this.#told(plugins);
    if (!this.#disposed && JSON.stringify(next) !== JSON.stringify(this.#notRead)) {
      this.#notRead = next;
      this.#changed();
    }
  }

  /** Told by the window from its inventory: every installed plugin that is on, and which of them run and publish nothing. Another of them that is not yet a source here is on its way; one that is not among them is off or not installed. */
  setListed(ids: readonly string[], silent: readonly string[] = []): void {
    const next = new Map(ids.map((id) => [id, false]));
    for (const id of silent) {
      next.set(id, true);
    }

    if (
      !this.#disposed &&
      (this.#listed === undefined ||
        next.size !== this.#listed.size ||
        [...next].some(([id, quiet]) => this.#listed!.get(id) !== quiet))
    ) {
      this.#listed = next;
      this.#changed();
    }
  }

  /** Nothing is said of a plugin until the window's list of plugins has been told here, or of one that runs and publishes nothing. */
  standing(id: string): Standing | undefined {
    const source = this.#sources.get(id);
    // A build that is still being read, after an update, a restart or a crash, and a plugin that is being updated: on its way, whatever the list says meanwhile.
    if (source !== undefined) {
      return source.pending === undefined ? 'ready' : 'starting';
    }

    if (this.#updating.has(id)) {
      return 'starting';
    }

    const absent = this.#notRunning.find((plugin) => plugin.id === id);
    if (absent !== undefined) {
      return absent.state ?? 'off';
    }

    const silent = this.#listed?.get(id);
    return this.#listed === undefined || silent === true
      ? undefined
      : silent === false
        ? 'starting'
        : 'off';
  }

  /** Why the window has no extensions of a plugin: its manifest was refused (the host's sentence), it is installed and not running, or it runs and the host reads none (started with every extension off). Nothing for a plugin that simply has none. The Plugins page says it where the plugin's extensions would be. */
  absence(id: string): string | undefined {
    const source = this.#sources.get(id);
    if (source?.refusal !== undefined) {
      return `Its extension manifest was refused: ${source.refusal}`;
    }

    return source?.prepared?.newer
      ? `Needs a newer Omniview. ${leftOutOf(source)!}`
      : [...this.#notRunning, ...this.#notRead].find((plugin) => plugin.id === id)?.sentence;
  }

  /**
   * The points the live pages of this window have placed or watch, with who fills each now: the answer of the placement that stands (the eligible bindings of every lease of the point, in host order), and nobody for a point that is watched and has none. A point that no running plugin
   * declares is not listed. Built when asked for: a window with nobody asking pays nothing for it.
   */
  slots(): readonly LiveSlot[] {
    const points = new Set([...this.#listeners.keys(), ...this.#placements.keys()]);
    const slots: LiveSlot[] = [];
    for (const point of [...points].sort()) {
      const published = this.#points.get(point);
      if (!published) {
        continue;
      }

      const seen = new Set<ExtensionBinding>();
      const filledBy: Array<LiveSlot['filledBy'][number]> = [];
      const leases = this.#placements.get(point);
      for (const lease of leases ?? []) {
        let eligible: readonly ExtensionBinding[] = NO_BINDINGS;
        try {
          eligible = this.eligible(lease.token);
        } catch {
          // A condition that cannot be read is no answer: the slot is listed with nobody in it.
        }

        for (const binding of eligible) {
          const contributor = this.#sources.get(pluginOf(binding.offer));
          if (!seen.has(binding) && !contributor?.builtin) {
            seen.add(binding);
            filledBy.push({
              offer: binding.offer,
              contributor: contributor ? nameOf(contributor) : said(pluginOf(binding.offer)),
              label: said(binding.declaration.label),
            });
          }
        }
      }

      let unfilled: string | undefined;
      for (const lease of filledBy.length ? [] : (leases ?? [])) {
        for (const row of this.#view(lease, this.#snapshot(point))) {
          if (row.peer.source.builtin) {
            continue;
          }

          // Offers are bound here and none is drawn. A connection that is still to answer, or could not be read, is said first, then what is not known, and a no last.
          if (unfilled === undefined || unfilled === 'away' || unfilled === 'unknown') {
            const why = this.#unshown(lease, row);
            if (
              why === 'unknown' ||
              why?.startsWith('[') === true ||
              why?.startsWith('!') === true
            ) {
              unfilled = why;
            } else {
              unfilled ??= 'away';
            }
          }
        }
      }

      const { declaration } = published.point.info;
      slots.push({
        point,
        owner: published.source.row.id,
        ownerName: nameOf(published.source),
        label: said(declaration.label),
        placement: declaration.placement,
        placed: leases !== undefined && leases.size > 0,
        filledBy,
        unfilled,
      });
    }

    return slots;
  }

  /** Called once, in a microtask, after the set of points the live pages watch or place may have changed, or who fills one. Nothing is kept or built for a window with no watcher. */
  subscribeSlots(listener: () => void): () => void {
    if (this.#disposed) {
      return () => undefined;
    }

    return addListener(this.#slotWatchers, listener);
  }

  subscribeLeaving(listener: (plugin: string) => void): () => void {
    return addListener(this.#leaving, listener);
  }

  /** Called once, in a microtask, after anything that `catalogue()` or `refusals()` show may have changed, and by no read. It builds nothing: read what you need then. */
  subscribeCatalogue(listener: () => void): () => void {
    if (this.#disposed) {
      return () => undefined;
    }

    return addListener(this.#watchers, listener);
  }

  /** The holder identifies one real outlet; a visit identifies one showing, not a URL. Pass undefined synchronously on hide. */
  setPlacement(
    holder: Record<string, unknown>,
    outlet: ExtensionOutlet | undefined,
  ): ExtensionPlacement | undefined {
    const old = this.#holders.get(holder);
    const owner = outlet && this.#snapshot(outlet.point).owner;
    const valid =
      owner &&
      outlet &&
      outlet.ready &&
      outlet.visible &&
      outlet.owner === owner.source.row.id &&
      outlet.placement === owner.point.info.declaration.placement &&
      typeof outlet.subject === 'string' &&
      outlet.subject !== '' &&
      typeof outlet.visit === 'object' &&
      outlet.visit !== null &&
      (outlet.connection === undefined ||
        (typeof outlet.connection === 'string' && outlet.connection !== '')) &&
      (PLACEMENTS[outlet.placement].scoped
        ? typeof outlet.scopeKey === 'string' &&
          outlet.scopeKey.length > 0 &&
          outlet.scopeKey.length <= 256
        : outlet.scopeKey === undefined);
    if (
      old &&
      valid &&
      old.owner === owner &&
      old.outlet.visit === outlet.visit &&
      old.outlet.subject === outlet.subject &&
      old.outlet.connection === outlet.connection &&
      old.outlet.scopeKey === outlet.scopeKey
    ) {
      old.outlet = { ...outlet };
      old.version++;
      for (const demand of [...old.demands.values()]) {
        if (!demand.token || demand.checking) {
          this.#cancel(demand);
        } else {
          this.#check(demand.token, true);
        } // Equal projected scalars on the same live incarnation preserve this demand.
      }

      this.#slotsChanged();
      return this.#holders.get(holder)?.token === old.token ? old.token : undefined;
    }

    const abort: AbortController[] = [];
    if (old) {
      this.#close(old, abort);
    }

    let token: ExtensionPlacement | undefined;
    if (valid && !this.#disposed) {
      token = Object.freeze({ point: outlet.point, generation: ++this.#serial });
      const lease: Lease = {
        token,
        holder,
        owner,
        outlet: { ...outlet },
        demands: new Map(),
        version: 0,
      };
      this.#leases.set(token, lease);
      this.#holders.set(holder, lease);
      let placements = this.#placements.get(token.point);
      if (!placements) {
        this.#placements.set(token.point, (placements = new Set()));
      }

      placements.add(lease);
      this.#slotsChanged();
    }

    for (const controller of abort) {
      controller.abort();
    }

    return this.#holders.get(holder)?.token === token ? token : undefined;
  }

  /** Whether the lease still stands: a token of one that ended answers nothing. */
  placed(token: ExtensionPlacement): boolean {
    return this.#leases.has(token);
  }

  endPlacement(token: ExtensionPlacement): void {
    const lease = this.#leases.get(token);
    if (!lease) {
      return;
    }

    const abort: AbortController[] = [];
    this.#close(lease, abort);
    for (const controller of abort) {
      controller.abort();
    }
  }

  /** `first`: offers that take their places before the others, as those on screen do (`lease.kept`). */
  eligible(
    token: ExtensionPlacement,
    menuScreen?: MenuScreen,
    first?: readonly string[],
  ): readonly ExtensionBinding[] {
    const lease = this.#leases.get(token);
    if (!lease || (menuScreen && !isPlacementOf('menu', lease.outlet.placement))) {
      return NO_BINDINGS;
    }

    if (first) {
      lease.kept = first;
    }

    const snapshot = this.#snapshot(token.point);
    const version = lease.version;
    const current = () =>
      this.#leases.get(token) === lease &&
      lease.version === version &&
      this.#cache.get(token.point) === snapshot;
    const shown = this.#select(lease, snapshot, menuScreen, current);
    if (
      shown &&
      (lease.outlet.placement === 'resource-section' || panelPlaced(lease.outlet.placement))
    ) {
      lease.kept = shown.map((row) => row.binding.offer);
    }

    return shown?.length ? Object.freeze(shown.map((row) => row.binding)) : NO_BINDINGS;
  }

  /** Why the tests of an offer keep it off a placement (`#unshown`); nothing where the offer is not there or is turned off. */
  unshown(token: ExtensionPlacement, offer: string): string | undefined {
    const lease = this.#leases.get(token);
    const row = lease && this.#snapshot(token.point).rows.get(offer);
    return row && !this.#hidden(lease, offer) ? this.#unshown(lease, row) : undefined;
  }

  /** Whether anything offered at a point could hold at an outlet: an offer that a `type` test already rules out there is not one. What a connection serves and what a resource is labelled are not asked. */
  mayHold(
    point: string,
    outlet: Pick<ExtensionOutlet, 'owner' | 'connection' | 'context'>,
  ): boolean {
    return this.#snapshot(point).list.some(
      ({ peer, rule }) => peer.edge.rules?.unshown(rule.when, outlet, this.#served) !== 'away',
    );
  }

  /** Whether a `type`, `label` or `serves` test of an offer already says no at an outlet that says less than a row's does, such as the type a whole list is of. */
  neverHolds(
    binding: ExtensionBinding,
    outlet: Pick<ExtensionOutlet, 'owner' | 'connection' | 'context'>,
  ): boolean {
    const row = this.#cache.get(binding.point)?.rows.get(binding.offer);
    return (
      row?.binding === binding &&
      row.peer.edge.rules?.unshown(row.rule.when, outlet, this.#served) === 'away'
    );
  }

  /**
   * What the condition of an offer says of an outlet by what the window holds. Nothing is asked for it, and nothing that held before counts: `undefined` where the window does not know, as of a link, which is read
   * for one object at a time.
   */
  answers(
    binding: ExtensionBinding,
    outlet: Pick<ExtensionOutlet, 'owner' | 'connection' | 'context'>,
  ): boolean | undefined {
    const row = this.#cache.get(binding.point)?.rows.get(binding.offer);
    if (row?.binding !== binding) {
      return undefined;
    }

    let all: true | undefined = true;
    for (const test of row.rule.when ?? []) {
      let answer: boolean | undefined;
      if (test.field !== undefined) {
        answer = matchesExtension({ ...row.rule, when: [test] }, outlet.context, () => true);
      } else if (test.linked === undefined) {
        answer = row.peer.edge.rules?.answers(test, outlet, this.#served);
      }

      if (answer === false) {
        return false;
      }

      all &&= answer;
    }

    return all;
  }

  /** What the host read of a wanted resource, where the window holds it. */
  heldReading(need: string): ShownReading | null | undefined {
    return this.#readings.get(need);
  }

  /** Whether the window knows what every running plugin offers: the switches are told and no manifest is still being read. */
  read(): boolean {
    return (
      this.#switches !== undefined &&
      ![...this.#sources.values()].some((source) => source.pending !== undefined)
    );
  }

  /** How often a person asked to have read again what could not be read, and how often the followers were to be loaded again for it. */
  retries(): number {
    return this.#retries;
  }

  loads(): number {
    return this.#loads;
  }

  /** The followers of what is asked of catalogs did not load: nothing asked of them is answered until a retry loads them. */
  servedUnloaded(): void {
    this.#unloaded = true;
    this.#slotsChanged();
  }

  retryServed(): void {
    this.#retries++;
    if (this.#unloaded) {
      this.#unloaded = false;
      this.#loads++;
    }

    this.#slotsChanged();
  }

  /** A menu rechecks its host destination and action screen at dispatch and settlement. Only a withdrawn view can refresh its projection. */
  beginDemand(
    token: ExtensionPlacement,
    binding: ExtensionBinding,
    qualification?: MenuScreen | ExtensionDemand,
  ): ExtensionDemand | undefined {
    const lease = this.#leases.get(token);
    const row = this.#cache.get(token.point)?.rows.get(binding.offer);
    const menuScreen = typeof qualification === 'function' ? qualification : undefined;
    const updatedView = typeof qualification === 'function' ? undefined : qualification;
    // A hidden offer is never a demand: nothing is retired, read or called for it.
    if (
      !lease ||
      row?.binding !== binding ||
      this.#hidden(lease, binding.offer) ||
      (menuScreen && !isPlacementOf('menu', lease.outlet.placement))
    ) {
      return undefined;
    }

    const kind = binding.declaration.kind === 'menu' ? binding.declaration.action.kind : undefined;
    if (kind === 'action' && !menuScreen) {
      return undefined;
    }

    const panel = panelPlaced(lease.outlet.placement);
    const update = updatedView && this.#updatedViews.get(updatedView);
    if (updatedView) {
      this.#updatedViews.delete(updatedView);
      if (
        !update ||
        updatedView.placement !== token ||
        updatedView.binding !== binding ||
        (!panel &&
          (update.visit !== this.#viewVisit ||
            this.#selectedView !== undefined ||
            (!update.committed && this.#foreground !== undefined)))
      ) {
        return undefined;
      }
    }

    const abort: AbortController[] = [];
    const previous = lease.demands.get(binding);
    if (previous) {
      this.#retire(previous, abort);
    }

    // A committed Body, command or backend action does not displace another foreground choice.
    const foreground = !panel && isForeground(binding.declaration) && !update?.committed;
    if (foreground && this.#foreground) {
      this.#retire(this.#foreground, abort);
    }

    const selected = !panel && binding.declaration.kind === 'view';
    if (selected && this.#selectedView) {
      this.#retire(this.#selectedView, abort);
    }

    const demand: Demand = {
      lease,
      row,
      menuScreen,
      controller: new AbortController(),
      checking: true,
    };
    lease.demands.set(binding, demand);
    if (foreground) {
      this.#foreground = demand;
    }

    if (selected) {
      this.#viewVisit++;
      this.#selectedView = demand;
    }

    // What an open panel reads links of is asked for from now: a closed one reads nothing (`linkedWants`).
    if (panel && linkedOfferOf(binding.declaration)) {
      this.#slotsChanged();
    }

    for (const controller of abort) {
      controller.abort();
    }

    const input = this.#project(demand);
    demand.checking = false;
    if (!input) {
      this.#cancel(demand);
      return undefined;
    }

    demand.token = Object.freeze({
      placement: token,
      binding,
      generation: ++this.#serial,
      input,
      signal: demand.controller.signal,
    });
    this.#demands.set(demand.token, demand);
    return demand.token;
  }

  /** A committed Body no longer loads on the foreground lane. A menu may run beside it without acquiring or retiring its mount/read. */
  viewCommitted(token: ExtensionDemand): void {
    const demand = this.#demands.get(token);
    if (demand && this.#selectedView === demand && this.#foreground === demand) {
      this.#foreground = undefined;
    }
  }

  /** Recheck before/after I/O, before dispatch and at display, for failures as well as successes. Abort cooperation is not required. */
  current(token: ExtensionDemand): boolean {
    return this.#check(token, false);
  }

  /**
   * Native confirmation binds the command to the live lease, not a route supplied by the contributor. A placement with a scope key of its own (a menu's) says the key of the lease. One without (the host's bars) is its own scope: the key is the placement, and the connection is the one
   * the offer was given, when it asked for one and the tab has one. The scope describes the choice to the person who is asked and authorises nothing.
   */
  commandScope(
    token: ExtensionDemand,
  ):
    | {
        readonly subject: string;
        readonly scopeKey: string;
        readonly connection?: string;
        readonly resource?: ExtensionOutlet['resource'];
      }
    | undefined {
    const demand = this.#demands.get(token);
    const outlet = demand?.lease.outlet;
    const declaration = demand?.row.binding.declaration;
    if (
      outlet === undefined ||
      declaration === undefined ||
      !placementTakes(outlet.placement, 'command') ||
      commandActionOf(declaration) === undefined ||
      !this.current(token)
    ) {
      return undefined;
    }

    const { subject, connection, scopeKey, resource } = outlet;
    if (!PLACEMENTS[outlet.placement].scoped) {
      const projected = token.input.connection;
      return {
        subject,
        scopeKey: outlet.placement,
        ...(typeof projected === 'string' ? { connection: projected } : {}),
      };
    }

    return scopeKey
      ? {
          subject,
          scopeKey,
          ...(connection === undefined ? {} : { connection }),
          ...(resource === undefined ? {} : { resource }),
        }
      : undefined;
  }

  /** The types that the linked conditions of a binding name, each with the plugin whose type it is when that is not the contributor: what an item that opens what is linked lists. */
  linkedKinds(
    binding: ExtensionBinding,
  ): ReadonlyArray<{ readonly kind: string; readonly of?: string | undefined }> {
    return (
      this.#cache
        .get(binding.point)
        ?.rows.get(binding.offer)
        ?.rule.when?.flatMap((test) =>
          test.linked === undefined ? [] : [{ kind: test.linked, of: test.of }],
        ) ?? []
    );
  }

  /** The one read each contributor to the placements of a visit asks of the page's subject (`wantsOf`). */
  linkedWants(visit: Record<string, unknown>): LinkedWant[] {
    const uses: LinkedUse[] = [];
    for (const lease of this.#leases.values()) {
      if (lease.outlet.visit !== visit) {
        continue;
      }

      for (const row of this.#snapshot(lease.token.point).list) {
        const { declaration } = row.binding;
        if (opensLinked(declaration)) {
          continue;
        }

        // A closed panel is told nothing, so nothing is read for it; what its conditions test is read, as its heading stands on the answer.
        const closed = panelPlaced(lease.outlet.placement) && !lease.demands.has(row.binding);
        uses.push({
          contributor: pluginOf(row.binding.offer),
          load: row.binding.contributorGeneration,
          linked: linkedOfferOf(declaration),
          closed,
          when: row.rule.when,
        });
      }
    }

    return wantsOf(uses);
  }

  /**
   * Says what the host read of a visit's subject for one contributor. The conditions on links of the placements of that visit are held to it from now on: an offer may come into a point or leave it, and a demand whose offer left is withdrawn.
   */
  setLinked(
    visit: Record<string, unknown>,
    contributor: string,
    load: string,
    answer: LinkedAnswer,
  ): void {
    let held = this.#linked.get(visit);
    if (!held) {
      this.#linked.set(visit, (held = new Map()));
    }

    // By load: an answer of a load that was replaced is no answer to the offers of the one that replaced it.
    const key = `${contributor}@${load}`;
    if (this.#disposed || held.get(key) === answer) {
      return;
    }

    held.set(key, answer);
    this.#reportRefused(visit, contributor, answer);

    this.#relinked(visit);
  }

  /** Withdraws what was read of a visit's subject, but of the loads of contributors that are still asked about (`kept`, as `<contributor>@<load>`). */
  clearLinked(visit: Record<string, unknown>, kept?: ReadonlySet<string>): void {
    const held = this.#linked.get(visit);
    let cleared = false;
    for (const key of held?.keys() ?? []) {
      if (!kept?.has(key)) {
        cleared = held!.delete(key) || cleared;
      }
    }

    if (cleared && !this.#disposed) {
      this.#relinked(visit);
    }
  }

  /** What the host read for the contributor of a binding in a visit, or nothing while it has not. */
  linkedAnswer(
    visit: Record<string, unknown>,
    binding: ExtensionBinding,
  ): LinkedAnswer | undefined {
    return this.#linked
      .get(visit)
      ?.get(`${pluginOf(binding.offer)}@${binding.contributorGeneration}`);
  }

  /** Calls `listener` when what the host read of a visit's links changes. */
  subscribeLinked(listener: () => void): () => void {
    return addListener(this.#linkedListeners, listener);
  }

  linkedOf(token: ExtensionDemand): LinkedAnswer | undefined {
    const demand = this.#demands.get(token);
    return demand && this.linkedAnswer(demand.lease.outlet.visit, token.binding);
  }

  endDemand(token: ExtensionDemand): void {
    const demand = this.#demands.get(token);
    if (demand) {
      this.#cancel(demand);
    }
  }

  /**
   * A chosen command STARTS when its code is about to be given the facts: from then on it depends on nothing it was chosen in. The menu may close; the page, the tab or the connection may change; the facts it asked for may change (a command may flip the very fact that gates its own offer).
   * Only its contributor's load ending (a reload, an update, an uninstall, the window going) and its offer being turned off, or every offer, stop it, which the answer's `signal` says; `end` is the run's own end. The demand is the choice and ends here, with the lease it came from.
   * Nothing when the choice no longer stands at this moment, or the load it was issued from is not the contributor's now.
   */
  beginRun(token: ExtensionDemand): ExtensionRun | undefined {
    const demand = this.#demands.get(token);
    const declaration = demand?.row.binding.declaration;
    if (!demand || declaration === undefined || commandActionOf(declaration) === undefined) {
      return undefined;
    }

    const scope = this.contributorOf(token.binding);
    if (!scope || scope.signal.aborted || !this.#check(token, false)) {
      return undefined;
    }

    const run = { offer: token.binding.offer, controller: new AbortController() };
    const stop = () => {
      run.controller.abort();
    };

    scope.signal.addEventListener('abort', stop, { once: true });
    this.#runs.add(run);
    this.#cancel(demand);
    return Object.freeze({
      signal: run.controller.signal,
      end: () => {
        scope.signal.removeEventListener('abort', stop);
        this.#runs.delete(run);
        run.controller.abort();
      },
    });
  }

  dispose(): void {
    this.#disposed = true;
    this.#clear(true);
    this.#arrangements.clear();
    this.#listeners.clear();
    this.#cache.clear();
    this.#stopDiagnostics();
    this.#watchers.clear();
    this.#slotWatchers.clear();
  }

  /** The page on screen, or none in a connection: a menu of its owner's points takes no newcomer once it is open, so what its offers ask of the page's connection is asked from now. */
  showPage(owner: string | undefined, connection: string | undefined): void {
    const page =
      owner === undefined || connection === undefined ? undefined : ([owner, connection] as const);
    if (String(page) !== String(this.#page)) {
      this.#page = page;
      this.#slotsChanged();
    }
  }

  /** How many offers the manifest of a plugin binds to a point, whatever a person turned off and whatever their conditions say now. */
  declaredAt(point: string, plugin: string): number {
    return (
      this.#sources.get(plugin)?.prepared?.edges.filter(({ edge }) => edge.target === point)
        .length ?? 0
    );
  }

  /** Counts what changed of the sources and what they offer. What was placed at an earlier count may not list what is offered now. */
  revision(): number {
    return this.#revision;
  }

  /**
   * Whether what an offer says at a page's resource is still awaited, so that its chosen tab keeps its place: it is at the point, and the page's answer is not all there (`pending`), or the host was not asked for a fact of it, or has not
   * answered a label or what the connection serves.
   */
  awaits(
    point: string,
    offer: string,
    { connection, resource }: Pick<DetailScope, 'connection' | 'resource'>,
    pending: boolean,
  ): boolean {
    const row = resource && this.#snapshot(point).rows.get(offer);
    if (!row) {
      return false;
    }

    const { plugin, key } = resource;
    const at = { owner: HOST_OWNER, connection, context: { plugin, connection, resourceKey: key } };
    return (
      pending ||
      this.#untold(row, plugin, key, JSON.stringify([plugin, connection, key])) ||
      !!row.peer.edge.rules?.neededBy(row.rule.when, at).some((need) => !this.#served.has(need))
    );
  }

  /** Whether the last read of a page's resource failed: what is awaited of it is not on its way, until a person has it read again (`retryServed`). */
  readFailed({ connection, resource }: Pick<DetailScope, 'connection' | 'resource'>): boolean {
    return (
      resource !== undefined &&
      this.#failedReads.has(JSON.stringify([resource.plugin, connection, resource.key]))
    );
  }

  /** Whether a read of a page's resource that a person asked for is under way. */
  readingAgain({ connection, resource }: Pick<DetailScope, 'connection' | 'resource'>): boolean {
    return (
      resource !== undefined &&
      this.#readingAgain.has(JSON.stringify([resource.plugin, connection, resource.key]))
    );
  }

  /** The sets of facts that a plugin in development publishes, for what its author is told of them: none of an installed one. */
  developedSets(plugin: string): readonly ExtensionFactSet[] {
    const source = this.#sources.get(plugin);
    return source?.row.dev === true && source.prepared
      ? [...source.prepared.facts.values()]
      : NO_SETS;
  }

  /** A page or a row stands at a resource, for the points of the host: the host is asked about it until what this answers is called. */
  want(need: string): () => void {
    this.#wants.set(need, (this.#wants.get(need) ?? 0) + 1);
    this.#slotsChanged();
    return () => {
      const left = this.#wants.get(need)! - 1;
      if (left) {
        this.#wants.set(need, left);
      } else {
        this.#wants.delete(need);
      }

      this.#slotsChanged();
    };
  }

  /** An offer in the window tests what its outlet is at, or a resource is wanted. `servedNeeds.ts`, which is loaded then, says what that asks of which connection. */
  asks(): boolean {
    return (
      this.#wants.size > 0 ||
      [...this.#edges.values()].some((offers) =>
        [...offers.values()].some((offered) => offered.edge.rules),
      )
    );
  }

  /** A resource shell is live, until what this answers is called: its menu asks as a page's does, and no page of its connection may be on screen. */
  readonly showShell = (owner: string, connection: string): (() => void) => {
    const shell = [owner, connection] as const;
    this.#shells.add(shell);
    this.#slotsChanged();
    return () => {
      this.#shells.delete(shell);
      this.#slotsChanged();
    };
  };

  /** What `servedNeeds.ts`, loaded only when an offer tests what its outlet is at, reads and says: the data stays here, what is made of it there. */
  asking(): Asking {
    return [
      this.#leases,
      this.#points,
      [this.#page, ...this.#shells],
      this.#served,
      (point) => this.#snapshot(point),
      (changed) => {
        this.#reanswer(changed);
      },
      this.#wants,
      this.#readings,
      this.#askedFacts,
      this.#failedReads,
      this.#readingAgain,
    ];
  }

  /** Asks the placements that an answer changed for, and tells their readers. */
  #reanswer(changed: (lease: Lease) => boolean, more: Iterable<() => void> = []): void {
    const notify = new Set<() => void>(more);
    for (const lease of [...this.#leases.values()]) {
      if (!changed(lease)) {
        continue;
      }

      lease.version++;
      for (const demand of [...lease.demands.values()]) {
        if (!demand.token || demand.checking) {
          this.#cancel(demand);
        } else {
          this.#check(demand.token, false);
        }
      }

      for (const listener of this.#listeners.get(lease.token.point) ?? []) {
        notify.add(listener);
      }
    }

    tell(notify);
    this.#slotsChanged();
  }

  #snapshot(point: string): PointSnapshot {
    const cached = this.#cache.get(point);
    if (cached) {
      return cached;
    }

    if (!this.#points.has(point) && !this.#listeners.has(point)) {
      return EMPTY_POINT;
    }

    const snapshot = this.#resolve(point, EMPTY_POINT);
    this.#cache.set(point, snapshot);
    return snapshot;
  }

  #relinked(visit: Record<string, unknown>): void {
    this.#reanswer((lease) => lease.outlet.visit === visit, this.#linkedListeners);
  }

  /**
   * An offer or a condition that names a type its contributor's plugin does not have is said to the person as any other fault of a contribution is; and so is one of whose types the page's plugin shares none with the contributor. An offer
   * that reads a shared type beside one that is not has no fault. Nothing is said of a plugin that the page is not of: the host answers it as it answers a type that is not shared. A later answer that says neither takes what was said.
   */
  #reportRefused(visit: Record<string, unknown>, contributor: string, answer: LinkedAnswer): void {
    const answered = (ask: { readonly id: string }) =>
      answer.state === 'ready' ? answer.asks.get(ask.id) : undefined;
    for (const lease of this.#leases.values()) {
      if (lease.outlet.visit !== visit) {
        continue;
      }

      for (const row of this.#snapshot(lease.token.point).list) {
        if (pluginOf(row.binding.offer) !== contributor) {
          continue;
        }

        const uses = {
          contributor,
          load: row.binding.contributorGeneration,
          linked: linkedOfferOf(row.binding.declaration),
          when: row.rule.when,
        };
        const asks = wantsOf([uses]).flatMap((want) => want.asks);
        const refused = asks
          .map((ask) => answered(ask)?.refused)
          .find((kind) => kind !== undefined);
        // The plugin of the page. A point of the host at a resource is owned by the host and is about the page's plugin.
        const owner = lease.outlet.owner === HOST_OWNER ? lease.outlet.subject : lease.outlet.owner;
        const none = asks.find(
          (ask) =>
            ask.of === owner && ask.kinds.every((kind) => answered(ask)?.notLent?.includes(kind)),
        );
        const unshared = none?.kinds[0];
        const why =
          refused !== undefined
            ? `${refused} is no type of ${contributor}: nothing is linked through it.`
            : unshared !== undefined
              ? `${this.sourceName(owner) ?? owner} does not share ${unshared}.`
              : undefined;
        if (why !== undefined) {
          this.#refused.add(row.binding);
          this.diagnostics.failed(row.binding, 'load', undefined, why);
        } else if (this.#refused.delete(row.binding)) {
          // The catalogue of the contributor was not whole, or has the type now.
          this.diagnostics.forget(row.binding);
        }
      }
    }
  }

  /** What a binding's condition asks, past the fields of its outlet: of its contributor's links, of the resource the outlet is at, and of what its connection serves. */
  #holds(lease: Lease, row: Row): Parameters<typeof matchesExtension>[3] {
    if (!row.rule.when?.some((test) => test.field === undefined)) {
      return undefined;
    }

    const weak = linkedOfferOf(row.binding.declaration)?.includeWeak === true;
    return (test) => {
      // A list is at no one resource: its rows are asked one by one (`contributedColumns.tsx`).
      if (test.label !== undefined && lease.outlet.placement === 'list-column') {
        return true;
      }

      if (test.linked !== undefined) {
        // An item that opens what is linked reads the links when its menu is shown, and lists nothing where there are none.
        return (
          opensLinked(row.binding.declaration) ||
          holdsLink(this.linkedAnswer(lease.outlet.visit, row.binding), test.linked, weak, test.of)
        );
      }

      return !!row.peer.edge.rules?.holds(test, lease.outlet, this.#served, lease);
    };
  }

  /** What `OutletTests.unshown` says of the offer's tests of the outlet, and `away` where a fact or a link rules it out whatever a connection says. */
  #unshown(lease: Lease, row: Row): string | undefined {
    const why = row.peer.edge.rules?.unshown(row.rule.when, lease.outlet, this.#served);
    if (why === 'unserved' || why === 'away') {
      return why;
    }

    const { plugin, connection, resourceKey } = (
      lease.outlet.owner === HOST_OWNER ? lease.outlet.context : {}
    ) as { readonly plugin?: string; readonly connection?: string; readonly resourceKey?: string };
    if (
      plugin &&
      connection &&
      resourceKey &&
      this.#untold(row, plugin, resourceKey, JSON.stringify([plugin, connection, resourceKey]))
    ) {
      return 'unknown';
    }

    const holds = this.#holds(lease, row);
    if (
      !matchesExtension(
        row.rule,
        lease.outlet.context,
        () => true,
        (test) => test.linked === undefined || holds!(test),
      )
    ) {
      return 'away';
    }

    return this.#unloaded && why?.startsWith('[') === true ? `!${why}` : why;
  }

  #check(token: ExtensionDemand, published: boolean): boolean {
    const demand = this.#demands.get(token);
    if (!demand || demand.checking) {
      return false;
    }

    demand.checking = true;
    const input = this.#project(demand);
    demand.checking = false;
    if (input && sameInput(input, token.input)) {
      return true;
    }

    // Only setPlacement published new owner data. A getter/proxy changing at display, role failure, or a withdrawn binding is not a retry.
    const changed = published && input !== undefined && token.binding.declaration.kind !== 'menu';
    if (changed && (demand === this.#selectedView || panelPlaced(demand.lease.outlet.placement))) {
      this.#updatedViews.set(token, {
        visit: this.#viewVisit,
        committed: demand !== this.#foreground,
      });
    }

    this.#cancel(demand, changed ? EXTENSION_INPUT_CHANGED : undefined);
    return false;
  }

  async #prepare(source: Source, manifest: string): Promise<void> {
    let prepared: PreparedSource | undefined;
    try {
      prepared = await prepareExtensionSource({
        id: source.row.id,
        generation: source.row.generation,
        manifest,
      });
    } catch (error) {
      source.refused = true;
      source.refusal =
        error instanceof Error ? error.message : 'Its extension manifest could not be read.';
      source.pending = undefined;
      this.#changed();
      return;
    }

    source.pending = undefined;
    if (this.#sources.get(source.row.id) !== source) {
      return;
    }

    // Refused while it was being read: the reading has ended all the same.
    if (source.refused) {
      this.#changed();
      return;
    }

    if (!prepared) {
      source.refusal = 'Not read yet. Omniview will try again.';
      this.#changed();
      return;
    }

    source.refusal = undefined;
    source.prepared = prepared;
    this.#refresh(this.#index(source, prepared));
    this.#changed();
  }

  /** Enters what a source declares and offers in the index of points and edges, and answers the points whose rows may have changed. */
  #index(source: Source, prepared: PreparedSource): Set<string> {
    const dirty = new Set<string>();
    this.#factUsers(source.row.id, prepared, dirty);
    for (const point of prepared.points) {
      dirty.add(point.info.point);
      this.#points.set(point.info.point, { point, source });
    }

    this.#enter(source, prepared.edges, dirty);
    return dirty;
  }

  #enter(source: Source, edges: readonly PreparedEdge[], dirty: Set<string>): void {
    for (const edge of edges) {
      dirty.add(edge.edge.target);
      let byOffer = this.#edges.get(edge.edge.target);
      if (!byOffer) {
        this.#edges.set(edge.edge.target, (byOffer = new Map()));
      }

      byOffer.set(edge.name, { edge, source });
    }
  }

  #unindex(edges: readonly PreparedEdge[], dirty: Set<string>): void {
    for (const { edge, name } of edges) {
      dirty.add(edge.target);
      const byOffer = this.#edges.get(edge.target)!;
      byOffer.delete(name);
      if (!byOffer.size) {
        this.#edges.delete(edge.target);
      }
    }
  }

  /** Withdraws every source the inventory lists, and the host's own too when the authority is going. */
  #clear(host: boolean): void {
    const dirty = new Set<string>();
    for (const [id, source] of this.#sources) {
      if (host || !source.builtin) {
        this.#withdraw(source, dirty);
        this.#sources.delete(id);
      }
    }

    this.#refresh(dirty);
    // What the window knew of the plugins it lists apart goes with what it knew of those that are read: a read that failed says nothing of either.
    this.#notRunning = [];
    this.#notRead = [];
    this.#changed();
  }

  #withdraw(source: Source, dirty: Set<string>): void {
    for (const leaving of this.#leaving) {
      // Whatever a listener does, what goes is taken away.
      try {
        leaving(source.row.id);
      } catch (error) {
        console.error('[extensions] a listener for a plugin that goes failed', error);
      }
    }

    this.#ending.push(source.life);

    if (!source.prepared) {
      return;
    }

    this.#factUsers(source.row.id, source.prepared, dirty);
    for (const point of source.prepared.points) {
      dirty.add(point.info.point);
      this.#points.delete(point.info.point);
    }

    this.#unindex(source.prepared.edges, dirty);
    source.prepared = undefined;
  }

  /** Marks the points where an offer names a set of facts of `owner`: what its load publishes decides whether the offer stands there. */
  #factUsers(owner: string, prepared: PreparedSource, dirty: Set<string>): void {
    if (prepared.facts.size === 0) {
      return;
    }

    for (const [point, byOffer] of this.#edges) {
      if (
        [...byOffer.values()].some(({ edge }) =>
          factsOf(edge.offer)?.protocol.startsWith(`${owner}/`),
        )
      ) {
        dirty.add(point);
      }
    }
  }

  /** Whether the plugin of a set of facts publishes under its id all that the offer's set asks: fields with their kinds, and types. True of an offer that names none. */
  #publishes({ offer, rules }: PreparedEdge): boolean {
    const set = factsOf(offer);
    if (!set) {
      return true;
    }

    const published = this.#sources.get(pluginOf(set.protocol))?.prepared?.facts.get(set.protocol);
    // A condition on the set's types came with the offer, and with it the rules.
    return published !== undefined && rules!.factSetFits(set, published);
  }

  /** Whether a fact that a row asks of a resource was not asked of the host when it last answered of it: what the reading lacks is then not known, and not absent. `need` is `[plugin, connection, key]` as text. */
  #untold(row: Row, plugin: string, key: string, need: string): boolean {
    if (!row.rule.facts) {
      return false;
    }

    const asked = this.#askedFacts.get(need);
    return asksOf(row.rule, plugin, addressOfKey(key), row.peer.edge.rules!.typeMatches).some(
      (name) => !asked?.has(name),
    );
  }

  #resolve(point: string, before: PointSnapshot): PointSnapshot {
    const declared = this.#points.get(point);
    const owner = declared?.source.ordinaryReady ? declared : undefined;
    const byOffer = this.#edges.get(point);
    const made: Array<readonly [string, Row]> = [];
    const taken = new Map<Source, number>();
    const limited = new Set<string>();
    const switches = this.#switches;
    if (owner && byOffer) {
      // Every edge a prepared contributor declares at this point that fits the owner's protocol, in ASCII order of the qualified offer ID, up to the placement's `edgeWindow` for each contributor. No predicate is evaluated here.
      const { edgeWindow } = PLACEMENTS[owner.point.info.declaration.placement].caps;
      for (const name of [...byOffer.keys()].sort()) {
        const peer = byOffer.get(name)!;
        // Turned off, or not known yet: never considered, so it takes no place of its contributor's window. No switch is for what the window itself offers.
        if (!peer.source.builtin && (!switches?.enabled || switches.disabled.has(name))) {
          continue;
        }

        const { info, protocol } = owner.point;
        const { offer, edge } = peer.edge;
        // The decoder holds a binding to a point of its own manifest to this; one to a point of another plugin is held to it here.
        if (
          peer.edge.protocol.key !== protocol.key ||
          (linkedOfferOf(offer) && !PLACEMENTS[owner.point.info.declaration.placement].linked)
        ) {
          continue;
        }

        if (!this.#publishes(peer.edge)) {
          continue; // What its owner does not give is not known, and nothing is drawn on what is not known.
        }

        const set = factsOf(offer);

        // The decoder and the exact protocol match already keep requests within the owner's fields; the filter is defence in depth.
        const effective = offer.requests.filter(
          (key) => Object.hasOwn(protocol.fields, key) || (set && Object.hasOwn(set.fields, key)),
        );
        if (
          edge.when?.some((test) => test.field !== undefined && !effective.includes(test.field))
        ) {
          continue;
        }

        // A contributor cannot fill the point: past its window an edge is never considered, whatever the others offer.
        const count = taken.get(peer.source) ?? 0;
        if (count === edgeWindow) {
          limited.add(name);
          continue;
        }

        taken.set(peer.source, count + 1);

        const previous = before.rows.get(name);
        if (previous?.owner === owner && previous.peer === peer) {
          made.push([name, previous]); // The same prepared owner and contributor give the same fields and read.
        } else {
          const fields = Object.freeze(effective);
          const generation = ++this.#serial;
          const { features, views } = peer.source.prepared!; // A contributor is an edge here only while its source is prepared.
          const binding: ExtensionBinding = Object.freeze({
            point,
            offer: name,
            ownerGeneration: info.sourceGeneration,
            contributorGeneration: peer.source.row.generation,
            viewExports: views,
            featureExports: features,
            generation,
            declaration: offer,
            placement: info.declaration.placement,
            fields,
          });
          made.push([
            name,
            { binding, owner, peer, rule: ruleOf(protocol, fields, offer, edge.when) },
          ]);
        }
      }
    }

    // The window took the first offers of each contributor in ASCII order; what is left is taken in the host's order, which gives an offer's hint its place before its ID.
    const rows = new Map<string, Row>(
      made.sort(([a, x], [b, y]) =>
        hostOrder(
          { id: a, hint: hintOf(x.peer.edge.offer) },
          { id: b, hint: hintOf(y.peer.edge.offer) },
        ),
      ),
    );

    if (
      before.declared === declared &&
      before.owner === owner &&
      rows.size === before.rows.size &&
      [...rows.values()].every((row, i) => row.binding === before.bindings[i])
    ) {
      return before;
    }

    const list = rows.size ? Object.freeze([...rows.values()]) : NO_ROWS;
    const bindings = rows.size ? Object.freeze(list.map((row) => row.binding)) : NO_BINDINGS;
    return { declared, owner, rows, bindings, list, limited };
  }

  #refresh(dirty: ReadonlySet<string>): void {
    const abort: AbortController[] = [];
    const checkVisibility: Demand[] = [];
    const notify = new Set<() => void>();
    const forgotten: ExtensionBinding[] = [];
    for (const point of dirty) {
      const before = this.#cache.get(point);
      if (!before) {
        continue;
      } // Never materialized. Index updates alone suffice until its first consumer.

      const next = this.#resolve(point, before);
      if (next === before) {
        continue;
      }

      this.#cache.set(point, next);
      for (const [offer, row] of before.rows) {
        if (next.rows.get(offer) !== row) {
          forgotten.push(row.binding);
        }
      }

      for (const lease of this.#placements.get(point) ?? []) {
        if (lease.owner !== next.owner) {
          this.#close(lease, abort);
        } else if (lease.demands.size) {
          // In the order this placement takes them, which is the person's where they arranged it: an earlier sibling is one that comes before in that order.
          const now = this.#view(lease, next);
          const was = this.#view(lease, before);
          for (const [binding, demand] of lease.demands) {
            if (next.rows.get(binding.offer) !== demand.row) {
              this.#retire(demand, abort);
            } else {
              const rank = now.indexOf(demand.row);
              if (
                rank >= PLACEMENTS[lease.outlet.placement].caps.surface &&
                now.some((candidate, index) => index < rank && candidate !== was[index])
              ) {
                checkVisibility.push(demand);
              }
            }
          }
        }
      }

      if (!next.declared && !this.#listeners.has(point)) {
        this.#cache.delete(point);
      }

      for (const listener of this.#listeners.get(point) ?? []) {
        notify.add(listener);
      }
    }

    // A newly eligible earlier sibling may have pushed a live choice past its surface cap. All point indexes already agree.
    for (const demand of checkVisibility) {
      if (demand.token && !demand.checking) {
        this.current(demand.token);
      }
    }

    // All affected rows and signals' authority are fenced before even the first reentrant abort listener or subscriber.
    for (const controller of abort) {
      controller.abort();
    }

    // The loads that ended come last: what ran for them is stopped once every demand bound to them is fenced.
    for (const life of this.#ending.splice(0)) {
      life.abort();
    }

    // What was recorded of a binding that is gone is dropped once every demand is fenced: a listener of the records must never come before the fence.
    for (const binding of forgotten) {
      this.diagnostics.forget(binding);
    }

    if (dirty.size) {
      this.#changed();
    }

    this.#slotsChanged();

    for (const listener of notify) {
      listener();
    }
  }

  #close(lease: Lease, abort: AbortController[]): void {
    this.#leases.delete(lease.token);
    this.#holders.delete(lease.holder);
    const placements = this.#placements.get(lease.token.point)!;
    placements.delete(lease);
    if (!placements.size) {
      this.#placements.delete(lease.token.point);
    }

    for (const demand of lease.demands.values()) {
      this.#retire(demand, abort);
    }

    this.#slotsChanged();
  }

  #project(demand: Demand): ExtensionInput | undefined {
    const { lease, row } = demand;
    const snapshot = this.#cache.get(lease.token.point);
    if (snapshot?.rows.get(row.binding.offer) !== row) {
      return undefined;
    }

    const version = lease.version;
    const current = () =>
      lease.demands.get(row.binding) === demand &&
      this.#leases.get(lease.token) === lease &&
      lease.version === version &&
      this.#cache.get(lease.token.point) === snapshot;
    if (!current()) {
      return undefined;
    }

    if (this.#hidden(lease, row.binding.offer)) {
      return undefined;
    }

    // Do not inspect a sibling's predicates unless they could put this selection beyond a cap.
    if (
      this.#crowdable(lease, this.#view(lease, snapshot), row) &&
      !this.#select(lease, snapshot, demand.menuScreen, current, row)?.includes(row)
    ) {
      return undefined;
    }

    const { menuScreen } = demand;
    return projectExtension(
      row.rule,
      lease.outlet.context,
      current,
      menuScreen && (() => accepted(row.binding, menuScreen)),
      this.#holds(lease, row),
    );
  }

  /**
   * The rows a placement shows, in the order it takes them (`view`): those whose conditions hold and that the menu's screen allows, at most the placement's `contributor` cap of each contributor and its `surface` cap in all. What the window itself offers counts toward neither. A sidebar draws each contributor's rows as a tree of its own, so its
   * `surface` cap is of contributors and not of rows. It stops after `stop` when only its fate is wanted,
   * and answers nothing once the placement is not current.
   */
  #select(
    lease: Lease,
    snapshot: PointSnapshot,
    menuScreen: MenuScreen | undefined,
    current: () => boolean,
    stop?: Row,
  ): Row[] | undefined {
    const { caps } = PLACEMENTS[lease.outlet.placement];
    const grouped = lease.outlet.placement === 'sidebar';
    const shown: Row[] = [];
    const taken = new Map<Source, number>();
    let placed = 0;
    for (const row of this.#view(lease, snapshot)) {
      const { source } = row.peer;
      if (!source.builtin && !grouped && placed === caps.surface) {
        continue;
      }

      if (
        matchesExtension(row.rule, lease.outlet.context, current, this.#holds(lease, row)) &&
        accepted(row.binding, menuScreen)
      ) {
        const count = taken.get(source) ?? 0;
        if (source.builtin) {
          shown.push(row);
        } else if (
          count < caps.contributor &&
          !(grouped && count === 0 && taken.size === caps.surface)
        ) {
          taken.set(source, count + 1);
          placed++;
          shown.push(row);
        }
      }

      if (!current()) {
        return undefined;
      }

      if (row === stop) {
        break;
      }
    }

    return shown;
  }

  /** How many rows of the same contributor come before this one. */
  #sourceRank(view: readonly Row[], row: Row): number {
    let rank = 0;
    for (const other of view) {
      if (other === row) {
        break;
      }

      if (other.peer.source === row.peer.source) {
        rank++;
      }
    }

    return rank;
  }

  /** Whether a cap could leave this row out of `view`: as many rows as the surface shows, or as many of its contributor as one contributor may show, come before it. Only then does what the siblings' conditions say matter. */
  #crowdable(lease: Lease, view: readonly Row[], row: Row): boolean {
    if (row.peer.source.builtin) {
      return false;
    }

    const { caps } = PLACEMENTS[lease.outlet.placement];
    const before = view.slice(0, view.indexOf(row)).filter((other) => !other.peer.source.builtin);
    const ahead =
      lease.outlet.placement === 'sidebar'
        ? new Set(
            before.map((other) => other.peer.source).filter((source) => source !== row.peer.source),
          ).size
        : before.length;
    return ahead >= caps.surface || this.#sourceRank(view, row) >= caps.contributor;
  }

  /**
   * The rows of a point as the placement of a lease takes them, in the order that every cap is counted in (`select`, `crowdable`, and the rechecks of `refresh` and `setArrangement`), so that what a placement lists and what it lets begin cannot disagree: the host's order, `list`, unless a person
   * arranged this place and the catalogue lets them (`arrangedView`). A hidden row is not in it. Made once for each snapshot and arrangement. The catalogue (`build`) is made for no one place and is never given a person's order.
   */
  #view(lease: Lease, snapshot: PointSnapshot): readonly Row[] {
    const { place, placement } = lease.outlet;
    const held = place === undefined ? undefined : this.#arrangements.get(place);
    // A card on screen is not replaced while it applies: what is shown comes first, then what may come, in the host's order.
    if (lease.kept?.length) {
      // One the person hid keeps no place and takes none: it makes room under the limit.
      const kept = lease.kept.flatMap((offer) => snapshot.rows.get(offer) ?? []);
      return [...kept, ...snapshot.list.filter((row) => !kept.includes(row))].filter(
        (row) => !this.#hidden(lease, row.binding.offer),
      );
    }

    if (!held) {
      return snapshot.list;
    }

    const flags = PLACEMENTS[placement];
    if (!flags.orderable && !flags.hideable) {
      return snapshot.list;
    }

    let view = held.views.get(snapshot);
    if (!view) {
      held.views.set(
        snapshot,
        (view = arrangedView(snapshot.list, (row) => row.binding.offer, held, flags)),
      );
    }

    return view;
  }

  /** Whether a person hid an offer where the placement of a lease is drawn, and the catalogue lets them hide it there. */
  #hidden(lease: Lease, offer: string): boolean {
    const { place, placement } = lease.outlet;
    return (
      place !== undefined &&
      PLACEMENTS[placement].hideable &&
      this.#arrangements.get(place)?.hidden.has(offer) === true
    );
  }

  /** The offers bound to a point, in the host's order: by the hint each gives, then by qualified ID. */
  #inHostOrder(edges: ReadonlyMap<string, Offered>): string[] {
    return [...edges.entries()]
      .sort(([a, x], [b, y]) =>
        hostOrder({ id: a, hint: hintOf(x.edge.offer) }, { id: b, hint: hintOf(y.edge.offer) }),
      )
      .map(([name]) => name);
  }

  /** The names of a binding that is still admitted, and nothing for one that is not: the late answer of a replaced load is nobody's. */
  #describe(binding: ExtensionBinding): ExtensionNames | undefined {
    const row = this.#cache.get(binding.point)?.rows.get(binding.offer);
    return row?.binding === binding
      ? {
          contributor: nameOf(row.peer.source),
          offer: said(binding.declaration.label),
          owner: nameOf(row.owner.source),
          point: said(row.owner.point.info.declaration.label),
          sidebar: row.owner.point.info.declaration.placement === 'sidebar',
        }
      : undefined;
  }

  /** What the catalogue or the refusals show has changed: whoever watches is told once, in a microtask, whatever was read meanwhile. */
  #changed(): void {
    this.#revision++;
    this.#schedule();
  }

  #schedule(): void {
    if (this.#scheduled || !this.#watchers.size) {
      return;
    }

    this.#scheduled = true;
    queueMicrotask(() => {
      this.#scheduled = false;
      if (!this.#disposed && this.#announced !== this.#revision) {
        this.#announced = this.#revision;
        tell(this.#watchers);
      }
    });
  }

  /** Whoever watches the live slots is told once, in a microtask, that they may have changed. A window with no watcher does one check of a set's size. */
  #slotsChanged(): void {
    if (this.#slotsScheduled || !this.#slotWatchers.size) {
      return;
    }

    this.#slotsScheduled = true;
    queueMicrotask(() => {
      this.#slotsScheduled = false;
      if (!this.#disposed) {
        tell(this.#slotWatchers);
      }
    });
  }

  /** The owner of a point and its label, as a person reads them: the declared ones, else the IDs. */
  #where(target: string): { readonly owner: string; readonly point: string } {
    const ownerId = pluginOf(target);
    const owner = this.#sources.get(ownerId);
    const declared = this.#points.get(target);
    return {
      owner: owner ? nameOf(owner) : said(ownerId),
      point: declared
        ? said(declared.point.info.declaration.label)
        : said(target.slice(ownerId.length + 1)),
    };
  }

  #describeSource(id: string): PluginExtensions | undefined {
    const source = this.#sources.get(id);
    const { prepared } = source ?? {};
    if (!source || !prepared) {
      return undefined;
    }

    const offers = contributedOffers(prepared).map((offer) => {
      const where = this.#where(offer.target);
      return { ...offer, ownerName: where.owner, pointLabel: where.point };
    });
    const { version } = source.row;
    // A set that is read for its types alone names no field.
    const words = (protocol: string, of: string, fields: Iterable<string>) => {
      const named = [...fields].sort().join(', ');

      return said(`${protocol.slice(protocol.indexOf('/') + 1)}${of}${named ? ` (${named})` : ''}`);
    };

    const shared = [...prepared.facts.values()].map((set) =>
      words(set.protocol, '', Object.keys(set.fields)),
    );
    const requested = new Map<string, Set<string>>();
    for (const { offer } of prepared.edges) {
      const set = factsOf(offer);
      if (set) {
        const fields = requested.get(set.protocol) ?? new Set();
        requested.set(set.protocol, fields);
        for (const name of offer.requests.filter((name) => Object.hasOwn(set.fields, name))) {
          fields.add(name);
        }
      }
    }

    const read = [...requested].map(([protocol, fields]) => {
      const owner = this.#sources.get(pluginOf(protocol));
      return words(protocol, ` of ${owner ? nameOf(owner) : pluginOf(protocol)}`, fields);
    });
    return {
      ...(version ? { version: said(version) } : {}),
      ...(shared.length + read.length > 0 ? { facts: { shared, read } } : {}),
      points: declaredPoints(prepared),
      offers,
    };
  }

  /** What the window tells of the plugins it lists apart (`setNotRunning`, `setNotRead`): the names through the host's text gate, and the sentence. */
  #told(plugins: readonly NotRunning[]): readonly NotRunning[] {
    return plugins.map((plugin) => ({
      id: plugin.id,
      name: said(plugin.name),
      ...(plugin.version ? { version: said(plugin.version) } : {}),
      sentence: plugin.sentence,
      ...(plugin.state === undefined ? {} : { state: plugin.state }),
    }));
  }

  #entry(
    point: string,
    offer: string,
    peer: Offered,
    state: ExtensionState,
    sentence: string,
    brief?: Brief,
    limited?: string,
  ): CatalogueEntry {
    const { version } = peer.source.row;
    const declared = peer.edge.offer;
    const action = actionOf(declared);
    // What decides whether it applies: its own condition and, where its contributor's limit can leave it out, that fewer than the limit of the offers before it hold.
    const when = [peer.edge.when, limited ?? ''].filter((part) => part !== '').join(' and ');
    const tests = conditionsOf(declared, peer.edge.edge.when) ?? [];
    const selectors = tests
      .flatMap((test) => [test.type ?? test.serves ?? []])
      .filter((named) => named.length > 0);
    const objectTypes = tests.flatMap((test) => test.type ?? []);
    const labels = (peer.edge.edge.when ?? []).flatMap((test) => test.label ?? []);
    const byName = (peer.edge.edge.when ?? []).flatMap((test) =>
      test.field === 'plugin' && 'equals' in test && typeof test.equals === 'string'
        ? [test.equals]
        : [],
    );
    const ofPlugins =
      byName.length > 0
        ? byName
        : [
            ...new Set(
              (peer.edge.edge.when ?? []).flatMap(
                (test) => test.serves?.map((selector) => selector.provider) ?? [],
              ),
            ),
          ];
    return {
      point,
      offer,
      label: said(declared.label),
      ...(version ? { version } : {}),
      ...(action ? { action } : {}),
      state,
      sentence,
      ...(brief === undefined ? {} : { brief }),
      ...(when === '' ? {} : { when }),
      ...(selectors.length === 0 ? {} : { selectors }),
      ...(labels.length === 0 ? {} : { labels }),
      ...(ofPlugins.length === 0 ? {} : { ofPlugins }),
      ...(objectTypes.length === 0 ? {} : { objectTypes }),
    };
  }

  /** Why an offer is not considered: a person turned it off, or all of them. Nothing for one that is on, and for every one while the switches are not known: no row of a plugin's offer is made then, and the catalogue lists none. */
  #off(offer: string): string | undefined {
    const switches = this.#switches;
    if (switches === undefined) {
      return undefined;
    }

    if (!switches.enabled) {
      return ALL_OFF;
    }

    return switches.disabled.has(offer) ? OFFER_OFF : undefined;
  }

  /** Why an offer cannot be used at a point whose owner declares another definition of its protocol, in the names of the plugins; nothing when it fits. */
  #mismatch(
    peer: Offered,
    published: Published,
  ): { readonly sentence: string; readonly brief: Brief } | undefined {
    const { offer } = peer.edge;
    const { declaration } = published.point.info;
    if (peer.edge.protocol.key === published.point.protocol.key) {
      const facts = this.#unpublished(peer);
      return facts?.state === 'refused' ? facts : undefined;
    }

    const contributor = nameOf(peer.source);
    const owner = nameOf(published.source);
    const who = `${contributor} › ${said(offer.label)}`;
    return offer.protocol === declaration.protocol
      ? {
          sentence: `${who} was built for a different definition of ${offer.protocol} than ${owner} declares. Rebuild ${contributor} against ${owner}'s current contract.`,
          brief: {
            problem: `It was built for a different definition of ${offer.protocol} than the owner declares.`,
            remedy: "Rebuild it against the owner's current contract.",
          },
        }
      : {
          sentence: `${who} was built for ${offer.protocol}; ${owner} now declares ${declaration.protocol}.`,
          brief: {
            problem: `It was built for ${offer.protocol}; the owner now declares ${declaration.protocol}.`,
          },
        };
  }

  /** Why the set of facts that an offer names is not one its owner gives; nothing where the offer names none or the owner publishes it. */
  #unpublished(
    peer: Offered,
  ):
    | { readonly state: 'refused' | 'waiting'; readonly sentence: string; readonly brief: Brief }
    | undefined {
    const set = factsOf(peer.edge.offer);
    if (!set || this.#publishes(peer.edge)) {
      return undefined;
    }

    const id = pluginOf(set.protocol);
    const source = this.#sources.get(id);
    const owner = source ? nameOf(source) : id;
    const contributor = nameOf(peer.source);
    const who = `${contributor} › ${said(peer.edge.offer.label)}`;
    const named = set.protocol.slice(0, set.protocol.indexOf('@') + 1);
    // Every major of the set that the owner publishes, the oldest first.
    const published = [...(source?.prepared?.facts.keys() ?? [])]
      .filter((protocol) => protocol.startsWith(named))
      .sort((a, b) => Number(a.slice(named.length)) - Number(b.slice(named.length)));
    if (published.length === 0) {
      const local = set.protocol.slice(id.length + 1);
      return {
        state: 'waiting',
        sentence: `${who} is waiting for ${owner} to publish ${local}.`,
        brief: { problem: `It is waiting for the owner to publish ${local}.` },
      };
    }

    if (published.includes(set.protocol)) {
      // The first field the owner's set has not, or has as another kind; with every field there, what is not covered is a type.
      const held = source!.prepared!.facts.get(set.protocol)!.fields;
      const lacking = Object.entries(set.fields).find(([name, kind]) => held[name] !== kind);
      const asked = lacking ? `the ${lacking[1]} fact ${lacking[0]}` : 'a type';
      return {
        state: 'refused',
        sentence: `${who} asks for ${asked} that ${set.protocol} of ${owner} does not have. Update ${owner}, or rebuild ${contributor} against its current contract.`,
        brief: {
          problem: `It asks for ${asked} that ${set.protocol} does not have.`,
          remedy: "Update the owner, or rebuild it against the owner's current contract.",
        },
      };
    }

    const now = published.join(' and ');
    return {
      state: 'refused',
      sentence: `${who} was built for ${set.protocol}; ${owner} now publishes ${now}.`,
      brief: { problem: `It was built for ${set.protocol}; the owner now publishes ${now}.` },
    };
  }

  /** What is said of each plugin that `of` says something of, in the order of the ids. */
  #perSource(of: (source: Source) => string | undefined): ReadonlyMap<string, string> {
    const said = new Map<string, string>();
    for (const id of [...this.#sources.keys()].sort()) {
      const sentence = of(this.#sources.get(id)!);
      if (sentence !== undefined) {
        said.set(id, sentence);
      }
    }

    return said;
  }

  #refusedOffers(): readonly CatalogueEntry[] {
    const refused: CatalogueEntry[] = [];
    for (const point of [...this.#points.keys()].sort()) {
      const published = this.#points.get(point)!;
      const edges = this.#edges.get(point) ?? new Map<string, Offered>();
      for (const name of this.#inHostOrder(edges)) {
        const peer = edges.get(name)!;
        const mismatch = this.#mismatch(peer, published);
        if (mismatch !== undefined && this.#off(name) === undefined) {
          refused.push(
            this.#entry(point, name, peer, 'refused', mismatch.sentence, mismatch.brief),
          );
        }
      }
    }

    return refused;
  }

  #build(): ExtensionCatalogue {
    const failures = this.diagnostics.getSnapshot().records;
    const points: CataloguePoint[] = [];
    for (const point of [...this.#points.keys()].sort()) {
      const published = this.#points.get(point)!;
      const { info, protocol } = published.point;
      const { declaration } = info;
      const snapshot = this.#snapshot(point);
      const owner = nameOf(published.source);
      const where = `${owner} › ${said(declaration.label)}`;
      const edges = this.#edges.get(point) ?? new Map<string, Offered>();
      const considered = new Map<Source, LimitOffered[]>();
      // The cards of a resource and the columns of a list are many plugins' at one place, so the limit of the whole place is said of them too.
      const placed: LimitOffered[] | undefined =
        declaration.placement === 'resource-section' ||
        panelPlaced(declaration.placement) ||
        declaration.placement === 'list-column'
          ? []
          : undefined;
      const entries: CatalogueEntry[] = [];
      // The host's order and no one person's: the catalogue is made for no one place.
      for (const name of this.#inHostOrder(edges)) {
        const peer = edges.get(name)!;
        if (peer.source.builtin) {
          continue; // The window's own: the catalogue is of what plugins add.
        }

        const contributor = nameOf(peer.source);
        const who = `${contributor} › ${said(peer.edge.offer.label)}`;
        const row = snapshot.rows.get(name);
        let state: ExtensionState = 'active';
        const mismatch = this.#mismatch(peer, published);
        let sentence = mismatch?.sentence ?? '';
        let brief = mismatch?.brief;
        let limited: string | undefined;
        const off = this.#off(name);
        if (off !== undefined) {
          state = 'off';
          sentence = off;
          brief = undefined;
        } else if (sentence !== '') {
          state = 'refused';
        } else if (!snapshot.owner) {
          state = 'waiting';
          sentence = `${who} is waiting for ${owner} to finish loading its pages.`;
          brief = { problem: 'It is waiting for the owner to finish loading its pages.' };
        } else if (snapshot.limited.has(name)) {
          state = 'over';
          const { edgeWindow } = PLACEMENTS[declaration.placement].caps;
          sentence = `${who} is not looked at in ${where}: ${contributor} offers more than ${String(edgeWindow)} there, and only the first ${String(edgeWindow)} count.`;
          brief = {
            problem: `It is not looked at: it offers more than ${String(edgeWindow)} there, and only the first ${String(edgeWindow)} count.`,
          };
        } else if (row === undefined) {
          const facts = this.#unpublished(peer);
          if (!facts) {
            continue; // The owner's own rules left it out: nothing is said of it.
          }

          ({ state, sentence, brief } = facts);
        } else {
          // The limit leaves an offer out wherever as many offers of its contributor as it allows come before it and hold there (`crowdOf`): never shown when they hold wherever it does, whatever its own condition, and else only where enough of them hold, which the catalogue, made for no one place, says as a condition.
          const limit = PLACEMENTS[declaration.placement].caps.contributor;
          const { offer } = peer.edge;
          const here: LimitOffered = {
            id: name.slice(name.indexOf('/') + 1),
            label: said(offer.label),
            when: conditionsOf(offer, peer.edge.edge.when),
            sure:
              offer.kind !== 'menu' ||
              (offer.action.kind !== 'openView' && offer.action.kind !== 'action'),
          };
          let earlier = considered.get(peer.source);
          if (!earlier) {
            considered.set(peer.source, (earlier = []));
          }

          const crowd = crowdOf(limit, earlier, here);
          earlier.push(here);
          // A card that its plugin's limit always leaves out takes no place from another's.
          const { surface } = PLACEMENTS[declaration.placement].caps;
          const full = placed && !crowd?.always ? crowdOf(surface, placed, here) : undefined;
          if (!crowd?.always) {
            placed?.push(here);
          }

          const failure = failures.get(recordKey({ point, offer: name }))?.failure;
          if (crowd?.always) {
            const first = namesOf(crowd.among);
            state = 'over';
            sentence = `${who} is not shown in ${where}: ${contributor} can show at most ${String(limit)} of its offers there at a time, and ${first} come before it and apply wherever it does.`;
            brief = {
              problem: `It is not shown: it can show at most ${String(limit)} of its offers there at a time, and ${first} come before it and apply wherever it does.`,
            };
          } else if (full?.always) {
            const first = namesOf(full.among);
            state = 'over';
            sentence = `${who} is not shown in ${where}: a page shows at most ${String(surface)} there, and ${first} come before it and apply wherever it does.`;
            brief = {
              problem: `It is not shown: a page shows at most ${String(surface)} there, and ${first} come before it and apply wherever it does.`,
            };
          } else if (failure) {
            state = 'failed';
            sentence = failure.sentence;
            brief = { problem: `It failed: ${failure.message}` };
          } else if (
            (declaration.placement === 'resource-section' || panelPlaced(declaration.placement)) &&
            here.when?.length &&
            (edges.size > surface ||
              [...edges.values()].filter((other) => other.source === peer.source).length > limit)
          ) {
            // It can come to apply once the page is full, and a card on screen keeps its place.
            limited = `the page has room when it comes to apply: a page shows at most ${String(surface)} cards, ${String(limit)} of one plugin, and keeps those on screen`;
          } else if (crowd) {
            limited = `fewer than ${String(limit)} of the offers of its plugin before it apply`;
          } else if (full) {
            limited = `fewer than ${String(surface)} of the offers before it apply`;
          }
        }

        entries.push(this.#entry(point, name, peer, state, sentence, brief, limited));
      }

      points.push({
        point,
        owner: published.source.row.id,
        ...(published.source.row.version ? { version: published.source.row.version } : {}),
        label: said(declaration.label),
        placement: declaration.placement,
        protocol: declaration.protocol,
        fields: Object.keys(protocol.fields).sort(),
        entries,
      });
    }

    const waiting: CatalogueEntry[] = [];
    for (const point of [...this.#edges.keys()].sort()) {
      if (this.#points.has(point)) {
        continue;
      }

      const ownerId = point.slice(0, point.indexOf('/'));
      const owner = this.#sources.get(ownerId);
      const edges = this.#edges.get(point)!;
      for (const name of this.#inHostOrder(edges)) {
        const peer = edges.get(name)!;
        const off = this.#off(name);
        if (off !== undefined) {
          waiting.push(this.#entry(point, name, peer, 'off', off));
          continue;
        }

        const local = point.slice(ownerId.length + 1);
        const ownerName = owner ? nameOf(owner) : ownerId;
        const lost = owner?.prepared?.newer?.points.has(point);
        const who = `${nameOf(peer.source)} › ${said(peer.edge.offer.label)}`;
        // An owner that is here and read, and declares no such point, promises none: a point that was removed does not come back with a wait.
        if (owner?.prepared !== undefined && !lost) {
          waiting.push(
            this.#entry(
              point,
              name,
              peer,
              'waiting',
              `${who} was built for ${local}, which ${ownerName} does not declare.`,
              {
                problem: `The owner does not declare ${local}.`,
                remedy: 'Update the owner or the extension: they were made for different versions.',
              },
            ),
          );
          continue;
        }

        const what = lost
          ? `a newer Omniview to read ${local} of ${ownerName}`
          : `${ownerName} to declare ${local}`;
        const problem = `It is waiting for ${lost ? what : `the owner to declare ${local}`}.`;
        waiting.push(
          this.#entry(point, name, peer, 'waiting', `${who} is waiting for ${what}.`, { problem }),
        );
      }
    }

    return {
      points,
      waiting,
      refusedSources: this.#perSource(refusalOf),
      newer: this.#perSource(leftOutOf),
      notRunning: this.#notRunning,
    };
  }

  #retire(demand: Demand, abort: AbortController[]): void {
    if (demand.lease.demands.get(demand.row.binding) !== demand) {
      return;
    }

    demand.lease.demands.delete(demand.row.binding);
    if (
      panelPlaced(demand.lease.outlet.placement) &&
      linkedOfferOf(demand.row.binding.declaration)
    ) {
      this.#slotsChanged();
    }

    if (this.#foreground === demand) {
      this.#foreground = undefined;
    }

    if (this.#selectedView === demand) {
      this.#selectedView = undefined;
    }

    if (demand.token) {
      this.#demands.delete(demand.token);
    }

    abort.push(demand.controller);
  }

  #cancel(demand: Demand, reason?: symbol): void {
    const abort: AbortController[] = [];
    this.#retire(demand, abort);
    for (const controller of abort) {
      controller.abort(reason);
    }
  }
}
