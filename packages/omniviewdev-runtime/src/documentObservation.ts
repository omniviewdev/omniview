import { diagnosticRuntimeIdentity, registerDiagnosticRuntime } from './diagnosticRuntimeIdentity';
import { observeEventsLink } from './eventsReconnect';

type Client = Parameters<typeof registerDiagnosticRuntime>[0] & {
  Respond(id: string, windowName: string, payload: string, message: string): Promise<void>;
};
type Subscription = (name: string, listener: (event: { data: unknown }) => void) => () => void;
type Request = {
  operation?: string;
  requestId?: string;
  windowName?: string;
  options?: { query?: string };
};
type State = {
  shell: 'next';
  role: 'workspace' | 'settings' | 'panel' | 'report' | 'identity-error';
  inventory?: 'loading' | 'ready' | 'failed';
  plugins: readonly {
    id: string;
    phase: string;
    loadedAt?: number;
    generation?: string;
    failureKind?: string;
  }[];
};

// Read once, not at query time: a page that reconnects after a host restart
// must report its own HTML generation, not the generation of its new socket.
const boot = (
  window as Window & {
    __OMNIVIEW_INSTANCE__?: {
      instanceID: string;
      generation: string;
      kind: string;
      schemaVersion: number;
    };
  }
).__OMNIVIEW_INSTANCE__;
const instanceID = boot?.instanceID;
const generation = boot?.generation;
export const developmentDocument =
  boot?.schemaVersion === 1 && boot.kind === 'development' && !!instanceID && !!generation;

// Only mounted host components hold this lease. A reconnect changes the trusted
// window identity but not the document's navigation time origin. Never send DOM
// text, selector results, exception details or the registration token.
export function observeDocument(client: Client, on: Subscription, read: () => State): () => void {
  let release: (() => void) | undefined;
  const stopLink = observeEventsLink((link) => {
    release?.();
    release = link === 'down' ? undefined : registerDiagnosticRuntime(client);
  });
  const off = on('extensions/diagnostics/request', (event) => {
    const request = event.data as Request | undefined;
    const { windowName } = diagnosticRuntimeIdentity.getSnapshot();
    if (
      !developmentDocument ||
      !windowName ||
      request?.operation !== 'document' ||
      request.windowName !== windowName ||
      typeof request.requestId !== 'string' ||
      request.requestId.length > 128
    ) {
      return;
    }

    let payload = '';
    try {
      const { shell, role, inventory, plugins } = read();
      const marker = request.options?.query;
      const root = document.getElementById('root');
      if (!root?.firstElementChild) {
        return;
      }

      // Match only a deliberate annotation in the mounted tree. This is not
      // proof of visible pixels or evidence for any other source module.
      let markerMounted: boolean | undefined;
      if (marker) {
        markerMounted = false;
        for (const node of root.querySelectorAll('[data-omniview-source-marker]')) {
          if (node.getAttribute('data-omniview-source-marker') === marker) {
            markerMounted = true;
            break;
          }
        }
      }
      payload = JSON.stringify({
        schemaVersion: 1,
        capturedAt: new Date().toISOString(),
        windowName,
        timeOrigin: performance.timeOrigin,
        instanceID,
        generation,
        shell,
        role,
        inventory,
        markerMounted,
        plugins: plugins.map(({ id, phase, loadedAt, generation, failureKind }) => ({
          id,
          phase,
          loadedAt,
          generation,
          failureKind,
        })),
      });
      if (new TextEncoder().encode(payload).length > 1_000_000) {
        payload = '';
      }
    } catch {
      payload = '';
    }

    void client
      .Respond(request.requestId, windowName, payload, payload ? '' : 'document unavailable')
      .catch(() => undefined);
  });
  return () => {
    off();
    stopLink();
    release?.();
  };
}
