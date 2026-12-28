import { useState, type ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import { Icon, isIconName, type IconName } from '../Icon';
import { isLocalSource } from '../KindTile/KindTile';
import type { KindTileTone, TileVisual } from '../KindTile';
import { useResolvedVisual } from '../ResourceGlyph/ResourceGlyph';
import styles from './Avatar.module.css';

/** The box in pixels: 16 in a dense tree, 20 beside a name in a list, 24 in a table row, 28 in a form or beside two lines of text. */
export type AvatarSize = 16 | 20 | 24 | 28;

/** A circle is for a person or an account; a square, with the control radius, is for a thing or a category. */
export type AvatarShape = 'circle' | 'square';

/** What the box holds: the initials of the name, one glyph, or one picture. Never two. */
type AvatarFace =
  | { readonly icon?: undefined; readonly image?: undefined }
  | {
      /** A glyph instead of the initials. It is 16 px in every size. */
      readonly icon: IconName;
      readonly image?: undefined;
    }
  | {
      /**
       * A picture instead of the initials, from a `data:` or `blob:` URL: an image prepared locally, so the part loads nothing from the
       * network. It covers a circle and is contained, whole, in a square.
       */
      readonly image: string;
      readonly icon?: undefined;
    };

/** What an avatar looks like, whatever it holds: the name its initials and its tint come from, the box, and the colour. */
type Look = {
  /**
   * The name the initials come from and, with no `color`, the tint follows: one name is one tint on every screen. It is never announced;
   * `label` names an avatar that means something.
   */
  readonly name: string;
  readonly size?: AvatarSize | undefined;
  readonly shape?: AvatarShape | undefined;
  /** A solid fill in a hue of the data palette, with the ink of a data fill on it. Without it the box is a tint of one of four hues, chosen by the name. */
  readonly color?: DataColor | undefined;
  /** Gives it a name for assistive technology: it is then an image. Without it the avatar is decoration, hidden, because the name is beside it. */
  readonly label?: string | undefined;
};

export type AvatarProps = Look & {
  /**
   * The key of what the host's visual store draws for this thing (a connection's, a folder's): the picture or the glyph the store resolved for it replaces what the box holds, and the tone it names is the box's colour (the data palette has no
   * pink, so a pink tone is purple). The picture is a path on the window's own origin; anything else is ignored. With nothing in the store for the key, or no `VisualSourceProvider` above, the box holds what it would without the key: the
   * `icon` or `image` it was given, else the initials, in the `color` it was given, else the tint of the name. It follows the store: a change of the key's visual draws this avatar again and no other.
   */
  readonly visual?: string | undefined;
} & AvatarFace &
  DataAttributes;

/** The data hues a name can take, in the order the mock picks them. */
const TONES = ['blue', 'purple', 'cyan', 'gray'] as const satisfies readonly DataColor[];

/** The hue of the data palette that each tone of the visual store draws in a box. The data palette has no pink: a pink tone draws purple. */
const COLOR_OF_TONE: Readonly<Record<KindTileTone, DataColor>> = {
  neutral: 'gray',
  orange: 'amber',
  green: 'green',
  blue: 'blue',
  purple: 'purple',
  pink: 'purple',
  red: 'red',
  teal: 'cyan',
};

/** One word is cut at a dot, an underscore, an at sign or a hyphen as well as at a space: `ada.lovelace` is two words. */
const WORD_BREAK = /[\s._@-]+/;

/** Two letters at most: the first letters of the first two words, or the first two letters of a single word; `?` for no name. */
function initialsOf(name: string): string {
  const words = name
    .trim()
    .split(WORD_BREAK)
    .filter((word) => word !== '');
  const first = Array.from(words[0] ?? '?');
  const second = Array.from(words[1] ?? '');
  return (words.length > 1 ? [...first.slice(0, 1), ...second.slice(0, 1)] : first.slice(0, 2))
    .join('')
    .toUpperCase();
}

/**
 * The hue of a name: a hash of its code points, so that the same name is the same hue wherever it is drawn. It is the tint an avatar of that name takes when it is given no colour, and what a surface that draws the same thing
 * as a glyph (a sidebar row) takes to say the same colour, so that one name is one colour wherever it is drawn.
 */
export function avatarColorOf(name: string): DataColor {
  let hash = 7;
  for (const character of name.trim()) {
    hash = (hash * 31 + (character.codePointAt(0) ?? 0)) >>> 0;
  }

  return TONES[hash % TONES.length] ?? 'blue';
}

/** What the box holds: a line of text (the initials) or one element (a picture or a glyph). */
type Face = ReactElement | string;

/** What the box holds when the store says nothing: the picture it was given, else its glyph, else the initials of its name. */
function ownFace(name: string, icon: IconName | undefined, image: string | undefined): Face {
  if (image !== undefined) {
    return <img className={styles.image} src={image} alt="" decoding="async" />;
  }

  return icon === undefined ? initialsOf(name) : <Icon name={icon} />;
}

/** The store's picture; one that does not load leaves the box what it holds without it. */
function Picture({ src, instead }: { readonly src: string; readonly instead: Face }): ReactElement {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return <>{instead}</>;
  }

  return (
    <img
      className={styles.image}
      src={src}
      alt=""
      decoding="async"
      onError={() => {
        setFailed(true);
      }}
    />
  );
}

