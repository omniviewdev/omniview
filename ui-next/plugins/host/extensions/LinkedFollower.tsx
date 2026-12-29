import { PluginGraphClient } from '@omniviewdev/runtime/api';
import { Events } from '@wailsio/runtime';
import type { ConnectionNames } from '../../../shell/connections/connectionName';
import type { ExtensionAuthority } from './extensionAuthority';
import type { LinkedObject } from './extensionMenu';
import type { RelationshipsSource } from '../relationships/port';
import { relationshipsPortOf } from '../relationships/port';
import type { RelationshipsRequest } from '../relationships/read';
import { useLinkedContributions } from './useLinkedContributions';

// The reads of the contributors to a detail page, as something the page draws: the entry of the window holds none of their code, which comes with the first detail page that has a subject.

/** What a detail page gives the reads: the object it shows, what the Relationships section reads it through, and the names of the connections. */
export type LinkedPage = {
  readonly menu: LinkedObject;
  readonly subject: RelationshipsRequest;
  readonly relationships: RelationshipsSource;
  readonly names: ConnectionNames;
};

export default function LinkedFollower({
  authority,
  visit,
  page: { subject, relationships, names },
}: {
  readonly authority: ExtensionAuthority;
  readonly visit: Record<string, unknown>;
  readonly page: LinkedPage;
}): null {
  useLinkedContributions(authority, visit, subject, {
    port: async () => relationshipsPortOf(relationships),
    weakLinks: relationships.weakLinks,
    // oxlint-disable-next-line typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away
    read: (contributor, target, request) =>
      PluginGraphClient.Contribution(contributor, target, request),
    labelOf: (plugin, connection) => names.listed(plugin, connection) ?? connection,
    changes: (changed) => {
      const told = ({
        data,
      }: {
        data: { readonly pluginID: string; readonly connectionID: string };
      }) => {
        changed(data.pluginID, data.connectionID);
      };

      const stops = [
        Events.On('connection/status', told),
        Events.On('resource/linked/changed', told),
      ];
      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
  });
  return null;
}
