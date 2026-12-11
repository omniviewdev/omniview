import type { ResourceReference } from '@omniviewdev/runtime/ui/v1';

export type AuditLogConnector = { readonly id: string; readonly label: string; readonly kind: string };
export type AuditLogSource = { readonly id: string; readonly label: string; readonly connectors: readonly AuditLogConnector[] };

export type AuditLogState = {
  readonly state: string;
  readonly revision?: string;
  readonly sources?: readonly AuditLogSource[];
  readonly activeSourceID?: string;
  readonly activeConnectorID?: string;
  readonly activeLabel?: string;
  readonly activeTypes?: readonly string[];
  readonly activeScopes?: readonly string[];
};

export type AuditLogConnect = {
  readonly pluginID: string;
  readonly connectionID: string;
  readonly sourceID: string;
  readonly connectorID: string;
  readonly resourceType: string;
  readonly scope: string;
  readonly expectedRevision: string;
  readonly reference?: ResourceReference;
};

/** The host's setup operations. Nothing from the native chooser is returned to the webview. */
export type AuditLogConfiguration = {
  readonly state: (pluginID: string, connectionID: string, signal: AbortSignal) => PromiseLike<AuditLogState>;
  readonly connect: (request: AuditLogConnect, signal: AbortSignal) => PromiseLike<AuditLogState>;
  readonly disconnect: (pluginID: string, connectionID: string, sourceID: string, expectedRevision: string, signal: AbortSignal) => PromiseLike<AuditLogState>;
  readonly follow: (pluginID: string, onChange: () => void) => () => void;
};
