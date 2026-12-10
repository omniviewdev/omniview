import { Call, Events } from '@omniviewdev/runtime/runtime';
import type { ExtensionRootProof } from '@omniviewdev/runtime/internal/extensions-v1';
import { parseAppError } from '@omniviewdev/runtime/ui/v1';
import { Flags } from '@wailsio/runtime';
import { isNativeWindow } from './core/native';
import type { NoticesStore } from './core/notices';
import type { Location, TabId, TabsStore } from './core/tabs';
import type { PaletteBindings } from './palette/host';

export type InlineDetailSource = {
  readonly root: ExtensionRootProof;
  readonly tab: TabId;
  readonly location: Location;
  readonly available: () => boolean;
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
  | { readonly rebind: { readonly sessionId: string; readonly root: ExtensionRootProof } }
  | { readonly rect: Bounds & { readonly sessionId: string; readonly revision: number } }
  | { readonly hide: { readonly sessionId: string; readonly revision: number } }
  | { readonly close: string };

type DocumentState = 'opening' | 'ready' | 'stale';
export type InlineDetailState = DocumentState | 'blocked' | 'unavailable' | 'withdrawn';

type ReadAccess = {
  readonly location: Location;
  readonly root: ExtensionRootProof;
  readonly withdrawn: boolean;
  readonly revision: number;
};

type Notice = {
  readonly sequence: number;
  readonly sourceReceipt?: string | undefined;
  readonly attempt?: number | undefined;
  readonly command: string;
  readonly dirty?: boolean | undefined;
};

type Outlet = { readonly element: HTMLElement; readonly status: (state: InlineDetailState) => void };

type Session = {
  readonly id: string;
  source: InlineDetailSource;
  bound: InlineDetailSource | undefined;
  attempted: ExtensionRootProof | undefined;
  pending: boolean;
  cursor: number;
  write: number | undefined;
  released: boolean;
  outlet: Outlet | undefined;
  state: DocumentState;
  release: (() => void) | undefined;
  revision: number;
  bounds: string | undefined;
};

const transport = {
  send: async (request: Request): Promise<void> => {
    await Call.ByName('github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper.ResourceEditor', JSON.stringify(request));
  },
  status: async (id: string, after: number): Promise<readonly Notice[]> =>
    (await Call.ByName('github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper.ResourceEditorStatus', id, after) as readonly Notice[] | null) ?? [],
  watch: (wake: () => void): (() => void) => Events.On('resource:editor-command', wake),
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
function boundsOf(shell: HTMLElement, outlet: HTMLElement): Bounds | 'unsupported' | undefined {
  if (document.hidden || !shell.contains(outlet) || !outlet.closest('[data-page-layer="shown"]') ||
    outlet.closest('[hidden], [inert]') || shell.hasAttribute('data-resizing') ||
    document.querySelector(modal) || (window.CSS?.supports('selector(:popover-open)') && document.querySelector(popovers))) {
    return undefined;
  }
  const frame = outlet.closest('[data-shell-part="frame"][data-rail][data-sidebar]');
  if (outlet.getClientRects().length === 0) return undefined;
  if (frame === null) return 'unsupported';
  const panel = shell.querySelector<HTMLElement>('[data-shell-part="panel"]:not([hidden])');
  if (panel?.hasAttribute('data-maximized')) return undefined;
  const { x, y, width, height } = outlet.getBoundingClientRect();
  if (width <= 0 || height <= 0) return undefined;
  return {
    x, y, width, height, viewportWidth: window.innerWidth, viewportHeight: window.innerHeight,
    inspector: frame.hasAttribute('data-inspector'), panelHeight: panel?.getBoundingClientRect().height ?? 0,
  };
}

/** Decide whether to ask native to rebind, never whether disclosure or writing is permitted. */
function sameDocument(before: InlineDetailSource, next: InlineDetailSource): boolean {
  const left = before.root.reference;
  const right = next.root.reference;
  const a = left.address;
  const b = right.address;
  return before.location === next.location && before.root.owner === next.root.owner && before.root.connection === next.root.connection &&
    before.root.viewId === next.root.viewId && before.root.rowKey === next.root.rowKey && left.incarnation === right.incarnation &&
    a.provider === b.provider && a.authority === b.authority && a.type === b.type && a.id === b.id &&
    a.scope.length === b.scope.length && a.scope.every(entry =>
      b.scope.some(value => value.dimension === entry.dimension && value.value === entry.value));
}

function sameReceipt(before: ExtensionRootProof, next: ExtensionRootProof): boolean {
  return before.viewId === next.viewId && before.viewGeneration === next.viewGeneration && before.rowKey === next.rowKey;
}

/** One layout owner per shell window. An Activity may hide its outlet without throwing away the separate native document. */
export class InlineDetailLayout {
  private readonly sessions = new Map<TabId, Session>();
  private readonly byID = new Map<string, Session>();
  private readonly reads = new Map<TabId, ReadAccess>();
  private readonly accessListeners = new Set<() => void>();
  private shell: HTMLElement | undefined;
  private drawn: Session | undefined;
  private frame: number | undefined;
  private resize: ResizeObserver | undefined;
  private observed: HTMLElement | undefined;
  private wake: (() => void) | undefined;

  constructor(private readonly tabs: TabsStore, private readonly channel = transport) {}

  readonly subscribeRead = (changed: () => void): (() => void) => {
    this.accessListeners.add(changed);
    return () => { this.accessListeners.delete(changed); };
  };

  read(tab: TabId, location: Location): ReadAccess | undefined {
    const access = this.reads.get(tab);
    return access?.location === location ? access : undefined;
  }

  recover(source: InlineDetailSource, refresh = false): void {
    const access = this.read(source.tab, source.location);
    if (!access?.withdrawn || (!refresh && sameReceipt(access.root, source.root)) || !source.current()) return;
    this.session(source);
    this.schedule();
  }

  withdraw(tab: TabId, location: Location, denied: boolean): void {
    const session = this.sessions.get(tab);
    if (session?.source.location !== location) return;
    if (denied) this.deny(session, session.source.root);
    else this.remove(session);
  }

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
      for (const [tab, access] of this.reads) {
        if (snapshot.tabs[tab]?.location !== access.location) this.reads.delete(tab);
      }
      schedule();
    });
    const unpalette = palette?.store.subscribe(() => {
      if (palette.store.getSnapshot().open) this.hideDrawn();
      schedule();
    });
    let listening = true;
    let draining = false;
    let queued = false;
    const drain = async () => {
      queued = true;
      if (draining) return;
      draining = true;
      while (listening && queued) {
        queued = false;
        for (const session of [...this.byID.values()]) {
          if (!session.bound) continue;
          const received = await this.channel.status(session.id, session.cursor).catch(() => []);
          if (!listening || this.byID.get(session.id) !== session) continue;
          for (const notice of received) {
            if (notice.sequence <= session.cursor) continue;
            session.cursor = notice.sequence;
            this.command(session, notice, palette, notices);
          }
        }
      }
      draining = false;
    };
    const wake = () => { void drain(); };
    this.wake = wake;
    const unlisten = this.channel.watch(wake);
    schedule();
    return () => {
      listening = false;
      this.wake = undefined;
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
      this.byID.clear();
      this.reads.clear();
    };
  }

  mount(source: InlineDetailSource, outlet: Outlet): () => void {
    const access = this.read(source.tab, source.location);
    if (access?.withdrawn && sameReceipt(access.root, source.root)) {
      outlet.status('withdrawn');
      return () => undefined;
    }
    const session = this.session(source);
    session.outlet = outlet;
    // Native checks this marker for alignment with its immutable slot, not to grant write authority.
    outlet.element.dataset.inlineSession = session.id;
    outlet.status(session.state === 'ready' ? 'opening' : session.state);
    this.schedule();
    return () => {
      if (session.outlet !== outlet) return;
      session.outlet = undefined;
      delete outlet.element.dataset.inlineSession;
      if (session === this.drawn) this.hideDrawn();
      this.schedule();
    };
  }

  private session(source: InlineDetailSource): Session {
    let session = this.sessions.get(source.tab);
    if (session && !sameDocument(session.source, source)) {
      this.remove(session);
      session = undefined;
    }
    if (session === undefined) {
      session = { id: crypto.randomUUID(), source, bound: undefined, attempted: undefined, pending: false,
        cursor: 0, write: undefined, released: false, outlet: undefined, state: 'opening', release: undefined, revision: 0, bounds: undefined };
      this.sessions.set(source.tab, session);
      this.byID.set(session.id, session);
      this.watchSource(session);
    } else if (!sameReceipt(session.source.root, source.root)) {
      session.source = source;
      this.watchSource(session);
      this.suspend(session);
    }
    return session;
  }

  private watchSource(session: Session): void {
    session.release?.();
    const source = session.source;
    session.release = source.watch(() => {
      if (session.source !== source) return;
      if (!source.available()) this.deny(session, source.root);
      else if (!source.current()) this.suspend(session);
    });
  }

  private suspend(session: Session): void {
    if (session === this.drawn) this.hideDrawn();
    session.state = 'stale';
    session.outlet?.status('stale');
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
    session.outlet?.status(session.state === 'ready' ? 'opening' : session.state);
    void this.channel.send({ hide: { sessionId: session.id, revision: ++session.revision } }).catch(() => undefined);
  }

  private deny(session: Session, root: ExtensionRootProof, clearDraft = true): void {
    const { tab, location } = session.source;
    const prior = this.read(tab, location);
    this.reads.set(tab, { location, root, withdrawn: true, revision: prior?.withdrawn ? prior.revision : (prior?.revision ?? 0) + 1 });
    this.remove(session, 'withdrawn');
    if (clearDraft) this.tabs.setUnsaved(tab, false);
    for (const listener of this.accessListeners) listener();
  }

  private remove(session: Session, status: InlineDetailState = 'unavailable'): void {
    if (this.sessions.get(session.source.tab) !== session) return;
    this.sessions.delete(session.source.tab);
    if (session === this.drawn) this.hideDrawn();
    session.release?.();
    if (!session.bound && !session.pending) {
      this.byID.delete(session.id);
    } else if (session.bound && !session.released) {
      void this.channel.send({ close: session.id }).catch(() => undefined);
    }
    session.outlet?.status(status);
  }

  private admit(session: Session, shell: HTMLElement): void {
    const source = session.source;
    const prior = session.bound;
    session.attempted = source.root;
    session.pending = true;
    const theme = getComputedStyle(shell).colorScheme === 'light' ? 'light' : 'dark';
    const identity = { sessionId: session.id, root: source.root };
    void this.channel.send(prior ? { rebind: identity } : { open: { ...identity, theme } }).then(() => {
      session.pending = false;
      session.bound = source;
      this.wake?.();
      if (this.sessions.get(source.tab) !== session) {
        if (!prior) void this.channel.send({ close: session.id }).catch(() => undefined);
        return;
      }
      session.state = session.source === source && source.current() ? 'ready' : 'stale';
      if (session.state === 'ready') {
        const access = this.read(source.tab, source.location);
        if (access?.withdrawn) {
          this.reads.set(source.tab, { ...access, withdrawn: false });
          for (const listener of this.accessListeners) listener();
        }
      }
      session.outlet?.status(session.state === 'ready' ? 'opening' : session.state);
      this.schedule();
    }, (error: unknown) => {
      session.pending = false;
      if (this.sessions.get(source.tab) !== session) {
        if (!prior) this.byID.delete(session.id);
        return;
      }
      if (session.source === source && source.current()) {
        const { code } = parseAppError(error);
        if (!prior && code === 'UNSUPPORTED') {
          this.remove(session);
        } else if (prior && (code === 'CONFLICT' || code === 'CANCELLED' || code === 'RESET_REQUIRED' || code === 'UNAVAILABLE')) {
          this.suspend(session);
          if ((code === 'CONFLICT' || code === 'RESET_REQUIRED') && sameReceipt(prior.root, source.root)) {
            void source.refresh().catch(() => undefined);
          }
        } else {
          this.deny(session, source.root);
        }
      } else {
        this.suspend(session);
        this.schedule();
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
    const recovering = session && this.read(session.source.tab, session.source.location)?.withdrawn;
    if (!shell || !session || (!bounds && !recovering)) {
      this.hideDrawn();
      return;
    }
    if (!session.source.available()) {
      this.deny(session, session.source.root);
      return;
    }
    if (!session.source.current()) {
      this.suspend(session);
      return;
    }
    if (session.pending) return;
    if (session.attempted !== session.source.root) {
      this.admit(session, shell);
      return;
    }
    if (session.state !== 'ready' || !bounds || recovering) return;
    if (bounds === 'unsupported') {
      this.hideDrawn();
      session.outlet?.status('blocked');
      return;
    }
    if (this.drawn !== session) {
      if (this.drawn) this.hideDrawn();
      this.drawn = session;
    }
    const key = JSON.stringify(bounds);
    if (session.bounds === key) return;
    session.bounds = key;
    const fallback = element?.querySelector<HTMLElement>('[data-inline-fallback]');
    if (fallback) fallback.hidden = true;
    session.outlet?.status('opening');
    const revision = ++session.revision;
    void this.channel.send({ rect: { ...bounds, sessionId: session.id, revision } }).then(
      () => { if (this.drawn === session && revision === session.revision) session.outlet?.status('ready'); },
      (error: unknown) => {
        if (this.drawn !== session || revision !== session.revision) return;
        if (session.source.current() && parseAppError(error).code === 'LAYOUT_UNSUPPORTED') session.outlet?.status('blocked');
        else if (session.source.current()) session.outlet?.status('stale');
        else this.suspend(session);
      },
    );
  }

  private command(session: Session, data: Notice, palette: PaletteBindings | undefined, notices: NoticesStore | undefined): void {
    const bound = session.bound;
    const matching = bound !== undefined && bound.root.viewGeneration === data.sourceReceipt;
    const current = this.sessions.get(session.source.tab) === session;
    if (data.command === 'statusGap' || data.command === 'statusExpired' || data.command === 'expiredWrite') {
      if (data.command !== 'statusExpired' || session.write !== undefined) unknownApply(notices);
      if (current) this.deny(session, session.attempted ?? session.source.root, false);
      this.byID.delete(session.id);
      return;
    }
    if (data.command === 'writePending') {
      session.write = data.attempt;
      return;
    }
    const finished = data.command === 'writeRejected' || data.command === 'applied' || data.command === 'outcomeUnknown';
    if (finished && data.attempt === session.write) session.write = undefined;
    if (data.command === 'withdrawn') session.released = true;
    if (session.released && session.write === undefined) this.byID.delete(session.id);
    if (data.command === 'writeRejected') return;
    if (data.command === 'readDenied' || data.command === 'withdrawn') {
      const attempt = session.attempted;
      if (current && attempt && attempt.viewGeneration === data.sourceReceipt) this.deny(session, attempt);
      else if (current && matching) this.deny(session, bound.root);
      return;
    }
    if (data.command === 'applied' || data.command === 'outcomeUnknown') {
      const source = matching ? bound : undefined;
      const exact = source !== undefined && current && session.source === source && source.current() &&
        this.tabs.getSnapshot().tabs[source.tab]?.location === source.location;
      if (data.command === 'outcomeUnknown') {
        unknownApply(notices);
      } else if (!exact || session !== this.drawn) {
        notices?.notify({ title: 'Changes applied', severity: 'info', initiator: 'user' });
      }
      if (exact) {
        if (data.command === 'applied') this.tabs.setUnsaved(source.tab, false);
        // An unchanged collection receipt can still be re-admitted by an exact native Get.
        session.attempted = undefined;
        this.suspend(session);
        this.schedule();
      }
      return;
    }
    if (!current || !matching) return;
    if (data.command === 'stale' || data.command === 'refreshNeeded') {
      this.suspend(session);
      if (data.command === 'refreshNeeded' && !session.pending && session.source === bound && bound.current()) {
        session.attempted = undefined;
        this.schedule();
      }
    } else if (data.command === 'relayout') {
      session.bounds = undefined;
      this.schedule();
    } else if (data.command === 'draft' && session.source === bound && bound.current() && typeof data.dirty === 'boolean') {
      if (this.tabs.getSnapshot().active === session.source.tab && data.dirty) this.tabs.keep();
      this.tabs.setUnsaved(session.source.tab, data.dirty);
    } else if (this.drawn === session) {
      switch (data.command) {
        case 'palette':
          if (palette) {
            this.hideDrawn();
            palette.store.open(palette.opening());
          }
          break;
        case 'nextTab': case 'previousTab':
          this.hideDrawn();
          if (data.command === 'nextTab') this.tabs.next();
          else this.tabs.previous();
          this.schedule();
          break;
      }
    }
  }
}

function unknownApply(notices: NoticesStore | undefined): void {
  notices?.notify({ title: 'Apply outcome unknown', severity: 'warning', initiator: 'user',
    detail: 'The cluster may have applied the changes. Compare with the latest source before trying again.' });
}
