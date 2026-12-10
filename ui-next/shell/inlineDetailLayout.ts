import { Call, Events } from '@omniviewdev/runtime/runtime';
import type { ExtensionRootProof } from '@omniviewdev/runtime/internal/extensions-v1';
import { Flags } from '@wailsio/runtime';
import { isNativeWindow } from './core/native';
import type { NoticesStore } from './core/notices';
import type { Location, TabId, TabsStore } from './core/tabs';
import type { PaletteBindings } from './palette/host';

export type InlineDetailSource = {
  readonly root: ExtensionRootProof;
  readonly tab: TabId;
  readonly location: Location;
  readonly current: () => boolean;
  readonly watch: (changed: () => void) => () => void;
  readonly refresh: () => Promise<void>;
};

type Bounds = {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
  readonly viewportWidth: number;
  readonly viewportHeight: number;
  readonly inspector: boolean;
  readonly panelHeight: number;
};

type Request =
  | { readonly open: { readonly sessionId: string; readonly root: ExtensionRootProof; readonly theme: 'light' | 'dark' } }
  | { readonly rect: Bounds & { readonly sessionId: string; readonly revision: number; readonly focus: boolean } }
  | { readonly hide: { readonly sessionId: string; readonly revision: number } }
  | { readonly close: string };

export type InlineDetailState = 'opening' | 'ready' | 'unavailable';

type Outlet = { readonly element: HTMLElement; readonly status: (state: InlineDetailState) => void };

type Session = {
  readonly id: string;
  readonly source: InlineDetailSource;
  outlet: Outlet | undefined;
  state: InlineDetailState;
  release: (() => void) | undefined;
  revision: number;
  bounds: string | undefined;
  focus: boolean;
};

const transport = {
  send: async (request: Request): Promise<void> => {
    await Call.ByName('github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper.ResourceEditor', JSON.stringify(request));
  },
  watch: (listener: (data: unknown) => void): (() => void) => Events.On('resource:editor-command', ({ data }) => { listener(data); }),
};

export function inlineDetailAvailable(): boolean {
  if (!isNativeWindow()) return false;
  try {
    return Flags.GetFlag('nativeResourceEditor') === true;
  } catch {
    return false;
  }
}

const layer = 'dialog, [popover]';
const popovers = '[popover]:popover-open:not([role="tooltip"])';
const modal = 'dialog[open], [data-ov-menu-popup]:not([popover]), [data-ov-part="popover"]:not([popover])';

/** A masked, maximized, held or staged page never offers a surface to AppKit. Native computes its own rect; this is only an alignment check. */
function boundsOf(shell: HTMLElement, outlet: HTMLElement): Bounds | undefined {
  if (document.hidden || !shell.contains(outlet) || !outlet.closest('[data-page-layer="shown"]') ||
    outlet.closest('[hidden], [inert]') || shell.hasAttribute('data-resizing') ||
    document.querySelector(modal) || (window.CSS?.supports('selector(:popover-open)') && document.querySelector(popovers))) {
    return undefined;
  }
  const frame = outlet.closest('[data-shell-part="frame"][data-rail][data-sidebar]');
  if (frame === null || outlet.getClientRects().length === 0) return undefined;
  const panel = shell.querySelector<HTMLElement>('[data-shell-part="panel"]:not([hidden])');
  if (panel?.hasAttribute('data-maximized')) return undefined;
  const { x, y, width, height } = outlet.getBoundingClientRect();
  if (width <= 0 || height <= 0) return undefined;
  return {
    x, y, width, height, viewportWidth: window.innerWidth, viewportHeight: window.innerHeight,
    inspector: frame.hasAttribute('data-inspector'), panelHeight: panel?.getBoundingClientRect().height ?? 0,
  };
}

// Keep late native acknowledgements after their collection row changes. Never retain protected editor state here.
const MAX_RETIRED = 8;

/** One layout owner per shell window. An Activity may hide its outlet without throwing away the separate native document. */
export class InlineDetailLayout {
  private readonly sessions = new Map<TabId, Session>();
  private readonly retired = new Map<string, InlineDetailSource>();
  private shell: HTMLElement | undefined;
  private drawn: Session | undefined;
  private frame: number | undefined;
  private resize: ResizeObserver | undefined;
  private observed: HTMLElement | undefined;

