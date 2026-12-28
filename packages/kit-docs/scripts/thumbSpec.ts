/**
 * What a thumbnail of the overview is, as data: where its file is, how big it is and in which themes it is drawn. Pure and free of Node, so that
 * the page reads the same numbers as the step that makes the files (`scripts/thumbnails.ts`, which `pnpm build` runs after Vite).
 */
import type { ThemeId, ThemeScheme } from '@omniviewdev/kit';

/**
 * The size of a file, in pixels. A card on the overview is about 215 px wide: the file holds twice that on a 2x screen, and a fixed size lets the page
 * reserve the card's box before the image is there. Keep the aspect ratio of `.part-thumb` in `src/pages/pages.css` in step.
 */
export const THUMBNAIL = { width: 480, height: 300 } as const;

/** The themes a part is drawn in, for each scheme: the dark one is Kit's default theme, the light one its plain light. The page shows the file of the scheme of its own theme. */
export const THUMBNAIL_THEMES = { dark: 'void', light: 'light' } as const satisfies Record<
  ThemeScheme,
  ThemeId
>;

export type ThumbnailScheme = keyof typeof THUMBNAIL_THEMES;

export const THUMBNAIL_SCHEMES = Object.keys(THUMBNAIL_THEMES) as ThumbnailScheme[];

/** Where the thumbnail of a part is under the site root: `thumbs/dark/data-table.webp`. */
export const thumbnailPath = (scheme: ThumbnailScheme, slug: string) =>
  `thumbs/${scheme}/${slug}.webp`;
