import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { PluginUpdate, PluginUpdateRefusal, UpdateClient } from './types';

// The pass of "Update all": a chunk of its own, loaded at the press.

/** `installed` are the offers that the pass installed. */
export type UpdatePass = {
  readonly updated: number;
  readonly refused: readonly PluginUpdateRefusal[];
  readonly installed: ReadonlySet<PluginUpdate>;
};

export type Pass = {
  readonly install: UpdateClient['install'];
  /** Reads the offers of the host again. */
  readonly read: () => Promise<void>;
  readonly offers: () => readonly PluginUpdate[];
  /** The plugin that is next, and how many are left with it. */
  readonly at: (name: string, left: number) => void;
};

/**
 * Installs the updates that were listed at the press, one at a time, in the host's order: owners before borrowers. The offer is read again before each, because an install may start another plugin again, which
 * binds that plugin's offer anew. Only the release that was listed is installed; one that changed meanwhile stays listed for the next press. What failed is tried again while another still succeeds, since an
 * owner's update is what its borrower waits for. Every further round installs at least one, so the pass ends.
 */
export async function updateEach(
  listed: readonly PluginUpdate[],
  { install, read, offers, at }: Pass,
): Promise<UpdatePass> {
  const refused = new Map<string, PluginUpdateRefusal>();
  const installed = new Set<PluginUpdate>();
  let pending = listed;
  let updated = 0;
  let progressed = true;
  while (progressed && pending.length > 0) {
    progressed = false;
    const again: PluginUpdate[] = [];
    for (const [index, shown] of pending.entries()) {
      at(shown.name, pending.length - index + again.length);
      await read();
      const offer = offers().find(
        ({ pluginID, version, channel, registry, artifactChecksum }) =>
          pluginID === shown.pluginID &&
          version === shown.version &&
          channel === shown.channel &&
          registry === shown.registry &&
          artifactChecksum === shown.artifactChecksum,
      );
      if (offer === undefined) {
        continue;
      }

      try {
        await install(offer.pluginID, offer.release);
        installed.add(offer);
        updated += 1;
        progressed = true;
        refused.delete(shown.pluginID);
      } catch (error) {
        const problem = parseAppError(error);
        if (problem.code === 'DECLINED') {
          // The person kept what runs in the plugin: it stays listed, and this pass does not ask again.
          refused.delete(shown.pluginID);
          continue;
        }

        console.warn('[updates] a plugin was not updated', error);
        refused.set(shown.pluginID, { pluginID: shown.pluginID, name: shown.name, problem });
        again.push(shown);
      }
    }

    pending = again;
  }

  await read();
  const still = new Set(offers().map(({ pluginID }) => pluginID));
  // One that changed under the pass and is not offered any more was updated, or removed, elsewhere: it is no failure.
  return {
    updated,
    installed,
    refused: [...refused.values()].filter(
      ({ pluginID, problem }) =>
        problem.type !== 'omniview:plugin/selection-changed' || still.has(pluginID),
    ),
  };
}
