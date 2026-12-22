import { Icon } from '@omniviewdev/kit';
import { useId } from 'react';
import type { Surface } from '../model/material';
import styles from './SurfaceHelp.module.css';

/** A small window, drawn with the theme's own colours, with the surface a setting paints marked in the accent and the rest muted. A picture, not a control: it carries no name of its own, the text beside it says what it shows. */
export function SurfaceSketch({ surface }: { readonly surface: Surface }) {
  return (
    <svg className={styles.sketch} viewBox="0 0 120 76" aria-hidden="true" focusable="false" data-surface={surface}>
      <rect data-part="frame" x="1" y="1" width="118" height="74" rx="5" />
      <circle cx="9" cy="7" r="2" data-part="dot" />
      <circle cx="16" cy="7" r="2" data-part="dot" />
      <rect data-part="content" x="5" y="15" width="28" height="56" rx="3" />
      <rect data-part="content" x="37" y="15" width="78" height="56" rx="3" />
      <rect data-part="menu" x="58" y="28" width="30" height="24" rx="3" />
      <rect data-part="sheet" x="34" y="22" width="52" height="34" rx="4" />
    </svg>
  );
}

/**
 * An info mark beside a setting that paints a surface. Hover or keyboard focus shows a panel with the sketch only; the sentence is the mark's accessible description and the row's own help line, so the panel is a
 * convenience and never the only place it is said. The panel is a sibling inside the row and CSS alone shows it, so it works inside the modal Settings sheet (the kit's hover card cannot open while a dialog is open: its host is
 * outside the dialog and inert there) and costs no host, listener or timer.
 */
export function SurfaceHelp({ surface, label, description }: { readonly surface: Surface; readonly label: string; readonly description: string }) {
  const describedBy = useId();
  return (
    <span className={styles.help}>
      <span className={styles.mark} role="img" tabIndex={0} aria-label={`Where ${label} shows`} aria-describedby={describedBy} data-settings-part="surface-help">
        <Icon name="info" size={12} />
      </span>
      <span className={styles.panel} aria-hidden="true">
        <SurfaceSketch surface={surface} />
      </span>
      <span id={describedBy} hidden>{description}</span>
    </span>
  );
}
