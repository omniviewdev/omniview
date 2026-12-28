import type { PLACEMENTS, PlacementOf } from '@omniviewdev/runtime/internal/extensions-v2';
import { activePageIn } from '../../../shell/core/context';
import {
  NO_CONTEXT,
  type TabContext,
  type TabsState,
  type TabsStore,
} from '../../../shell/core/tabs';

// The facts of the window's chrome points (`host/status-bar`, `host/top-bar`): what the tab on screen says of where it is. They are the host's own, made from the tab's context (`TabContext`), and no code of a plugin has a part in them. Every one is
// optional: a tab that says nothing of a connection or a resource has none of it, and the member is absent, never an empty string, so that `projectExtension` takes it as unknown. What a fact is, and which facts a point has, is the catalogue's
// (`facts` of every item placement); this file only says where each one comes from, and the compiler and the test of this file hold the two to each other.

/** The facts any item placement of the catalogue has. */
type FactName = {
  [P in PlacementOf<'item'>]: keyof (typeof PLACEMENTS)[P]['facts'];
}[PlacementOf<'item'>];

/** Where each fact comes from: a fact the catalogue lists and no source is made for is a type error, and so is a source of a fact it does not list. A source answers one line of text, or nothing. */
const SOURCES: Readonly<Record<FactName, (context: TabContext) => string | undefined>> = {
  plugin: (context) => context.plugin?.id,
  // The plugin's own key for the connection: it tells connections apart and is never a name.
  connection: (context) => context.connection?.id,
  // As the tab holds them (`type:<provider>/<type>` and the resource's address key): one key for a type across the visual rules, the layout scopes and the rows of a list.
  resourceType: (context) => context.resourceType,
  resourceKey: (context) => context.resourceKey,
};

const NAMES = Object.keys(SOURCES) as readonly FactName[];

/** The outlet's `context` of a chrome point: only the members that exist, frozen. */
export type ChromeFacts = Readonly<Partial<Record<FactName, string>>>;

export const NO_FACTS: ChromeFacts = Object.freeze({});

/** The facts a tab context gives. `before` is returned when they are the same, so that whoever holds the facts places them again only when one changed: a tab's name or its icon is no fact. */
export function chromeFacts(context: TabContext, before: ChromeFacts = NO_FACTS): ChromeFacts {
  if (NAMES.every((name) => SOURCES[name](context) === before[name])) {
    return before;
  }

  const facts: Partial<Record<FactName, string>> = {};
  let any = false;
  for (const name of NAMES) {
    const value = SOURCES[name](context);
    if (value !== undefined) {
      facts[name] = value;
      any = true;
    }
  }

  return any ? Object.freeze(facts) : NO_FACTS;
}

type ChromeTabs = Pick<TabsStore, 'getSnapshot' | 'subscribeTo' | 'selectors'>;

/**
 * The tab the chrome reads: the tab on screen, as the window's other readers have it (`activePageIn`), and the context the strip draws for it, which is the same object for as long as it says the same. Split tab groups change this one function to read the focused
 * group's tab: no other file reads "the tab on screen" for the chrome.
 */
const activeContext = (tabs: ChromeTabs, state: TabsState): TabContext => {
  const active = activePageIn(tabs, state)?.tabId;
  return (
    (active === undefined ? undefined : tabs.selectors.stripItem(state, active)?.context) ??
    NO_CONTEXT
  );
};

/** The facts as an external store: the same object while they are the same, and the listener is called for a change of the tab on screen or of what it says, which may change none of them. */
export type ChromeFactsStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => ChromeFacts;
};

export function createChromeFacts(tabs: ChromeTabs): ChromeFactsStore {
  let facts = NO_FACTS;
  return {
    getSnapshot: () => (facts = chromeFacts(activeContext(tabs, tabs.getSnapshot()), facts)),
    subscribe: (listener) =>
      tabs.subscribeTo(
        (state) => activeContext(tabs, state),
        () => {
          listener();
        },
      ),
  };
}
