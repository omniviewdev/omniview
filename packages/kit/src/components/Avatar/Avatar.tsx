import { createElement, useState, type JSX } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { tokenVar } from '../../theme/tokenVar';
import { Icon, isIconName } from '../Icon';
import type { TileVisual } from '../KindTile';
import { isLocalSource } from '../KindTile/KindTile';
import { useStoredVisual } from '../ResourceGlyph/ResourceGlyph';
import styles from './Avatar.module.css';
import { NamedAvatar, type NamedAvatarProps } from './NamedAvatar';

/** The box in pixels: 16 in a row, a tree or a line of text, 20 beside a name in a list, 24 on a rail, 28 beside two lines of text, 40 in a page's header. */
export type AvatarSize = 16 | 20 | 24 | 28 | 40;

/** An avatar of a person or an account: the initials of the name in a circle, tinted by the name. */
export type PersonAvatarProps = {
  /** The person's name. It is never announced; `label` names an avatar that means something. */
  readonly person: string;
  readonly identity?: undefined;
  readonly size?: AvatarSize | undefined;
  /** Gives it a name for assistive technology: it is then an image. Without it the avatar is decoration, hidden, because the name is beside it. */
  readonly label?: string | undefined;
} & DataAttributes;

export type IdentityAvatarProps = {
  readonly person?: undefined;
  /** Whose tile it is. */
  readonly identity: IdentityRef;
  /** 14 is the tile of a chip one line of text high. */
  readonly size?: 14 | AvatarSize | undefined;
  /** A dot in the corner says that the connection is connected. For a place where no word beside the tile says its state; that place also says it to assistive technology. */
  readonly connected?: boolean | undefined;
  /** Gives it a name for assistive technology: it is then an image. Without it the tile is decoration, hidden, because the name is beside it. */
  readonly label?: string | undefined;
  /** Drawn in place of what the store holds: the preview of an editor. */
  readonly preview?: TileVisual | undefined;
} & DataAttributes;

export type AvatarProps =
  | IdentityAvatarProps
  | PersonAvatarProps
  | (NamedAvatarProps & {
      /**
       * The key of what the host's visual store draws for this thing (a connection's, a folder's): the picture or the glyph the store resolved for it replaces what the box holds, and the tone it names is the box's colour (the data palette has no
       * pink, so a pink tone is purple). The picture is a path on the window's own origin; anything else is ignored. With nothing in the store for the key, or no `VisualSourceProvider` above, the box holds what it would without the key: the
       * `icon` or `image` it was given, else the initials, in the `color` it was given, else the tint of the name. It follows the store: a change of the key's visual draws this avatar again and no other.
       * @deprecated Use `identity`: a connection's comes from `connectionIdentity` of `@omniviewdev/runtime/ui/v2`, and the host makes and keeps its letters, its colour and its picture.
       */
      readonly visual?: string | undefined;
    });

/** A picture the host stored: it has copies of 32 and 64 px beside its own 128. */
const STORED = /^(\/_visuals\/[0-9a-f]{64})\.png$/u;

const characters = new Intl.Segmenter();

/** What the host has not told of yet, or never will (a connection that is gone): the first character of its name, whole where it is a flag or a letter with marks. */
const initialOf = (name: string): string => {
  const [first] = characters.segment(name.trim());
  return first?.segment.toUpperCase() ?? '?';
};

/** M and W are the letters that need more room than two of 16 px have. */
const wideOf = (letters: string): number | undefined => letters.match(/[MW]/gu)?.length;

