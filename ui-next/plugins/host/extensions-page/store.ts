import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import { line } from '../../../shell/core/notices/text';
import type { PluginSource } from '../../loader/pluginSource';
import type { ExtensionAuthority, Selector } from '../extensions/extensionAuthority';
import type { ExtensionSettings, SwitchWrite } from '../extensions/extensionSettings';
import { contributorName } from '../notices/notices';
import type { PluginEntry } from '../../loader/pluginStore';
import {
  buildExtensionsView,
  developed,
  developedLabels,
  labelKey,
  NO_FILTER,
  selectorKey,
  type EntryRow,
  type ExtensionsFilter,
  type ExtensionsView,
  type LabelAsk,
  type ServedTypes,
} from './model';

// What the Extensions page holds (EX5b): the view it draws, what the person chose to see, and what came of their last switch. A framework-free store over the authority, its diagnostics, the window's switches and its plugins, so that the page costs nothing while it is not on screen:
// it listens to those four only while somebody listens to it (a page that is hidden holds no subscription: React releases its effects), builds nothing until it is read, and builds again, once, when one of them changes or the person chooses.

/** What the last switch came to, when it came to anything the person must know: the host saved a change and did not take it into effect, or refused it. Nothing when it worked. */
export type Feedback = {
  readonly tone: 'warning' | 'error';
  readonly title: string;
  readonly text: string;
};

export type ExtensionsSnapshot = {
  readonly view: ExtensionsView;
  readonly filter: ExtensionsFilter;
  /** The host's switch for every extension is on (it is, until a person turns it off). */
  readonly enabled: boolean;
  /** The host started with every extension turned off, which wins over the switch. */
  readonly startupOff: boolean;
  /** Whether this window can change the switches at all. */
  readonly switchable: boolean;
  readonly feedback: Feedback | undefined;
  /** The types that the plugins in development name. The same array while they are the same. */
  readonly asks: readonly Selector[];
  /** The label keys that they name, to ask the host of. */
  readonly labelAsks: readonly LabelAsk[];
};

export type ExtensionsStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => ExtensionsSnapshot;
  readonly setFilter: (next: ExtensionsFilter) => void;
  /** Turns one extension on or off, as the person asked. The write is the host's: what comes of it is told in `feedback`, and the switch shows what is live. */
  readonly toggle: (
    row: Pick<EntryRow, 'offer' | 'label' | 'contributorName'>,
    on: boolean,
  ) => Promise<void>;
  /** Turns every extension on or off. */
  readonly setEnabled: (on: boolean) => Promise<void>;
  readonly dismiss: () => void;
  /** Takes what the open connections say of `asks`. */
  readonly setServed: (served: ServedTypes) => void;
};

export type ExtensionsStoreDeps = {
  readonly authority: Pick<
    ExtensionAuthority,
    | 'catalogue'
    | 'subscribeCatalogue'
    | 'diagnostics'
    | 'sourceName'
    | 'sourceInfo'
    | 'backendCalls'
    | 'declaredPoint'
    | 'startupOverride'
  >;
  /** Absent: the window has no switches. The table says so and changes none. */
  readonly settings: Pick<
    ExtensionSettings,
    'getSnapshot' | 'subscribe' | 'setOfferOff' | 'setEnabled'
  > | null;
  readonly plugins: Pick<PluginSource, 'getSnapshot' | 'subscribe'>;
};

const NOTHING_OFF = Object.freeze({ enabled: true, disabled: new Set<string>() });
const NO_SWITCHES = 'This window does not keep the switches.';

/** What a refusal of the host says, in its own words: the class of the error's sentence, never a thrown value's own text. */
function refusalOf(error: unknown): string {
  return line(parseAppError(error).detail, 200);
}

/** What the host said of a change that it saved and did not take into effect, for the person. */
const notApplied = (what: string, wanted: string, { message }: SwitchWrite): Feedback => ({
  tone: 'warning',
  title: `${what} is not ${wanted} yet`,
  text: line(message, 300),
});