  constructor(private readonly tabs: TabsStore, private readonly channel = transport) {}

  connect(shell: HTMLElement, palette: PaletteBindings | undefined, notices: NoticesStore | undefined): () => void {
    this.shell = shell;
    const schedule = this.schedule;
    const changed = new MutationObserver(schedule);
    const resized = new ResizeObserver(schedule);
    this.resize = resized;
    resized.observe(shell);
    changed.observe(document.body, { subtree: true, childList: true, attributes: true,
      attributeFilter: ['open', 'hidden', 'inert', 'popover', 'data-inspector', 'data-rail', 'data-sidebar', 'data-resizing', 'data-maximized', 'data-page-layer'] });
    const beforeToggle = (event: Event) => {
      if (!(event.target instanceof Element) || !event.target.matches(layer) || event.target.matches('[role="tooltip"]')) return;
      if ((event as ToggleEvent).newState === 'open') this.hideDrawn();
      schedule();
    };
    const visibility = () => {
      if (document.hidden) this.hideDrawn();
      schedule();
    };
    window.addEventListener('resize', schedule);
    window.addEventListener('focus', schedule);
    document.addEventListener('beforetoggle', beforeToggle, true);
    document.addEventListener('toggle', schedule, true);
    document.addEventListener('visibilitychange', visibility);
    const untab = this.tabs.subscribe(() => {
      const snapshot = this.tabs.getSnapshot();
      if (snapshot.active !== this.drawn?.source.tab) this.hideDrawn();
      for (const session of this.sessions.values()) {
        if (snapshot.tabs[session.source.tab]?.location !== session.source.location) this.remove(session);
      }
      schedule();
    });
    const unpalette = palette?.store.subscribe(() => {
      if (palette.store.getSnapshot().open) this.hideDrawn();
      schedule();
    });
    const unlisten = this.channel.watch((data) => { this.command(data, palette, notices); });
    schedule();
    return () => {
      unlisten();
      unpalette?.();
      untab();
      document.removeEventListener('visibilitychange', visibility);
      document.removeEventListener('toggle', schedule, true);
      document.removeEventListener('beforetoggle', beforeToggle, true);
      window.removeEventListener('focus', schedule);
      window.removeEventListener('resize', schedule);
      changed.disconnect();
      resized.disconnect();
      if (this.frame !== undefined) cancelAnimationFrame(this.frame);
      this.frame = undefined;
      this.observed = undefined;
      this.resize = undefined;
      this.shell = undefined;
      for (const session of this.sessions.values()) this.remove(session);
      this.retired.clear();
    };
  }

  mount(source: InlineDetailSource, outlet: Outlet): () => void {
    let session = this.sessions.get(source.tab);
    if (session && (session.source.location !== source.location || session.source.root !== source.root)) {
      this.remove(session);
      session = undefined;
    }
    if (session === undefined) {
      session = { id: crypto.randomUUID(), source, outlet, state: 'opening', release: undefined, revision: 0, bounds: undefined, focus: true };
      this.sessions.set(source.tab, session);
      const admitted = session;
      admitted.release = source.watch(() => {
        if (!source.current()) this.remove(admitted);
      });
    }
    if (session.outlet === undefined && session.revision > 0) session.focus = true;
    session.outlet = outlet;
    outlet.status(session.state);
    this.schedule();
    const mounted = session;
    return () => {
      if (mounted.outlet !== outlet) return;
      mounted.outlet = undefined;
      if (mounted === this.drawn) this.hideDrawn();
      this.schedule();
    };
  }

  private readonly schedule = () => {
    if (!this.sessions.size || this.frame !== undefined) return;
    this.frame = requestAnimationFrame(() => {
      this.frame = undefined;
      this.reconcile();
    });
  };

  private hideDrawn(): void {
    const session = this.drawn;
    if (session === undefined) return;
    this.drawn = undefined;
    session.bounds = undefined;
    void this.channel.send({ hide: { sessionId: session.id, revision: ++session.revision } }).catch(() => undefined);
  }

  private remove(session: Session, close = true): void {
    if (this.sessions.get(session.source.tab) !== session) return;
    this.sessions.delete(session.source.tab);
    if (session === this.drawn) this.hideDrawn();
    session.release?.();
    if (close && session.state === 'ready') {
      this.retired.set(session.id, session.source);
      if (this.retired.size > MAX_RETIRED) {
        const oldest = this.retired.keys().next().value;
        if (oldest !== undefined) this.retired.delete(oldest);
      }
      void this.channel.send({ close: session.id }).catch(() => undefined);
    }
    session.outlet?.status('unavailable');
  }

