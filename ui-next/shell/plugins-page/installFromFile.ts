import type { EventSource } from '../../plugins/loader/lifecycle';
import type { PluginsModel } from './core/model';
import type { InventoryEntry } from './core/types';
import type { PluginsPageDeps } from './PluginsPage';

// One install from a file, read with its own code when the person chooses it: what the page says while the host installs, and which plugin it shows afterwards.

type FileInstall = {
  readonly install: NonNullable<PluginsPageDeps['local']>['installFile'];
  readonly events: EventSource;
  readonly model: PluginsModel;
  /** What the page says the host is doing; undefined when it has nothing to say. */
  readonly working: (line: string | undefined) => void;
};

export async function installFromFile({ install, events, model, working }: FileInstall) {
  // The host says when it begins to install, which is after the person's answer; the install takes a few seconds.
  const stop = events.On('plugin/install_started', ({ data }) => {
    const { name, version } = data as InventoryEntry['metadata'];
    working(`Installing ${name} ${version}…`);
  });
  try {
    const installed = await install();
    if (installed) {
      show(model, installed.id);
    }

    return installed;
  } finally {
    stop();
    working(undefined);
  }
}

/** Selects the plugin once the list holds it. */
function show(model: PluginsModel, id: string): void {
  if (model.row(id) !== undefined) {
    model.select(id);
    return;
  }

  const stop = model.subscribe(() => {
    if (model.row(id) !== undefined) {
      stop();
      model.select(id);
    }
  });
}
