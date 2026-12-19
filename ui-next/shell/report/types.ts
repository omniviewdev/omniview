// What the Report a problem window reads and does, as plain types (the host's answers, `internal/telemetry/hub/report` and `backend/window/report.go`). The generated classes fit these structurally, and a test hands the window a client of its own.

export type Category = 'bug' | 'slow' | 'crash' | 'plugin';

export type Launch = {
  readonly requestId: number;
  readonly category: string;
  readonly plugin: string;
  readonly crashId: string;
};

export type FileView = { readonly name: string; readonly size: number };

export type ItemView = {
  readonly id: string;
  readonly title: string;
  readonly size: number;
  readonly records: number;
  readonly replaced: number;
  readonly on: boolean;
  readonly empty: boolean;
  readonly note: string;
  readonly files: readonly FileView[];
};

export type PluginChoice = { readonly id: string; readonly name: string; readonly version: string };

export type CrashChoice = { readonly id: string; readonly service: string; readonly kind: string; readonly fingerprint: string; readonly when: string };

export type Draft = {
  readonly reportId: string;
  readonly category: string;
  readonly plugin: string;
  readonly items: readonly ItemView[];
  readonly totalBytes: number;
  readonly replaced: number;
  readonly hideMore: readonly string[];
  readonly plugins: readonly PluginChoice[];
  readonly crashes: readonly CrashChoice[];
  readonly crashId: string;
  readonly destination: string;
};

export type Form = {
  readonly category: string;
  readonly title: string;
  readonly description: string;
  readonly steps: string;
  readonly plugin: string;
};

export type TreeRow = { readonly depth: number; readonly label: string; readonly detail: string };

export type PreviewFile = {
  readonly name: string;
  readonly kind: string;
  readonly columns: readonly string[];
  readonly rows: ReadonlyArray<readonly string[]>;
  readonly tree: readonly TreeRow[];
  readonly text: string;
  readonly total: number;
  readonly truncated: boolean;
};

export type Preview = { readonly item: string; readonly note: string; readonly files: readonly PreviewFile[] };

export type IssueLink = {
  readonly url: string;
  readonly destination: string;
  readonly prefilled: boolean;
  readonly bodyBytes: number;
  readonly urlBytes: number;
  readonly truncated: boolean;
  readonly opened: boolean;
  readonly body: string;
};

export type SaveResult = { readonly saved: boolean; readonly path: string; readonly bytes: number };

export type RebuildRequest = {
  readonly category: string;
  readonly plugin: string;
  readonly hideMore: readonly string[];
  readonly crashId: string;
};

/** The host's report service. */
export type ReportClient = {
  readonly begin: (launch: { readonly category: string; readonly plugin: string; readonly crashId: string }) => Promise<Draft>;
  readonly rebuild: (request: RebuildRequest) => Promise<Draft>;
  readonly setItem: (id: string, on: boolean) => Promise<Draft>;
  readonly preview: (id: string) => Promise<Preview>;
  readonly saveBundle: (form: Form) => Promise<SaveResult>;
  readonly openIssue: (form: Form) => Promise<IssueLink>;
  readonly discard: () => Promise<void>;
};

/** The window service's request for the window: read once, then followed. */
export type LaunchClient = {
  readonly current: () => Promise<Launch>;
  readonly onLaunch: (listener: (launch: Launch) => void) => () => void;
};

/** What the host's slowness capture holds (`internal/telemetry/capture` Status). */
export type CaptureStatus = {
  readonly state: string;
  readonly mode: string;
  readonly pluginId: string;
  readonly windowSeconds: number;
  readonly endsAt: string;
  readonly notes: readonly string[];
};

/** The host's slowness capture, as the telemetry binding gives it (`TakeSlownessRetro`, `StartSlownessRecording`, `StopSlownessRecording`, `SlownessStatus`). */
export type CaptureClient = {
  readonly retro: () => Promise<CaptureStatus>;
  readonly start: (plugin: string) => Promise<CaptureStatus>;
  readonly stop: () => Promise<CaptureStatus>;
  readonly status: () => Promise<CaptureStatus>;
};
