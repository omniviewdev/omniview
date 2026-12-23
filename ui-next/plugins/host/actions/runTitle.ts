import type { ActionStore } from './store';
import { isHostActionID } from './types';

/** What a run of history is called: the action's title, or that it is proven to be offered no longer. Nothing where neither is known. */
export type RunTitle = { readonly title: string } | { readonly removed: true };

/** A run as far as its title goes: the action, and how the run stands to the resource whose history it is in. */
export type TitledRun = { readonly actionID: string; readonly role: 'target' | 'affected' | '' };

const REMOVED: RunTitle = Object.freeze({ removed: true });

/**
 * The title of a run in the history of a resource of `type`, from what the window already holds: nothing is read. An action is proven
 * gone only by a list that was read and could have held it, so a run that merely touched the resource proves nothing.
 */
export function runTitle(store: ActionStore, pluginID: string, connection: string, type: string, run: TitledRun): RunTitle | undefined {
  if (isHostActionID(run.actionID)) {
    const entry = store.hostEntry(run.actionID);
    if (entry !== undefined) {
      return { title: entry.label };
    }

    return store.hostState() === 'ready' ? REMOVED : undefined;
  }

  if (run.role !== 'target') {
    return undefined;
  }

  const { state, declared } = store.typeCatalog(pluginID, connection, type);
  if (state !== 'ready') {
    return undefined;
  }

  const descriptor = declared.get(run.actionID);
  return descriptor === undefined ? REMOVED : { title: descriptor.label };
}
