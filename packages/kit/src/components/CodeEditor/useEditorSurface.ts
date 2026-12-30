import {
  useContext,
  useEffect,
  useEffectEvent,
  useId,
  useInsertionEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { EditorWorkspaceContext } from '../EditorWorkspace/EditorWorkspace';
import { followEditorAppChords } from './appChords';
import type { EditorControls, EditorScope, EditorSurface } from './editorState';
import type * as EditorRuntime from './runtime';

type Create<T> = (
  runtime: typeof EditorRuntime,
  node: HTMLElement,
  scope: EditorScope,
  publish: (controls: EditorControls) => void,
) => EditorSurface<T>;

type LoadedRuntime = {
  readonly runtime: typeof EditorRuntime;
  readonly primeFont: () => Promise<void> | undefined;
};
let loading: Promise<LoadedRuntime> | undefined;

async function initializeRuntime() {
  // Separate evaluation tasks give the browser a chance to paint. Static imports
  // would charge every kit consumer for the editor.
  await import('monaco-editor/esm/vs/editor/editor.api.js');
  const runtime = await import('./runtime');
  followEditorAppChords(runtime.yieldKeys);
  const primeFont = await runtime.waitForStyles();
  return { runtime, primeFont };
}

export async function loadRuntime() {
  return (loading ??= initializeRuntime().catch((error: unknown) => {
    loading = undefined;
    throw error;
  }));
}

export function useEditorSurface<T>(
  slot: 'source' | 'review',
  input: T,
  create: Create<T>,
  autoFocus?: boolean,
) {
  const container = useRef<HTMLDivElement>(null);
  const surface = useRef<EditorSurface<T> | null>(null);
  const controls = useRef<EditorControls | null>(null);
  const connected = useRef(false);
  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const owner = useId();
  const workspace = useContext(EditorWorkspaceContext);
  const publish = workspace?.publish;
  const scope = workspace?.scope;
  const active = workspace?.view === slot;
  const wantsFocus = useEffectEvent(() => autoFocus === true);
  const mount = useEffectEvent(
    (
      runtime: typeof EditorRuntime,
      element: HTMLElement,
      modelScope: EditorScope,
      notify: (controls: EditorControls) => void,
      canFocus: boolean,
    ) => {
      const mounted = create(runtime, element, modelScope, notify);
      try {
        mounted.update(input, active, canFocus);
        return mounted;
      } catch (error) {
        mounted.dispose();
        throw error;
      }
    },
  );
  const deactivate = useEffectEvent(() => surface.current?.update(input, false));

  // Activity disconnects layout and passive effects while retaining the editor's DOM.
  // Use the actual mount lifetime for Monaco's model, undo history, and view state.
  useInsertionEffect(
    () => () => {
      connected.current = false;
      surface.current?.dispose();
      surface.current = null;
      controls.current = null;
    },
    [owner, publish, scope, slot],
  );

  useLayoutEffect(() => {
    connected.current = true;
    if (controls.current) {
      publish?.(slot, owner, controls.current);
    }

    return () => {
      connected.current = false;
      deactivate();
      publish?.(slot, owner, null);
    };
  }, [owner, publish, scope, slot]);

  useEffect(() => {
    const element = container.current;
    if (!element || !scope || surface.current) {
      return;
    }

    // Tab panels own entry. A standalone editor may claim an idle document, but never displace an existing control.
    const doc = element.ownerDocument;
    const claim =
      wantsFocus() && doc.activeElement === doc.body && !element.closest('[role="tabpanel"]')
        ? new AbortController()
        : undefined;
    if (claim) {
      doc.addEventListener(
        'focusin',
        () => {
          claim.abort();
        },
        { signal: claim.signal, once: true },
      );
    }

    let cancelled = false;
    const notify = (next: EditorControls) => {
      controls.current = next;
      if (connected.current) {
        publish?.(slot, owner, next);
      }
    };

    // Wait until this effect survives StrictMode's discarded setup before creating an editor.
    void loadRuntime()
      .then(({ runtime }) => {
        if (cancelled || !connected.current) {
          return;
        }

        const canFocus = claim?.signal.aborted === false;
        claim?.abort();
        surface.current = mount(runtime, element, scope, notify, canFocus);
        setPhase('ready');
      })
      .catch(() => {
        claim?.abort();
        if (!cancelled && connected.current) {
          controls.current = null;
          publish?.(slot, owner, null);
          setPhase('error');
        }
      });
    return () => {
      claim?.abort();
      cancelled = true;
    };
  }, [owner, publish, scope, slot]);

  useLayoutEffect(() => {
    surface.current?.update(input, active);
  }, [active, input]);
  return { container, phase };
}