  private open(session: Session, shell: HTMLElement): void {
    // Reserve once, even if the renderer is resized before native admission completes.
    session.revision = 1;
    const theme = getComputedStyle(shell).colorScheme === 'light' ? 'light' : 'dark';
    void this.channel.send({ open: { sessionId: session.id, root: session.source.root, theme } }).then(() => {
      if (this.sessions.get(session.source.tab) !== session) {
        void this.channel.send({ close: session.id }).catch(() => undefined);
        return;
      }
      session.state = 'ready';
      session.outlet?.status('ready');
      this.schedule();
    }, () => {
      if (this.sessions.get(session.source.tab) === session) {
        session.state = 'unavailable';
        session.outlet?.status('unavailable');
      }
    });
  }

  private reconcile(): void {
    const shell = this.shell;
    const active = this.tabs.getSnapshot().active;
    const session = active === null ? undefined : this.sessions.get(active);
    const element = session?.outlet?.element;
    if (this.observed !== element) {
      if (this.observed) this.resize?.unobserve(this.observed);
      if (element) this.resize?.observe(element);
      this.observed = element;
    }
    const bounds = shell && element && boundsOf(shell, element);
    if (!shell || !session || !bounds) {
      this.hideDrawn();
      return;
    }
    if (!session.source.current()) {
      this.remove(session);
      return;
    }
    if (session.state === 'opening' && session.revision === 0) {
      this.open(session, shell);
    }
    if (session.state !== 'ready') return;
    if (this.drawn !== session) {
      if (this.drawn) this.hideDrawn();
      this.drawn = session;
    }
    const key = JSON.stringify(bounds);
    if (session.bounds === key && !session.focus) return;
    session.bounds = key;
    const focus = session.focus;
    session.focus = false;
    void this.channel.send({ rect: { ...bounds, sessionId: session.id, revision: ++session.revision, focus } }).catch(() => undefined);
  }

  private command(data: unknown, palette: PaletteBindings | undefined, notices: NoticesStore | undefined): void {
    if (typeof data !== 'object' || data === null || !('sessionId' in data) || typeof data.sessionId !== 'string' || !('command' in data)) return;
    let session: Session | undefined;
    for (const candidate of this.sessions.values()) {
      if (candidate.id === data.sessionId) {
        session = candidate;
        break;
      }
    }
    if (data.command === 'withdrawn') {
      this.retired.delete(data.sessionId);
      if (session) this.remove(session, false);
      return;
    }
    if (data.command === 'applied' || data.command === 'outcomeUnknown') {
      const source = session?.source ?? this.retired.get(data.sessionId);
      if (!source) return;
      if (data.command === 'outcomeUnknown') {
        notices?.notify({ title: 'Apply outcome unknown', severity: 'warning', initiator: 'user',
          detail: 'The cluster may have applied the changes. Compare with the latest source before trying again.' });
      } else if (session !== this.drawn) {
        notices?.notify({ title: 'Changes applied', severity: 'info', initiator: 'user' });
      }
      if (this.tabs.getSnapshot().tabs[source.tab]?.location === source.location) {
        this.tabs.setUnsaved(source.tab, false);
        void source.refresh().catch(() => undefined);
      }
      return;
    }
    if (!session) return;
    if (data.command === 'relayout') {
      session.bounds = undefined;
      this.schedule();
    } else if (data.command === 'draft' && 'dirty' in data && typeof data.dirty === 'boolean') {
      if (this.tabs.getSnapshot().active === session.source.tab && data.dirty) this.tabs.keep();
      this.tabs.setUnsaved(session.source.tab, data.dirty);
    } else if (this.drawn === session) {
      switch (data.command) {
        case 'palette':
          if (palette) {
            session.focus = true;
            this.hideDrawn();
            palette.store.open(palette.opening());
          }
          break;
        case 'nextTab': case 'previousTab':
          session.focus = true;
          this.hideDrawn();
          if (data.command === 'nextTab') this.tabs.next();
          else this.tabs.previous();
          this.schedule();
          break;
      }
    }
  }
}
