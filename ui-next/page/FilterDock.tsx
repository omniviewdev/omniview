import { createContext, useId, useRef, useState, type ReactNode } from 'react';
import { fitsUtf8, isPlainObject } from '../shell/core/tabs/json';
import { LIMITS } from '../shell/core/tabs/types';
import styles from './FilterDock.module.css';
import type { PageMemory } from './memory';

const MIN = 240;
const MAX = 420;
const DEFAULT = 306;
const clamp = (width: number) => Math.min(MAX, Math.max(MIN, Math.round(width)));

export const FilterDockTarget = createContext<HTMLElement | null>(null);

/** The toolbar owns the inspector's lifetime. Its portal takes no space while empty, including on access loss. */
export function FilterDock({
  children,
  memory,
  opened,
}: {
  readonly children: ReactNode;
  readonly memory: PageMemory | undefined;
  readonly opened: unknown;
}) {
  const [target, setTarget] = useState<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(() => {
    const saved = isPlainObject(opened) ? opened.listFilterWidth : undefined;
    return typeof saved === 'number' && Number.isFinite(saved) ? clamp(saved) : DEFAULT;
  });
  const drag = useRef<{
    readonly pointer: number;
    readonly x: number;
    readonly width: number;
  } | null>(null);
  const id = useId();
  function commit(size: number) {
    const next = clamp(size);
    setWidth(next);
    if (memory !== undefined) {
      const current = memory.read();
      const value = { ...(isPlainObject(current) ? current : undefined), listFilterWidth: next };
      if (fitsUtf8(JSON.stringify(value), LIMITS.pageStateBytes)) {
        memory.write(value);
      }
    }
  }

  return (
    <div className={styles.workspace}>
      <div className={styles.collection}>
        <FilterDockTarget.Provider value={target}>{children}</FilterDockTarget.Provider>
      </div>
      <div
        className={styles.dock}
        data-ov-area="content"
        style={{ '--_width': `${String(width)}px` }}
      >
        <div
          className={styles.handle}
          role="separator"
          aria-label="Resize filters"
          aria-orientation="vertical"
          tabIndex={0}
          aria-controls={id}
          aria-valuemin={MIN}
          aria-valuemax={MAX}
          aria-valuenow={width}
          aria-valuetext={`${String(width)} pixels`}
          onDoubleClick={() => {
            commit(DEFAULT);
          }}
          onKeyDown={(event) => {
            const step = event.shiftKey ? 64 : 16;
            switch (event.key) {
              case 'ArrowLeft':
                commit(width + step);
                break;
              case 'ArrowRight':
                commit(width - step);
                break;
              case 'Home':
                commit(MIN);
                break;
              case 'End':
                commit(MAX);
                break;
              case 'Enter':
                commit(DEFAULT);
                break;
              default:
                return;
            }

            event.preventDefault();
            event.stopPropagation();
          }}
          onPointerDown={(event) => {
            if (event.button !== 0 || drag.current !== null) {
              return;
            }

            event.currentTarget.setPointerCapture(event.pointerId);
            drag.current = { pointer: event.pointerId, x: event.clientX, width };
          }}
          onPointerMove={(event) => {
            const start = drag.current;
            if (start?.pointer === event.pointerId) {
              setWidth(clamp(start.width + start.x - event.clientX));
            }
          }}
          onPointerUp={(event) => {
            const start = drag.current;
            if (start?.pointer === event.pointerId) {
              drag.current = null;
              commit(start.width + start.x - event.clientX);
            }
          }}
          onLostPointerCapture={(event) => {
            const start = drag.current;
            if (start?.pointer === event.pointerId) {
              drag.current = null;
              setWidth(start.width);
            }
          }}
        />
        <div className={styles.target} id={id} ref={setTarget} />
      </div>
    </div>
  );
}
