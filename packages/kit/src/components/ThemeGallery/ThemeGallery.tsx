import { useId, useMemo } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import {
  ChartSample,
  DiffSample,
  EditorSample,
  GraphSample,
  OverlaySamples,
  StateSample,
  TerminalSample,
} from './samples';
import { galleryPaint, type ThemeGalleryDefinition } from './paint';
import { WorkspaceSample } from './workspace';
import styles from './ThemeGallery.module.css';

export type ThemeGalleryProps = {
  /** Complete literal colors, including draft colors that do not yet pass contrast checks. */
  readonly definition: ThemeGalleryDefinition;
  /** Name of this preview region, for example when comparing two palettes. */
  readonly label?: string | undefined;
} & DataAttributes;

/**
 * A self-contained theme preview for the editor, examples, and headless capture. It never registers a theme or edits window paint.
 * @category Theming
 */
export function ThemeGallery({ definition, label = 'Theme gallery', ...rest }: ThemeGalleryProps) {
  const id = `preview:${encodeURIComponent(useId())}`;
  const paint = useMemo(() => galleryPaint(id, definition), [id, definition]);
  return (
    <section
      {...dataAttributes(rest)}
      aria-label={label}
      data-ov-theme={id}
      data-ov-part="theme-gallery"
      className={styles.root}
      data-ov-area="window"
    >
      <style>{paint}</style>
      <WorkspaceSample />
      <div className={styles.grid}>
        <EditorSample syntaxStyle={definition.syntaxStyle} />
        <TerminalSample />
        <ChartSample />
        <GraphSample />
        <DiffSample />
        <StateSample />
      </div>
      <OverlaySamples />
    </section>
  );
}
