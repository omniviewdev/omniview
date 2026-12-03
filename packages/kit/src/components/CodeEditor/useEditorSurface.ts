import { useContext, useEffect, useEffectEvent, useId, useLayoutEffect, useRef, useState } from 'react';
import { EditorWorkspaceContext } from '../EditorWorkspace/EditorWorkspace';
import type { EditorControls, EditorSurface } from './editorState';
import type * as EditorRuntime from './runtime';

type Create<T> = (runtime: typeof EditorRuntime, node: HTMLElement, scope: symbol, publish: (controls: EditorControls) => void) => EditorSurface<T>;

export function useEditorSurface<T>(slot: 'source' | 'review', input: T, create: Create<T>, autoFocus?: boolean) {
  const container = useRef<HTMLDivElement>(null);
  const surface = useRef<EditorSurface<T> | null>(null);
  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const owner = useId();
  const workspace = useContext(EditorWorkspaceContext);
  const publish = workspace?.publish;
  const scope = workspace?.scope;
  const active = workspace?.view === slot;
  const wantsFocus = useEffectEvent(() => autoFocus === true);
  const mount = useEffectEvent((runtime: typeof EditorRuntime, element: HTMLElement, modelScope: symbol, notify: (controls: EditorControls) => void, canFocus: boolean) => {
    const mounted = create(runtime, element, modelScope, notify);
    try {
      mounted.update(input, active, canFocus);
      return mounted;
    } catch (error) {
      mounted.dispose();
      throw error;
    }
  });

  useEffect(() => {
    const element = container.current;
    if (!element || !scope) {
      return;
    }

    const claim = wantsFocus() ? new AbortController() : undefined;
    if (claim) {
      element.ownerDocument.addEventListener('focusin', () => {
        claim.abort();
      }, { signal: claim.signal, once: true });
    }

    let cancelled = false;
    const notify = (controls: EditorControls) => publish?.(slot, owner, controls);
    // Wait until this effect survives StrictMode's discarded setup before creating an editor.
    void import('./runtime').then(async (runtime) => {
      await runtime.waitForStyles();
      if (cancelled) {
        return;
      }

      const canFocus = claim?.signal.aborted === false;
      claim?.abort();
      surface.current = mount(runtime, element, scope, notify, canFocus);
      setPhase('ready');
    }).catch(() => {
      claim?.abort();
      if (!cancelled) {
        publish?.(slot, owner, null);
        setPhase('error');
      }
    });
    return () => {
      claim?.abort();
      cancelled = true;
      surface.current?.dispose();
      surface.current = null;
      publish?.(slot, owner, null);
    };
  }, [owner, publish, scope, slot]);

  useLayoutEffect(() => {
    surface.current?.update(input, active);
  }, [active, input]);
  return { container, phase };
}
