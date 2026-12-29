import type { LinkedResource } from '@omniviewdev/kit';
import type { Contributions, ExtensionViewRoute, ViewWords } from '../../../shell/core/tabs';
import { line } from '../../../shell/core/notices/text';
import type { PluginSource } from '../../loader/pluginSource';
import { resourceRoute } from './resources';

/** The most of a view's words that a title holds. */
const TITLE = 80;

const clean = (value: unknown): string => (typeof value === 'string' ? line(value, TITLE) : '');

/**
 * What a tab is to say of what a view said (`useViewTitle`). An object is named as the window names it: the words of the page that shows it, with the kind that page is of, never the view's. Anything else is its words. `null`: the view has nothing of its own to
 * say any more. `undefined`: what it said names nothing here (an object of another connection, or one that no page shows), and the tab keeps what it says.
 */
export function viewWords(
  title: unknown,
  view: ExtensionViewRoute,
  plugins: PluginSource,
  describe: Contributions['describe'],
): ViewWords | null | undefined {
  if (title === null) {
    return null;
  }

  const said = title as { readonly words?: unknown; readonly resource?: LinkedResource };
  if (said.resource === undefined) {
    const name = clean(said.words);
    return name === '' ? undefined : { name };
  }

  // A connection's key is its plugin's: another plugin's of the same key is another connection.
  if (said.resource.plugin !== view.plugin || said.resource.connection !== view.connection) {
    return undefined;
  }

  const route = resourceRoute(plugins, said.resource);
  const described = route && describe(route);
  const resource = described?.context?.resource;
  const name = clean(resource?.name ?? described?.title);
  const kind = clean(resource?.kind);
  return name === '' ? undefined : { name, ...(kind === '' ? {} : { kind }) };
}

/** The least between two titles of one view: each goes through the tab store. */
const APART_MS = 250;

/** Passes on what a view says at once and then no more often than every `APART_MS`, the last of what it said meanwhile. `stop` passes on at once what waits: a person who moves on at once leaves the tab with the last of it. */
export function spaced(apply: (title: unknown) => void): {
  readonly say: (title: unknown) => void;
  readonly stop: () => void;
} {
  let last = -APART_MS;
  let next: unknown;
  let waiting: ReturnType<typeof setTimeout> | undefined;
  const pass = (): void => {
    waiting = undefined;
    last = performance.now();
    apply(next);
  };

  return {
    say: (title) => {
      next = title;
      if (waiting !== undefined) {
        return;
      }

      // Not the clock of the day, which a person can set back.
      const wait = last + APART_MS - performance.now();
      if (wait <= 0) {
        pass();
      } else {
        waiting = setTimeout(pass, wait);
      }
    },
    stop: () => {
      if (waiting !== undefined) {
        clearTimeout(waiting);
        pass();
      }
    },
  };
}
