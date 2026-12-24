import { useState } from 'react';
import { THEMES } from '@omniviewdev/kit';
import { THUMBNAIL, thumbnailPath, type ThumbnailScheme } from '../scripts/thumbSpec';
import { useAppearance } from './appearance';
import { Glyph } from './Glyph';
import { siteURL } from './site';

/**
 * What a part's card shows of it: a screenshot of its first example, in the dark or the light theme as the site is (`scripts/thumbnails.ts` makes the
 * files when the site is built). The image loads as the card nears the viewport. Under it are the glyph and the name, which are what the card shows while the
 * image is on its way and for good where the build made none (a local build that skipped the step), so the box never changes size.
 */
export function PartThumb({ slug, label, icon }: { slug: string; label: string; icon: string }) {
  const { theme } = useAppearance();
  const scheme: ThumbnailScheme = THEMES.find(({ id }) => id === theme)?.scheme ?? 'dark';
  const src = siteURL(thumbnailPath(scheme, slug)).href;
  const [failed, setFailed] = useState<ReadonlySet<string>>(() => new Set());

  return (
    <span className="part-thumb">
      <span className="part-thumb-fallback" aria-hidden="true">
        <Glyph name={icon} size={24} />
        <span>{label}</span>
      </span>
      {!failed.has(src) && (
        <img
          src={src}
          width={THUMBNAIL.width}
          height={THUMBNAIL.height}
          alt=""
          loading="lazy"
          decoding="async"
          onError={() => setFailed((names) => new Set(names).add(src))}
        />
      )}
    </span>
  );
}