/** What the box holds for what the store resolved: its picture (or, for a monochrome one, its alpha over the glyph colour), else its glyph, else what the box holds without it. */
function storedFace(resolved: TileVisual | undefined, own: Face): Face {
  const src = resolved?.src;
  if (isLocalSource(src)) {
    return resolved?.mode === 'mask' ? (
      <span className={styles.mask} style={{ '--_mask': `url("${src}")` }} />
    ) : (
      <Picture key={src} src={src} instead={own} />
    );
  }

  const glyph = resolved?.icon;
  return typeof glyph === 'string' && isIconName(glyph) ? <Icon name={glyph} /> : own;
}

/** The box of an avatar: a fixed size, a shape, a fill, and what it holds. */
function Box({
  name,
  size = 24,
  shape = 'circle',
  color,
  label,
  face,
  ...rest
}: Look & DataAttributes & { readonly face: Face }) {
  const named = label !== undefined && label.trim() !== '';
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      role={named ? 'img' : undefined}
      aria-label={named ? label : undefined}
      aria-hidden={named ? undefined : 'true'}
      data-ov-size={size}
      data-ov-shape={shape}
      data-ov-fill={color === undefined ? 'tint' : 'solid'}
      data-ov-color={color ?? avatarColorOf(name)}
    >
      {face}
    </span>
  );
}

/** An avatar that follows the store: it subscribes to its key alone, and is drawn again only when that key's visual changes. */
function Stored({
  name,
  size,
  shape,
  color,
  label,
  visual,
  icon,
  image,
  ...rest
}: Look &
  DataAttributes & {
    readonly visual: string;
    readonly icon: IconName | undefined;
    readonly image: string | undefined;
  }) {
  const resolved = useResolvedVisual(visual);
  const tone = resolved?.tone === undefined ? color : COLOR_OF_TONE[resolved.tone];
  return (
    <Box
      name={name}
      size={size}
      shape={shape}
      color={tone}
      label={label}
      face={storedFace(resolved, ownFace(name, icon, image))}
      {...dataAttributes(rest)}
    />
  );
}

/**
 * A small box that stands for someone or something: the initials of its name, a glyph or a picture, in a tint chosen by the name or in a
 * solid hue of the data palette, or, with a `visual` key, what the host's visual store draws for it (a connection's or a folder's picture or glyph). The box has a fixed size, so it never shifts the layout, and it is decoration unless it has a `label`.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Icons & identity
 * @icon user
 */
export function Avatar({
  name,
  size,
  shape,
  color,
  label,
  visual,
  icon,
  image,
  ...rest
}: AvatarProps) {
  return visual === undefined ? (
    <Box
      name={name}
      size={size}
      shape={shape}
      color={color}
      label={label}
      face={ownFace(name, icon, image)}
      {...dataAttributes(rest)}
    />
  ) : (
    <Stored
      name={name}
      size={size}
      shape={shape}
      color={color}
      label={label}
      visual={visual}
      icon={icon}
      image={image}
      {...dataAttributes(rest)}
    />
  );
}
