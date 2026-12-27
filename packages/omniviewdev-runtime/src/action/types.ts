// Handwritten projection of plugin-sdk/pkg/action.

/** Action schemas use exact JSON number lexemes in the renderer. */
export interface Schema<Numeric extends string | number = string> {
  type: 'object';
  description?: string;
  properties?: Readonly<Record<string, SchemaProperty<Numeric>>>;
  required?: readonly string[];
  additionalProperties?: boolean;
}

export type SchemaProperty<Numeric extends string | number = string> = {
  description?: string;
  /** The label in place of the property's key, which stays the name on the wire. */
  title?: string;
  /** What the action uses when the property is not sent, as its JSON text (`false`, `30`, `"fast"`). Absent: none is stated, which is not false or zero. A host shows it and never sends it. */
  default?: string;
  /** Where in a chosen object the value that this parameter sets stands now: a JSON Pointer. Only a parameter of an action that accepts chosen objects has one. */
  path?: string;
} & (
  | Schema<Numeric>
  | { type: 'array'; items?: SchemaProperty<Numeric> }
  | { type: 'string'; enum?: readonly string[]; minLength?: Numeric }
  | { type: 'integer' | 'number'; minimum?: Numeric; maximum?: Numeric }
  | { type: 'boolean' }
);
export type SchemaType = SchemaProperty['type'];

export type ActionScope = 'instance' | 'type' | 'connection' | 'plugin';
export type ActionEffect = 'read' | 'write' | 'destructive' | 'open-ui';
export type ActionCancellation = 'stop' | 'detach';
/** `dryRun`: the plugin answers what the action would change, without running it. */
export type ActionPreviewMode = 'dryRun';

/** The host's reason for a run, never a request parameter. Only a rollback can name the run it undoes. */
export interface ActionOrigin {
  readonly kind: 'fix' | 'rollback';
  readonly checkID: string;
  readonly checkVersion: string;
  readonly findingID: string;
  readonly fixID: string;
  readonly ofRun?: string;
}

export interface ActionConfirmation {
  title: string;
  message?: string;
  label: string;
}
export type ActionScalar =
  | { kind: 'null' }
  | { kind: 'bool'; value: boolean }
  | { kind: 'string'; value: string }
  | { kind: 'int64'; value: string }
  | { kind: 'uint64'; value: string }
  | { kind: 'double'; value: number };
export type ActionCondition = { field: readonly string[] } & (
  | { op: 'equals' | 'notEquals'; value: ActionScalar }
  | { op: 'present' | 'absent'; value?: never }
);
/** Declares that the plugin is asked whether the person's own credential allows the action. The names are the provider's own words for what the action does. */
export interface ActionProviderAccess {
  readonly operations: readonly string[];
}
/**
 * Advisory only: it can disable an item and say why, and it never enables one. `representation` and `when` go together and are
 * absent when only `provider` is declared; `provider` is absent when only conditions are. `reason` is the plugin's text.
 */
export interface ActionAvailability {
  representation?: string;
  when?: readonly ActionCondition[];
  reason: string;
  provider?: ActionProviderAccess;
}
export interface ActionPresentation {
  primary?: boolean;
  palette?: boolean;
  agent?: boolean;
  /** Offered to agents and to no person: no menu, button, palette, batch or shortcut of the host lists it. */
  agentOnly?: boolean;
}
export interface ActionDescriptor {
  id: string;
  label: string;
  description: string;
  /** Words a search matches besides the label and the description: at most 8, each one lowercase word of 1 to 32 characters. */
  keywords?: readonly string[];
  icon: string;
  scope: ActionScope;
  streaming: boolean;
  effect: ActionEffect;
  /** A read action of the same scope whose result fills this action's form with what is true now. */
  formState?: string;
  paramsSchema?: Schema;
  outputSchema?: Schema;
  progressSchema?: Schema;
  hidden?: boolean;
  group?: string;
  order?: number;
  confirmation?: ActionConfirmation;
  availability?: ActionAvailability;
  cancellation?: ActionCancellation;
  deadlineSeconds?: number;
  idempotent?: boolean;
  openWorld?: boolean;
  keybinding?: string;
  presentation?: ActionPresentation;
  bulk?: boolean;
  /** Declared by a plugin that answers a dry run. The host asks; it never runs the action to find out. */
  preview?: ActionPreviewMode;
  /** The plugin that owns the connection a connection action borrows. Connection actions only. */
  connectionOwner?: string;
  /** The types of the owner's objects that a planned action runs on, and whether it takes one or many. The host plans it, asks and writes: it is never run. */
  accepts?: { types: string[]; selection: 'one' | 'many' };
}

export type ActionEventType = 'ready' | 'progress' | 'complete' | 'error' | 'cancelled' | 'unknown';
export interface ActionEvent<Value, Error, Activity> {
  type: ActionEventType;
  data?: Value;
  error?: Error;
  activity?: Activity;
}
export type ActionOutcome = 'succeeded' | 'failed' | 'cancelled' | 'unknown' | 'denied';
