import { useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon, isIconName, type IconName, type IconSize } from '../Icon';
import { useThemeScheme } from '../../theme/ThemeProvider';
import styles from './KindTile.module.css';

/** The colour of the glyph: the icon role, or one of the brand hues of the design (13 GL1; the seven hues of the token scale). */
export type KindTileTone =
  | 'neutral'
  | 'orange'
  | 'green'
  | 'blue'
  | 'purple'
  | 'pink'
  | 'red'
  | 'teal';

const TONES: Readonly<Record<KindTileTone, true>> = {
  neutral: true,
  orange: true,
  green: true,
  blue: true,
  purple: true,
  pink: true,
  red: true,
  teal: true,
};

/** Whether a name that came from outside (a plugin's contribution) is one of the tile's tones: checked before it is drawn, as `isIconName` checks a glyph. */
export const isKindTileTone = (name: string): name is KindTileTone => Object.hasOwn(TONES, name);

/** The box in pixels: 20 beside a name in a list, 16 in a dense tree, 24 in a card, 32 beside the two lines of a page header. The glyph inside is 16 px in the first two, 20 in the third and 24 in the last. */
export type KindTileSize = 16 | 20 | 24 | 32;
/** How a visual's image is drawn: a monochrome glyph tinted by the tone (`mask`), or full-colour artwork (`image`). */
export type TileVisualMode = 'mask' | 'image';

/** An optional visual for one object. Absent properties leave the kind's glyph and tone in place. */
export type TileVisual = {
  /** A registered glyph. An unknown glyph leaves the kind's glyph in place. */
  readonly icon?: string | undefined;
  /** An image in place of the glyph: a path on the window's own origin (`/…`), never a remote or data URL. A failed image falls back to the glyph. */
  readonly src?: string | undefined;
  /** Default: `image`. */
  readonly mode?: TileVisualMode | undefined;
  readonly tone?: KindTileTone | undefined;
  /** The resolved identity, if known. The surface decides whether its own text already says it. */
  readonly identity?: string | undefined;
  /** The one or two letters of a connection. `Avatar` alone draws them. */
  readonly letters?: string | undefined;
  /** The host made it for a connection of which nobody chose anything. `Avatar` alone draws it: any other part draws what it would with no visual. */
  readonly auto?: boolean | undefined;
};

/** A mark in the tile's corner (another object's visual: the resource a terminal is attached to), over its own fallback glyph. */
export type TileBadge = TileVisual & {
  readonly fallback: IconName;
  /** A filled round plate in this colour under the glyph: what the page does with the object. */
  readonly plate?: TilePlate | undefined;
};

/** The colour of a plate: the accent, or the error colour for what removes the object. */
export type TilePlate = 'accent' | 'danger';

export type KindTileProps = {
  /** The glyph of the kind, from the registry. The mapping from a kind to its glyph and tone is the caller's data: the kit knows no kind. */
  readonly icon: IconName;
  readonly tone?: KindTileTone | undefined;
  readonly size?: KindTileSize | undefined;
  readonly visual?: TileVisual | undefined;
  /** A screen-reader equivalent for a resolved identity not already named by adjacent text. */
  readonly visualLabel?: string | undefined;
  /** In the bottom-right corner, ringed by the surface colour: 10 px, and 14 px on a tile of 24 or 32; on a `plate` 14, 18 and 20 px on a tile of 20, 24 and 32. It covers the glyph's corner and changes nothing of the tile's box. */
  readonly badge?: TileBadge | undefined;
} & DataAttributes;

