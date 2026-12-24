import { createContext } from 'react';
import * as TelemetryBinding from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/telemetry/telemetrybinding';

// What the buttons of the Privacy & diagnostics page ask of the host (plan 01 §2.3, §2.9): the telemetry catalogue, the diagnostics folder shown in the file
// manager, and the sent ledger. The host decides which folder: the page never names a path.

export type PrivacyActions = {
  /** The telemetry catalogue, in Markdown: the generated list of everything Omniview may record and what each level uploads. */
  readonly catalog: () => Promise<string>;
  /** Shows the diagnostics folder in the file manager; rejects when it was not shown. */
  readonly openDiagnosticsFolder: () => Promise<void>;
  /** The payloads the upload endpoint accepted in the last week, as JSON lines (`{signal, time, body}`), oldest first; empty when nothing was sent. */
  readonly sent: () => Promise<string>;
};

/** The host itself, through its telemetry binding. */
export const hostPrivacyActions: PrivacyActions = {
  catalog: async () => TelemetryBinding.Catalog(),
  openDiagnosticsFolder: async () => TelemetryBinding.OpenDiagnosticsFolder(),
  sent: async () => TelemetryBinding.Sent(),
};

/** The actions the Privacy page uses: the host's, unless a test hands it others. */
export const PrivacyActionsContext = createContext<PrivacyActions>(hostPrivacyActions);