function noOverview(entries: readonly PluginEntry[], named: readonly string[]): boolean {
  const ids = named.length > 0 ? named : entries.map((entry) => entry.id);
  return (
    ids.length > 0 &&
    ids.every((id) => {
      const entry = entries.find((candidate) => candidate.id === id);
      return (
        entry?.phase === 'ready' &&
        !Object.values(entry.contribution.pages).some((page) => page.kind === 'overview')
      );
    })
  );
}

export function createExtensionsStore({
  authority,
  settings,
  plugins,
}: ExtensionsStoreDeps): ExtensionsStore {
  const listeners = new Set<() => void>();
  let filter = NO_FILTER;
  let feedback: Feedback | undefined;
  let served: ServedTypes = new Map();
  let asks: readonly Selector[] = [];
  let labelAsks: readonly LabelAsk[] = [];
  let revision = 0;
  let cached: { readonly revision: number; readonly value: ExtensionsSnapshot } | undefined;
  let stops: Array<() => void> = [];

  const changed = (): void => {
    revision += 1;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const build = (): ExtensionsSnapshot => {
    const switches = settings?.getSnapshot() ?? NOTHING_OFF;
    const catalogue = authority.catalogue();
    const named = developed(catalogue, (id) => authority.sourceInfo(id));
    if (named.map(selectorKey).join() !== asks.map(selectorKey).join()) {
      asks = named;
    }

    const labels = developedLabels(catalogue, (id) => authority.sourceInfo(id));
    if (labels.map(labelKey).join() !== labelAsks.map(labelKey).join()) {
      labelAsks = labels;
    }

    const view = buildExtensionsView(
      {
        noOverview: (named) => noOverview(plugins.getSnapshot(), named),
        catalogue,
        served,
        records: authority.diagnostics.getSnapshot().records,
        name: (id) => line(contributorName(plugins.getSnapshot(), authority, id), 256),
        source: (id) => authority.sourceInfo(id),
        calls: (id) => authority.backendCalls(id),
        declared: (point) => authority.declaredPoint(point),
        switches,
        ...(settings === null ? { unswitchable: NO_SWITCHES } : {}),
      },
      filter,
    );
    return {
      view,
      filter,
      enabled: switches.enabled,
      startupOff: authority.startupOverride(),
      switchable: settings !== null,
      feedback,
      asks,
      labelAsks,
    };
  };

  const write = async (done: Promise<SwitchWrite>, what: string, wanted: string): Promise<void> => {
    try {
      const result = await done;
      feedback = result.applied ? undefined : notApplied(what, wanted, result);
    } catch (error) {
      feedback = { tone: 'error', title: `Couldn't change ${what}`, text: refusalOf(error) };
    }

    changed();
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        // The first listener starts the listening, and what was built before it may be what a change since made stale: the next read builds again.
        stops = [
          authority.subscribeCatalogue(changed),
          authority.diagnostics.subscribe(changed),
          plugins.subscribe(changed),
          ...(settings === null ? [] : [settings.subscribe(changed)]),
        ];
        revision += 1;
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          for (const stop of stops) {
            stop();
          }

          stops = [];
        }
      };
    },
    getSnapshot: () => {
      if (cached?.revision !== revision) {
        cached = { revision, value: build() };
      }

      return cached.value;
    },
    setFilter: (next) => {
      filter = next;
      changed();
    },
    toggle: async (row, on) => {
      if (settings === null) {
        return;
      }

      await write(
        settings.setOfferOff(row.offer, !on),
        `${row.contributorName} › ${row.label}`,
        on ? 'on' : 'off',
      );
    },
    setEnabled: async (on) => {
      if (settings !== null) {
        await write(settings.setEnabled(on), 'Extensions', on ? 'on' : 'off');
      }
    },
    setServed: (next) => {
      if (
        next.size !== served.size ||
        [...next].some(([key, { words }]) => served.get(key)?.words !== words)
      ) {
        served = next;
        changed();
      }
    },
    dismiss: () => {
      if (feedback !== undefined) {
        feedback = undefined;
        changed();
      }
    },
  };
}
