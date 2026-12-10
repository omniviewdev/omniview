import { createContext, useCallback, useContext, useState, type ReactNode } from 'react';
import type { InlineDetailLayout, InlineDetailSource, InlineDetailState } from './inlineDetailLayout';
import styles from './Shell.module.css';

export const InlineDetailContext = createContext<InlineDetailLayout | null>(null);

/** A host-owned aperture. No plugin content, editor controls or duplicate accessibility stops are painted under the native view. */
export function InlineDetailSlot({ source, fallback }: { readonly source: InlineDetailSource; readonly fallback: ReactNode }) {
  const layout = useContext(InlineDetailContext);
  const [state, setState] = useState<InlineDetailState>('opening');
  const bind = useCallback((element: HTMLDivElement | null) => {
    if (element !== null) return layout?.mount(source, { element, status: setState });
  }, [layout, source]);
  if (layout === null || state === 'unavailable') return <>{fallback}</>;
  return (
    <div ref={bind} className={styles.inlineDetailSlot} data-shell-part="inlineDetailSlot" aria-busy={state === 'opening'}>
      {state === 'opening' ? <span role="status">Opening editor…</span> : null}
    </div>
  );
}
