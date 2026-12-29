import { SaveFileDialog, WriteFileContent } from '@omniviewdev/runtime/api';
import type {
  ChecksAnswer,
  ExportAnswer,
} from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import * as checks from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/service';
import { productionFindingApi, type FindingApi } from '../../plugins/host/checks/api';
import { runtimeConnections, type ConnectionsClient } from '../settings/connectionsService';

/** What the Checks page of Settings asks of the host: every request is one JSON text, which the host reads strictly. */
export type ChecksSettingsApi = Pick<
  FindingApi,
  'coverage' | 'suppressions' | 'run' | 'onChange' | 'openLink'
> & {
  /** The checks of a connection's plugin, as the connection runs them, and what of the plugin was not loaded. */
  readonly checks: (encoded: string) => PromiseLike<ChecksAnswer | null>;
  readonly exportSuppressions: (encoded: string) => PromiseLike<ExportAnswer | null>;
  /** Asks the person where, and writes `text` there. A closed dialog writes nothing. */
  readonly save: (name: string, text: string) => Promise<void>;
  readonly connections: ConnectionsClient;
};

export const productionChecksSettingsApi: ChecksSettingsApi = {
  ...productionFindingApi,
  checks: async (encoded) => checks.ListChecks(encoded),
  exportSuppressions: async (encoded) => checks.ExportSuppressions(encoded),
  save: async (name, text) => {
    const path = await SaveFileDialog({
      title: 'Export suppressions',
      defaultFilename: name,
      filters: [{ displayName: 'YAML files (*.yaml)', pattern: '*.yaml' }],
      defaultDirectory: '',
      showHiddenFiles: false,
      canCreateDirectories: true,
      resolvesAliases: false,
      treatPackagesAsDirectories: false,
    });
    if (path !== '') {
      await WriteFileContent(path, text);
    }
  },
  connections: runtimeConnections,
};