/** A same-origin path, and nothing that could end `url("…")` early. */
const LOCAL_SOURCE = /^\/(?!\/)[^"'()\\\s]*$/u;

/** A visual's `src` a part may draw. Kit-internal (not exported from the package): every part that draws a visual's image checks it here. */
export function isLocalSource(src: unknown): src is string {
  return typeof src === 'string' && LOCAL_SOURCE.test(src);
}

/**
 * The address a part asks for a picture at. An address that ends `scheme=auto` (a parameter of its query) says that the server has the picture for a light theme and for a dark one: it is asked for in the scheme of the app's theme.
 * An `<img>` of an SVG that asks `prefers-color-scheme` would answer the system's by itself (WebKit does, whatever `color-scheme` the element has). Kit-internal.
 */
export function useSchemedSource(src: string | undefined): string | undefined {
  const scheme = useThemeScheme();
  // What a plugin hands over may be no text: it is checked before it is read as one, and is left for the part to refuse.
  return scheme !== undefined && isLocalSource(src) && src.endsWith('scheme=auto')
    ? src.slice(0, -'auto'.length) + scheme
    : src;
}

function Picture({
  src,
  fallback,
  size,
}: {
  readonly src: string;
  readonly fallback: IconName;
  readonly size: IconSize;
}) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return <Icon name={fallback} size={size} />;
  }

  // Decoded as it is painted: with `async`, WebKit paints nothing first for a picture it has and has not decoded, so the tile blanks for one paint. The stored pictures are at most 64 px a side.
  return (
    <img
      className={styles.image}
      src={src}
      alt=""
      width={size}
      height={size}
      decoding="sync"
      draggable={false}
      onError={() => {
        setFailed(true);
      }}
    />
  );
}

/**
 * An image drawn in the tile's colour, through a mask. A mask cannot say that its image failed, so a hidden image of the same source does, and the glyph is drawn instead.
 * A mask asks for its image in CORS mode, and every other loader of a mask's source must ask the same way (`crossOrigin="anonymous"`): WebKit keeps one copy of an address,
 * a request in another mode replaces it, and the next mask of it is blank until the image has been loaded again.
 */
function Mask({
  src,
  fallback,
  size,
}: {
  readonly src: string;
  readonly fallback: IconName;
  readonly size: IconSize;
}) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return <Icon name={fallback} size={size} />;
  }

  return (
    <>
      <span className={styles.mask} data-ov-size={size} style={{ '--_mask': `url("${src}")` }} />
      <img
        crossOrigin="anonymous"
        src={src}
        alt=""
        hidden
        onError={() => {
          setFailed(true);
        }}
      />
    </>
  );
}

/** The art of a tile or a badge: the visual's image, else its glyph, else the fallback glyph. Kit-internal: a part with a smaller box of its own (`ResourceChip`) draws it too. */
export function Art({
  visual,
  fallback,
  size,
}: {
  readonly visual: TileVisual | undefined;
  readonly fallback: IconName;
  readonly size: IconSize;
}) {
  const glyph = visual?.icon;
  const name = typeof glyph === 'string' && isIconName(glyph) ? glyph : fallback;
  const src = useSchemedSource(visual?.src);
  if (!isLocalSource(src)) {
    return <Icon name={name} size={size} />;
  }

  return visual?.mode === 'mask' ? (
    <Mask key={src} src={src} fallback={name} size={size} />
  ) : (
    <Picture key={src} src={src} fallback={name} size={size} />
  );
}

/**
 * A fixed square showing the kind's glyph or the object's resolved visual, with an optional badge in its corner. The artwork is decorative.
 * Supply `visualLabel` when it conveys an identity not already given by nearby text. Nothing it draws changes its box: an image that loads,
 * fails or changes, and a badge, leave the layout as it was.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Icons & identity
 * @icon boxes
 */
export function KindTile({
  icon,
  tone = 'neutral',
  size = 20,
  visual,
  visualLabel,
  badge,
  ...rest
}: KindTileProps) {
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      aria-hidden={visualLabel ? undefined : true}
      data-ov-tone={visual?.tone ?? tone}
      data-ov-size={size}
    >
      <Art visual={visual} fallback={icon} size={size === 32 ? 24 : size === 24 ? 20 : 16} />
      {badge === undefined ? null : (
        <span
          className={styles.badge}
          data-ov-tone={badge.tone ?? 'neutral'}
          data-ov-plate={badge.plate}
        >
          <Art visual={badge} fallback={badge.fallback} size={12} />
        </span>
      )}
      {visualLabel ? <span className={styles.label}>{visualLabel}</span> : null}
    </span>
  );
}