/** The letters, or a glyph, on the fill. */
function Face({
  visual,
  preview,
  name,
}: {
  readonly visual: TileVisual | undefined;
  readonly preview?: TileVisual | undefined;
  readonly name: string;
}) {
  const src = visual?.src;
  const glyph = visual?.icon;
  if (visual?.mode === 'mask' && isLocalOrDraft(src, preview)) {
    return (
      <span className={styles.box}>
        <span className={styles.mask} style={{ '--_mask': `url("${src}")` }} />
      </span>
    );
  }

  if (typeof glyph === 'string' && isIconName(glyph)) {
    return (
      <span className={styles.box}>
        <Icon name={glyph} />
      </span>
    );
  }

  const letters = visual?.letters ?? initialOf(name);
  // Painted from an attribute, so that copied and searched text is the name beside the tile and never its letters.
  return <span className={styles.box} data-ov-letters={letters} data-ov-wide={wideOf(letters)} />;
}

/** A picture; one that does not load leaves the letters. */
function Picture({
  src,
  size,
  visual,
  name,
}: {
  readonly src: string;
  readonly size: 14 | AvatarSize;
  readonly visual: TileVisual | undefined;
  readonly name: string;
}) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return <Face visual={{ letters: visual?.letters }} name={name} />;
  }

  const stored = STORED.exec(src)?.[1];
  return (
    <img
      className={styles.box}
      src={src}
      srcSet={
        stored === undefined ? undefined : `${stored}-32.png 32w, ${stored}-64.png 64w, ${src} 128w`
      }
      sizes={stored === undefined ? undefined : `${String(size)}px`}
      alt=""
      decoding="sync"
      draggable={false}
      onError={() => {
        setFailed(true);
      }}
    />
  );
}

/** The colour that a connection's tile is filled with, for what is beside the tile and belongs to it. */
export function useIdentityColor(identity: IdentityRef | undefined): string | undefined {
  const tone = useStoredVisual(identity?.visual)?.tone ?? 'neutral';
  return identity === undefined ? undefined : tokenVar(`--ov-identity-${tone}`);
}

/** The tile of an identity. */
function IdentityAvatar({
  identity,
  size = 24,
  connected,
  label,
  preview,
  ...rest
}: IdentityAvatarProps) {
  const stored = useStoredVisual(preview === undefined ? identity.visual : undefined);
  const visual = preview ?? stored;
  const src = visual?.src;
  const named = label !== undefined && label.trim() !== '';
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      role={named ? 'img' : undefined}
      aria-label={named ? label : undefined}
      aria-hidden={named ? undefined : 'true'}
      data-ov-part="avatar"
      data-ov-size={size}
      data-ov-tone={visual?.tone ?? 'neutral'}
      data-ov-connected={connected === true ? '' : undefined}
    >
      {visual?.mode !== 'mask' && isLocalOrDraft(src, preview) ? (
        <Picture key={src} src={src} size={size} visual={visual} name={identity.name} />
      ) : (
        <Face visual={visual} preview={preview} name={identity.name} />
      )}
    </span>
  );
}

/** A preview may show a picture that is not stored yet: one the window drew itself, as a `data:` or `blob:` address. The store's is a path on the window's own origin. */
function isLocalOrDraft(src: unknown, preview: TileVisual | undefined): src is string {
  return (
    isLocalSource(src) ||
    (preview !== undefined &&
      typeof src === 'string' &&
      /^(?:data:image\/png[;,]|blob:)/u.test(src))
  );
}

/** The circle of a person. */
function PersonAvatar({ person, size, label, ...rest }: PersonAvatarProps) {
  return (
    <NamedAvatar {...dataAttributes(rest)} name={person} shape="circle" size={size} label={label} />
  );
}

/**
 * The tile of a connection: a rounded square in its colour that holds its letters, a glyph or a picture, as the host's visual store says for its key (`VisualSourceProvider`). It follows that key alone, and is drawn again only when
 * the look changes. With `person` it is the initials of a person in a circle. The box has a fixed size, so it never moves the layout, and it is decoration unless it has a `label`. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Icons & identity
 * @icon user
 */
export function Avatar(props: AvatarProps): JSX.Element {
  if (props.identity !== undefined) {
    return createElement(IdentityAvatar, props);
  }

  return props.person === undefined
    ? createElement(NamedAvatar, props)
    : createElement(PersonAvatar, props);
}
