import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import styles from './Workbench.module.css';

/** The regions stand side by side from this width of the part's own; under it the list and the detail take it in turn. */
const BESIDE_FROM = { list: 940, detail: 700 } as const;

export type WorkbenchProps = {
  /** The page's header, over every region with a line under it: a workbench that is a whole page. Without it the workbench stands in a frame that has one. */
  readonly header?: ReactNode;
  /** What chooses the list: a `NavList` of groups or sources, in a column of 208 px. */
  readonly navigation?: ReactNode;
  /** The things to choose from. It fills its column and scrolls by itself. */
  readonly list: ReactNode;
  /** The one that is chosen. It fills its column and scrolls by itself. A function is told whether the detail has the whole width, in the list's place. */
  readonly detail: ReactNode | ((alone: boolean) => ReactNode);
  /** What stands under the detail and stays while the detail scrolls: 232 px high. */
  readonly panel?: ReactNode;
  /** Which column takes the room that is left. `list`: a table, beside a detail of 420 to 640 px. `detail`: a page, beside a list of 272 px. */
  readonly grows: 'list' | 'detail';
  /** A thing was chosen: where there is room for one column only it shows the detail, else the list. */
  readonly chosen: boolean;
  /** The way back to the list, drawn above the detail while the detail stands in the list's place. */
  readonly back?: { readonly label: string; readonly onBack: () => void } | undefined;
} & DataAttributes;

/**
 * A place of work over many things of one sort: what chooses the list, the list, the one that is chosen and a panel under it, each in a column of its own with a line between them. It fills its parent and never scrolls; each region
 * scrolls what it holds. Under the width that the columns need, the list (with its navigation) and the detail take the part in turn, by `chosen`.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Page structure
 * @icon panel-left
 */
export function Workbench({
  header,
  navigation,
  list,
  detail,
  panel,
  grows,
  chosen,
  back,
  ...rest
}: WorkbenchProps) {
  const root = useRef<HTMLDivElement>(null);
  // Not known until it is measured, before the first paint. Nothing is drawn until then, so that no scroll offset is put back into a column of another width.
  const [narrow, setNarrow] = useState<boolean>();
  useLayoutEffect(() => {
    const element = root.current;
    if (element === null) {
      return undefined;
    }

    const measure = () => {
      const { width } = element.getBoundingClientRect();
      setNarrow(width > 0 && width < BESIDE_FROM[grows]);
    };

    measure();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [grows]);

  const lists = narrow !== undefined && !(narrow && chosen);
  const details = narrow !== undefined && !(narrow && !chosen);
  const regions = (
    <div
      {...dataAttributes(header === undefined ? rest : {})}
      ref={root}
      className={styles.root}
      data-ov-part="workbench"
      data-ov-grows={grows}
      data-ov-narrow={narrow ? '' : undefined}
    >
      {lists && navigation !== undefined ? (
        <div className={styles.navigation} data-ov-part="workbench-navigation">
          {navigation}
        </div>
      ) : null}
      {lists ? (
        <div className={styles.list} data-ov-part="workbench-list">
          {list}
        </div>
      ) : null}
      {details ? (
        <div className={styles.side} data-ov-part="workbench-side">
          {narrow && back !== undefined ? (
            <div className={styles.back}>
              <Button variant="ghost" icon="arrow-left" onClick={back.onBack}>
                {back.label}
              </Button>
            </div>
          ) : null}
          <div className={styles.detail} data-ov-part="workbench-detail">
            {typeof detail === 'function' ? detail(narrow) : detail}
          </div>
          {panel === undefined ? null : (
            <div className={styles.panel} data-ov-part="workbench-panel">
              {panel}
            </div>
          )}
        </div>
      ) : null}
    </div>
  );

  return header === undefined ? (
    regions
  ) : (
    <div {...dataAttributes(rest)} className={styles.page} data-ov-part="workbench-page">
      <div className={styles.header} data-ov-part="workbench-header">
        {header}
      </div>
      {regions}
    </div>
  );
}
