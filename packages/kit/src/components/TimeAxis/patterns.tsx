import { useId, useMemo } from 'react';
import styles from './layers.module.css';
import type { PatternIds } from './stripContext';

/** Unique ids for the hatch patterns of one svg, so that two strips (or a strip and a key) on a page never share a pattern. */
export function usePatternIds(): PatternIds {
  const base = useId().replace(/[^A-Za-z0-9_-]/g, '');
  return useMemo(
    () => ({ before: `${base}-before`, partial: `${base}-partial`, undated: `${base}-undated` }),
    [base],
  );
}

/**
 * The three hatches of the strip. Time before history starts is hatched at 45 degrees, time observed in part at -45 degrees over the
 * observed fill, and a change found after a gap is hatched in the colour of the bars, so no state is told by colour alone.
 */
export function PatternDefs({ ids }: { readonly ids: PatternIds }) {
  return (
    <defs>
      <pattern
        id={ids.before}
        width={6}
        height={6}
        patternUnits="userSpaceOnUse"
        patternTransform="rotate(45)"
      >
        <line className={styles.patternBefore} x1={0} y1={0} x2={0} y2={6} />
      </pattern>
      <pattern
        id={ids.partial}
        width={5}
        height={5}
        patternUnits="userSpaceOnUse"
        patternTransform="rotate(-45)"
      >
        <rect className={styles.patternPartialFill} width={5} height={5} />
        <line className={styles.patternPartialLine} x1={0} y1={0} x2={0} y2={5} />
      </pattern>
      <pattern
        id={ids.undated}
        width={4}
        height={4}
        patternUnits="userSpaceOnUse"
        patternTransform="rotate(45)"
      >
        <line className={styles.patternUndated} x1={0} y1={0} x2={0} y2={4} />
      </pattern>
    </defs>
  );
}
