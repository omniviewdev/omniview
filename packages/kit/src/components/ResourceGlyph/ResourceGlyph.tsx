import {
  createContext,
  memo,
  useCallback,
  useContext,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { BrandMark } from '../BrandMark/BrandMark';
import { isBrandMarkId } from '../BrandMark/marks';
import type { IconName } from '../Icon';
import {
  KindTile,
  type KindTileProps,
  type KindTileSize,
  type KindTileTone,
  type TilePlate,
  type TileVisual,
} from '../KindTile';

/**
 * Where resolved visuals come from: the host's store, by key (`res:…`, `type:…`, `conn:…`, `folder:…`). The kit reads it and knows nothing of
 * how it is filled. `get` answers the same object until the key's visual changes, and `subscribe` calls the listener after it did.
 */
export type VisualSource = {
  get(key: string): TileVisual | undefined;
  subscribe(key: string, listener: () => void): () => void;
};

export type VisualSourceProviderProps = {
  readonly source: VisualSource;
  readonly children?: ReactNode;
};

const VisualSourceContext = createContext<VisualSource | undefined>(undefined);

/** Gives every `ResourceGlyph` below it the window's visuals. Without one, a glyph draws its fallback. */
export function VisualSourceProvider({ source, children }: VisualSourceProviderProps) {
  return <VisualSourceContext.Provider value={source}>{children}</VisualSourceContext.Provider>;
}

/** The resource a badge stands for, and the glyph it shows when nothing is resolved for it. */
export type ResourceGlyphBadge = {
  readonly visual?: string | undefined;
  readonly type?: string | undefined;
  readonly fallback: IconName;
};

export type ResourceGlyphProps = {
  /** The object's key: its own visual, when the host resolved one. */
  readonly visual?: string | undefined;
  /** The key of its type: the default when the object has none. */
  readonly type?: string | undefined;
  /** The glyph when neither key resolves. */
  readonly fallback: IconName;
  /** The id of the brand the object belongs to (`BRAND_MARK_IDS`): its mark is drawn in place of `fallback` when neither key resolves, so what the person or a pack chose for the object still wins. An id the kit has no mark for is no brand. */
  readonly brand?: string | undefined;
  readonly tone?: KindTileTone | undefined;
  readonly size?: KindTileSize | undefined;
  /** The words already beside the glyph (the name, the kind). A resolved identity is announced only when they do not say it. */
  readonly label?: string | undefined;
  /** The glyph only decorates the words beside it: no resolved identity is announced. */
  readonly decorative?: boolean | undefined;
  /**
   * Nothing is marked on a tile of 16: nobody reads it there. The glyph (the default of `type`, else `fallback`) stays as a mark in the corner once the object's own visual takes its place. Give it where the glyph says what the words beside it do not: an upgrade, the type of a thing among others. A
   * `badge` is drawn in its place. `accent` and `danger` say what the page does with the object, as an upgrade or an uninstall: `fallback` on a filled round plate in the accent or the error colour.
   */
  readonly marked?: boolean | TilePlate | undefined;
  /** Another object's visual in the corner: the resource a tool's session belongs to. */
  readonly badge?: ResourceGlyphBadge | undefined;
} & DataAttributes;

const noop = (): undefined => undefined;

/** A visual that somebody chose: the default the host made for a connection (`auto`) is `Avatar`'s to draw, and to any other part it is nothing. */
export const chosenVisual = (visual: TileVisual | undefined): TileVisual | undefined =>
  visual?.auto === true ? undefined : visual;

const ownOf = (
  source: VisualSource,
  key: string | undefined,
  withAuto: boolean,
): TileVisual | undefined => {
  const own = key ? source.get(key) : undefined;
  return withAuto ? own : chosenVisual(own);
};

/** The key's visual, else the type's: one subscription for both keys, and a re-render only when either changes. */
function useResolved(
  source: VisualSource | undefined,
  key: string | undefined,
  typeKey: string | undefined,
  /** Reads the default the host made for a connection too. */
  withAuto = false,
): TileVisual | undefined {
  const subscribe = useCallback(
    (listener: () => void) => {
      if (source === undefined) {
        return noop;
      }

      const stopOwn = key ? source.subscribe(key, listener) : undefined;
      const stopType = typeKey ? source.subscribe(typeKey, listener) : undefined;
      return () => {
        stopOwn?.();
        stopType?.();
      };
    },
    [source, key, typeKey],
  );
  const get = useCallback(
    () =>
      source === undefined
        ? undefined
        : (ownOf(source, key, withAuto) ?? (typeKey ? source.get(typeKey) : undefined)),
    [source, key, typeKey, withAuto],
  );
  return useSyncExternalStore(subscribe, get, get);
}

/** What the store holds for the key, whoever made it: `Avatar` draws the default of a connection too. Kit-internal. */
export function useStoredVisual(key: string | undefined): TileVisual | undefined {
  return useResolved(useContext(VisualSourceContext), key, undefined, true);
}

/**
 * The visual the nearest `VisualSourceProvider` holds for `key`, else for `typeKey`; undefined, with no subscription, where there is none. Kit-internal (not exported from the package): the parts that draw a visual in a face of
 * their own, as `Avatar` does, read it here, so every part follows a key alike.
 */
export function useResolvedVisual(
  key: string | undefined,
  typeKey?: string,
): TileVisual | undefined {
  return useResolved(useContext(VisualSourceContext), key, typeKey);
}

/** The source of the nearest `VisualSourceProvider`, or none. Kit-internal (not exported from the package): a part that resolves many keys at once (`GraphCanvas`, for its nodes) subscribes to them itself, through this. */
export function useVisualSource(): VisualSource | undefined {
  return useContext(VisualSourceContext);
}

/** Whether `own` draws something else than `kind`, the default of the type: a visual that only sets a colour or an identity leaves the glyph where it is. */
const replaces = (own: TileVisual | undefined, kind: TileVisual | undefined): boolean =>
  own !== undefined &&
  own !== kind &&
  (own.src !== undefined || own.icon !== undefined) &&
  (own.src !== kind?.src || own.icon !== kind?.icon);

/** Words for comparison: lower case, every run of what is not a letter or a digit one space, padded so a match is whole words. */
const words = (text: string): string =>
  ` ${text
    .toLowerCase()
    .replaceAll(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()} `;

function spoken(identity: string | undefined, label: string | undefined): string | undefined {
  const name = identity?.trim();
  if (!name) {
    return undefined;
  }

  return label !== undefined && words(label).includes(words(name)) ? undefined : name;
}

function Badged({
  source,
  badge,
  plate,
  ...tile
}: Omit<KindTileProps, 'badge'> & {
  readonly source: VisualSource | undefined;
  readonly badge: ResourceGlyphBadge;
  readonly plate: TilePlate | undefined;
}) {
  const own = useResolved(source, badge.visual, badge.type);
  // A plate holds the page's own glyph.
  const resolved = plate === undefined ? own : undefined;
  return (
    <KindTile
      {...dataAttributes(tile)}
      icon={tile.icon}
      tone={tile.tone}
      size={tile.size}
      visual={tile.visual}
      visualLabel={tile.visualLabel}
      badge={{ ...resolved, fallback: badge.fallback, plate }}
    />
  );
}

function Glyph({
  visual,
  type,
  fallback,
  brand,
  tone,
  size,
  label,
  decorative,
  marked,
  badge: given,
  ...rest
}: ResourceGlyphProps) {
  const source = useContext(VisualSourceContext);
  const resolved = useResolved(source, visual, type);
  const badge =
    given ??
    (marked && size !== 16 && visual && replaces(resolved, type ? source?.get(type) : undefined)
      ? { type, fallback }
      : undefined);
  const plate = given === undefined && typeof marked === 'string' ? marked : undefined;
  const visualLabel = decorative ? undefined : spoken(resolved?.identity, label);
  if (resolved === undefined && badge === undefined && size !== 32 && isBrandMarkId(brand)) {
    return (
      <BrandMark {...dataAttributes(rest)} brand={brand} icon={fallback} tone={tone} size={size} />
    );
  }

  return badge === undefined ? (
    <KindTile
      {...dataAttributes(rest)}
      icon={fallback}
      tone={tone}
      size={size}
      visual={resolved}
      visualLabel={visualLabel}
    />
  ) : (
    <Badged
      {...dataAttributes(rest)}
      source={source}
      icon={fallback}
      tone={tone}
      size={size}
      visual={resolved}
      visualLabel={visualLabel}
      badge={badge}
      plate={plate}
    />
  );
}

function sameProps(previous: ResourceGlyphProps, next: ResourceGlyphProps): boolean {
  for (const key in next) {
    if (
      key !== 'badge' &&
      !Object.is(previous[key as keyof ResourceGlyphProps], next[key as keyof ResourceGlyphProps])
    ) {
      return false;
    }
  }

  for (const key in previous) {
    if (!(key in next)) {
      return false;
    }
  }

  const before = previous.badge;
  const after = next.badge;
  return (
    before === after ||
    (before !== undefined &&
      after !== undefined &&
      before.visual === after.visual &&
      before.type === after.type &&
      before.fallback === after.fallback)
  );
}

/**
 * A resource's glyph: the visual the host resolved for `visual`, else the default of `type`, else the mark of `brand`, else `fallback`, in a `KindTile`, with another
 * resource's glyph as a corner badge when `badge` is given, or what it would draw itself without the object's own visual when it is `marked`. It subscribes to its keys alone, through the nearest `VisualSourceProvider`, and
 * re-renders only when one of them changes or a prop does (a badge given inline compares by its members). Props are closed; `data-*` passes through.
 * @category Icons & identity
 * @icon package
 */
export const ResourceGlyph = memo(Glyph, sameProps);
