import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import reveal from '../../shared/reveal.module.css';
import bars from '../../shared/placeholder.module.css';
import styles from './LoadingRegion.module.css';

export type LoadingRegionProps = {
  /** What loads, as its accessible name ("Containers"): the busy status says "Loading Containers". */
  readonly label: string;
  /** The lines of the placeholder: static bars, one per line, 12 px apart. Five when absent. */
  readonly lines?: number | undefined;
} & DataAttributes;

const barWidth = (line: number) => 40 + ((line * 37 + 7 * 53) % 51);

/**
 * The placeholder of a region whose content waits for data and has no table: static bars where the content will be, in a busy status named for what loads, after 250 ms so that a fast read never flashes one (at once under
 * reduced motion). Put it in the body of a view and keep the view's header, tabs and commands outside it, drawn in every state: only what waits for data is a loading state. A table loads through `DataTable` and `DataView`
 * instead, which keep their header. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Status & feedback
 * @icon loader
 */
export function LoadingRegion({ label, lines = 5, ...rest }: LoadingRegionProps) {
  return (
    <div
      {...dataAttributes(rest)}
      className={`${styles.root} ${reveal.reveal}`}
      role="status"
      aria-busy="true"
      aria-label={`Loading ${label}`}
    >
      {Array.from({ length: Math.max(1, Math.floor(lines)) }, (_, line) => (
        <span
          key={line}
          className={bars.bar}
          data-ov-line=""
          style={{ '--_w': `${String(barWidth(line))}%` }}
        />
      ))}
    </div>
  );
}
