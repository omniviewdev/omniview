import { createContext } from 'react';
import * as TelemetryBinding from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/telemetry/telemetrybinding';

// What the buttons of the Privacy & diagnostics page ask of the host (plan 01 §2.3): the telemetry catalogue, and the diagnostics folder shown in the file
// manager. The host decides which folder: the page never names a path.

export type PrivacyActions = {
  /** The telemetry catalogue, in Markdown: the generated list of everything Omniview may record and what each level uploads. */
  readonly catalog: () => Promise<string>;
  /** Shows the diagnostics folder in the file manager; rejects when it was not shown. */
  readonly openDiagnosticsFolder: () => Promise<void>;
};

/** The host itself, through its telemetry binding. */
export const hostPrivacyActions: PrivacyActions = {
  catalog: async () => TelemetryBinding.Catalog(),
  openDiagnosticsFolder: async () => TelemetryBinding.OpenDiagnosticsFolder(),
};

/** The actions the Privacy page uses: the host's, unless a test hands it others. */
export const PrivacyActionsContext = createContext<PrivacyActions>(hostPrivacyActions);
