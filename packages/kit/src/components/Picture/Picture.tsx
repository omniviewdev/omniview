import { useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { isLocalSource } from '../KindTile/KindTile';
import { tip } from '../TooltipHost';
import styles from './Picture.module.css';

export type PictureProps = {
  /** Where the picture is: a path on the window's own origin, or a `data:image/` or `blob:` URL that was prepared here. Anything else is not loaded: a picture never makes the window call somebody else's server. */
  readonly src: string;
  /** What the picture shows, in words. It is read in place of the picture, and drawn when the picture cannot be. */
  readonly alt: string;
  /** The picture's own size in pixels. The box has these proportions from the first frame, so nothing under it moves when the picture arrives. */
  readonly width: number;
  readonly height: number;
  /** `wide`: a box of 16 by 10 that the picture fills from its top left corner, so that pictures of different sizes stand in one row. Default: the whole picture, in its own proportions. */
  readonly crop?: 'wide' | undefined;
  /** Makes the picture a button that shows it larger. */
  readonly onOpen?: (() => void) | undefined;
  /** What stands on the picture (a marker, a control), above the button, which is placed against the picture's box. Not drawn without the picture. */
  readonly children?: ReactNode;
} & DataAttributes;

const PREPARED = /^(?:data:image\/|blob:)/u;

/**
 * A picture in a box that is there before the picture is: a screenshot in a release note, an attachment, the preview of a theme. The box takes the width it is given and the proportions of the picture (or 16 by 10 with `crop`), so
 * the page has its final layout while the picture loads, when it fails, and when it is swapped for another of the same size. Until the picture is there the box is the quiet inline fill; one that cannot be loaded leaves its words
 * and a glyph in the same box. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Icons & identity
 * @icon eye
 */
export function Picture({
  src,
  alt,
  width,
  height,
  crop,
  onOpen,
  children,
  ...rest
}: PictureProps) {
  // A source that failed is tried again when it comes back after another.
  const [tried, setTried] = useState({ src, failed: false });
  if (tried.src !== src) {
    setTried({ src, failed: false });
  }

  const allowed = isLocalSource(src) || PREPARED.test(src);
  const missing = !allowed || (tried.src === src && tried.failed);
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="picture"
      data-ov-crop={crop}
      data-ov-missing={missing ? 'true' : undefined}
      style={{ '--_width': width, '--_height': height }}
    >
      {missing ? (
        <span
          {...dataAttributes(tip(alt === '' ? undefined : alt))}
          className={styles.missing}
          role={alt === '' ? undefined : 'img'}
          aria-label={alt === '' ? undefined : alt}
          data-ov-part="missing"
        >
          <Icon name="eye-off" />
          <span aria-hidden="true">{alt}</span>
        </span>
      ) : (
        <img
          // A new element, so that the picture before is never seen under the words of this one.
          key={src}
          className={styles.image}
          src={src}
          alt={alt}
          width={width}
          height={height}
          decoding="async"
          draggable={false}
          onError={() => {
            setTried({ src, failed: true });
          }}
        />
      )}
      {onOpen === undefined ? null : (
        // It stays when the picture fails, out of reach: the focus may be on it, or come back to it from what it opened.
        <button
          type="button"
          tabIndex={missing ? -1 : 0}
          className={styles.open}
          aria-label={alt === '' ? 'Enlarge' : `Enlarge: ${alt}`}
          aria-disabled={missing ? true : undefined}
          onClick={missing ? undefined : onOpen}
          data-ov-part="open"
        />
      )}
      {missing ? null : children}
    </div>
  );
}
