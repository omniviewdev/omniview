import { createContext, useCallback, useContext, useLayoutEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import type { DetailSource } from '../page/detailDefinition';
import type { Location, TabId } from './core/tabs';
import type { InlineDetailLayout, InlineDetailSource, InlineDetailState } from './inlineDetailLayout';
import styles from './Shell.module.css';

export const InlineDetailContext = createContext<InlineDetailLayout | null>(null);

const unchanged = () => () => undefined;

function ReadVisit({ render, withdrawn }: { readonly render: (withdrawn: boolean) => ReactNode; readonly withdrawn: boolean }) {
  return render(withdrawn);
}

/** Retire the plugin detail invocation on read withdrawal, including any ordinary fallback draft held by its hooks. */
export function InlineDetailReadBoundary({ tab, location, children }: {
  readonly tab: TabId; readonly location: Location; readonly children: (withdrawn: boolean) => ReactNode;
}) {
  const layout = useContext(InlineDetailContext);
  const access = useSyncExternalStore(layout?.subscribeRead ?? unchanged, () => layout?.read(tab, location));
  return <ReadVisit key={access?.revision ?? 0} withdrawn={access?.withdrawn ?? false} render={children} />;
}

export function useInlineDetailRead(source: DetailSource, inline: InlineDetailSource | undefined, tab: TabId, location: Location, withdrawn: boolean): DetailSource {
  const layout = useContext(InlineDetailContext);
  const kind = source.state.kind;
  useLayoutEffect(() => {
    if (!layout) return;
    if (kind === 'denied' || kind === 'not-found') layout.withdraw(tab, location, kind === 'denied');
    else if (withdrawn && inline) layout.recover(inline);
  }, [layout, tab, location, kind, withdrawn, inline]);
  const checkAccess = useCallback(async () => {
    await source.refresh();
    if (inline) layout?.recover(inline, true);
  }, [source.refresh, inline, layout]);
  return withdrawn
    ? { state: { kind: 'denied', message: 'Refresh to check whether you can read this resource.' }, view: undefined, refreshing: source.refreshing, refresh: checkAccess }
    : source;
}

/** A host-owned aperture. No plugin content, editor controls or duplicate accessibility stops are painted under the native view. */
export function InlineDetailSlot({ source, fallback }: { readonly source: InlineDetailSource; readonly fallback: ReactNode }) {
  const layout = useContext(InlineDetailContext);
  const [state, setState] = useState<InlineDetailState>('opening');
  const bind = useCallback((element: HTMLDivElement | null) => {
    if (element !== null) return layout?.mount(source, { element, status: setState });
  }, [layout, source]);
  if (layout === null || state === 'unavailable') return <>{fallback}</>;
  return (
    <div ref={bind} className={styles.inlineDetailSlot} data-shell-part="inlineDetailSlot" aria-busy={state === 'opening' || state === 'stale'}>
      {state === 'opening' ? <span role="status">Opening editor…</span> : null}
      {state === 'stale' ? <span role="status">Waiting for the current editor source…</span> : null}
      {state === 'withdrawn' ? <span role="status">Access to this resource was withdrawn.</span> : null}
      {state === 'blocked' ? <div data-inline-fallback="">{fallback}</div> : null}
    </div>
  );
}
