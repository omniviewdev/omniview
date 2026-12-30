import { Icon, Popover } from '@omniviewdev/kit';
import type { Surface } from '../model/material';
import styles from './SurfaceHelp.module.css';

/** A small window, drawn with the theme's own colours, with the surface a setting paints marked in the accent and the rest muted. */
function SurfaceSketch({
  surface,
  description,
}: {
  readonly surface: Surface;
  readonly description: string;
}) {
  return (
    <svg
      className={styles.sketch}
      viewBox="0 0 120 76"
      role="img"
      aria-label={description}
      data-surface={surface}
    >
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

/** An info button beside a setting that paints a surface. It opens the picture of that surface; the sentence is the row's own help line, so the picture is never the only place it is said. */
export function SurfaceHelp({
  surface,
  label,
  description,
}: {
  readonly surface: Surface;
  readonly label: string;
  readonly description: string;
}) {
  return (
    <Popover
      label={`Where ${label} shows`}
      face={<Icon name="info" />}
      width="compact"
      align="end"
      data-settings-part="surface-help"
    >
      <SurfaceSketch surface={surface} description={description} />
    </Popover>
  );
}
