import { useState, type ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import { Icon, isIconName, type IconName } from '../Icon';
import { isLocalSource } from '../KindTile/KindTile';
import type { KindTileTone, TileVisual } from '../KindTile';
import { useResolvedVisual } from '../ResourceGlyph/ResourceGlyph';
import type { AvatarSize } from './Avatar';
import styles from './NamedAvatar.module.css';

/**
 * A circle is for a person or an account; a square, with the control radius, is for a thing or a category.
 * @deprecated An `Avatar` of an `identity` is always a rounded square, and one of a `person` a circle.
 */
export type AvatarShape = 'circle' | 'square';

/** What the box holds: the initials of the name, one glyph, or one picture. Never two. */
type AvatarFace =
  | { readonly icon?: undefined; readonly image?: undefined }
  | {
      /**
       * A glyph instead of the initials. It is 16 px in every size.
       * @deprecated Use `identity`: a connection's comes from `connectionIdentity` of `@omniviewdev/runtime/ui/v2`, and the host makes and keeps its letters, its colour and its picture.
       */
      readonly icon: IconName;
      readonly image?: undefined;
    }
  | {
      /**
       * A picture instead of the initials, from a `data:` or `blob:` URL: an image prepared locally, so the part loads nothing from the
       * network. It covers a circle and is contained, whole, in a square.
       * @deprecated Use `identity`: a connection's comes from `connectionIdentity` of `@omniviewdev/runtime/ui/v2`, and the host makes and keeps its letters, its colour and its picture.
       */
      readonly image: string;
      readonly icon?: undefined;
    };

/** What an avatar looks like, whatever it holds: the name its initials and its tint come from, the box, and the colour. */
type Look = {
  readonly identity?: undefined;
  readonly person?: undefined;
  /**
   * The name the initials come from and, with no `color`, the tint follows: one name is one tint on every screen. It is never announced;
   * `label` names an avatar that means something.
   * @deprecated Use `identity`: a connection's comes from `connectionIdentity` of `@omniviewdev/runtime/ui/v2`, and the host makes and keeps its letters, its colour and its picture.
   */
  readonly name: string;
  readonly size?: AvatarSize | undefined;
  /**
   * Default: `square`.
   * @deprecated An `Avatar` of an `identity` is always a rounded square.
   */
  readonly shape?: AvatarShape | undefined;
  /**
   * A solid fill in a hue of the data palette, with the ink of a data fill on it. Without it the box is a tint of one of four hues, chosen by the name.
   * @deprecated The host keeps the colour of an `identity`. Hand one that a plugin kept to `connections.offerTone`.
   */
  readonly color?: DataColor | undefined;
  /** Gives it a name for assistive technology: it is then an image. Without it the avatar is decoration, hidden, because the name is beside it. */
  readonly label?: string | undefined;
};

/** What an `Avatar` of no identity is given, beside the key of its `visual`. */
export type NamedAvatarProps = Look & AvatarFace & DataAttributes;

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
 * @deprecated Give the row the connection's `identity`: the host makes its colour.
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
  shape = 'square',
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

/** The box of a name, a glyph or a picture that the caller brings: what `Avatar` draws where it is given no `identity`. */
export function NamedAvatar({
  name,
  size,
  shape,
  color,
  label,
  visual,
  icon,
  image,
  ...rest
}: NamedAvatarProps & { readonly visual?: string | undefined }) {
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
