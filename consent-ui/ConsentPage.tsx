import { useEffect, useLayoutEffect, useRef, useState, type ComponentType } from 'react';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { guardHeldKeys } from '../ui-next/shell/heldKey';
import styles from './ConsentPage.module.css';
import {
  isScope,
  readDependentCounts,
  readLinkedEvidence,
  readNativeDetails,
  type DependentCounts,
  type LinkedEvidence,
  type NativeDetails,
  type NativeStage,
  type Scope,
} from './NativeArguments';

const REQUEST_PATH = '/__omniview_consent/request';
const ANSWER_PATH = '/__omniview_consent/answer';
const TOO_EARLY = 425;
const RENDERED_PATH = '/__omniview_consent/rendered';
const PAINTED_PATH = '/__omniview_consent/painted';
const RESIZE_PATH = '/__omniview_consent/resize';
const ALIVE_PATH = '/__omniview_consent/alive';
const privateFetch = { cache: 'no-store', credentials: 'omit', redirect: 'error' } as const;

const requestFields = [
  'id',
  'title',
  'message',
  'effect',
  'sessionID',
  'credentialID',
  'mcpName',
  'pluginName',
  'connectionName',
  'argumentsJSON',
  'incarnation',
] as const;
// The members of access.Subject, access.Origin, access.RunContext, access.EvidenceRow and access.Change, as Go encodes them.
const subjectFields = ['name', 'kind', 'meta'] as const;
const originFields = [
  'kind',
  'checkID',
  'checkVersion',
  'findingID',
  'fixID',
  'evidenceHash',
  'ofRun',
] as const;
const contextFields = [
  'checkID',
  'checkTitle',
  'message',
  'evidence',
  'verification',
  'changes',
  'omittedChanges',
  'previewedAt',
  'unchecked',
  'serverChanges',
  'omittedServerChanges',
  'notes',
  'warnings',
  'suggestedBy',
] as const;
const noteFields = ['text', 'source'] as const;
// The host's bounds of a fix run's notes, and the SDK's of a preview's warnings.
const MAX_NOTES = 5;
const MAX_WARNINGS = 8;
const MAX_NOTE_LENGTH = 256;
// access.Borrowed, as Go encodes it.
const borrowedFields = ['asks', 'asksID', 'owner', 'ownerID'] as const;
const evidenceFields = ['label', 'value'] as const;
const changeFields = ['path', 'name', 'op', 'before', 'after'] as const;
const changeOps = ['add', 'replace', 'remove'] as const;
// invocation.Target is encoded with these Go field names. The values are strings, not JS numbers.
const targetFields = ['Provider', 'Connection', 'ResourceType', 'Object', 'Action'] as const;
type Target = Readonly<Record<(typeof targetFields)[number], string>> & {
  readonly Scope: Readonly<Record<string, string>> | null;
};
type JsonObject = Readonly<Record<string, unknown>>;

/** One parameter as the question says it. `default` marks a value nothing was sent for, which the action's schema states. */
export type Given = {
  readonly name: string;
  readonly value: string;
  readonly default?: true;
  readonly label?: string;
  /** Nothing was sent and no default is stated: there is no value. */ readonly unset?: true;
};

const TILE_TONES = ['blue', 'purple', 'teal', 'pink', 'neutral', 'orange', 'green', 'red'] as const;

/** How the host draws a connection, from its own record of it: access.ConnectionTile. No plugin and no caller says it. */
export type ConnectionTile = {
  readonly letters: string;
  readonly icon?: string;
  /** A picture that the host stored, as the data URL of a PNG; `mask` says that it is a glyph. */
  readonly src?: string;
  readonly mask?: true;
  readonly tone?: (typeof TILE_TONES)[number];
};

/** The word of a connection for its environment, by the host's own record of it: access.ConnectionEnvironment. */
export type ConnectionEnvironment = {
  readonly word: string;
  /** All of the word, where `word` is cut. */
  readonly whole?: string;
  readonly production?: boolean;
  readonly doubt?: 'replaced' | 'unconfirmed' | 'unread';
};

const isEnvironment = (value: unknown): value is ConnectionEnvironment =>
  isJsonObject(value) &&
  hasOnly(value, ['word', 'whole', 'production', 'doubt']) &&
  isText(value.word) &&
  value.word !== '' &&
  (value.whole === undefined || isText(value.whole)) &&
  (value.production === undefined || typeof value.production === 'boolean') &&
  (value.doubt === undefined ||
    value.doubt === 'replaced' ||
    value.doubt === 'unconfirmed' ||
    value.doubt === 'unread');

const isTile = (value: unknown): value is ConnectionTile =>
  isJsonObject(value) &&
  hasOnly(value, ['letters', 'icon', 'src', 'mask', 'tone']) &&
  isText(value.letters) &&
  isOptionalText(value.icon) &&
  (value.src === undefined ||
    (isText(value.src) && /^data:image\/png;base64,[\w+/=]+$/u.test(value.src))) &&
  (value.mask === undefined || value.mask === true) &&
  (value.tone === undefined || TILE_TONES.some((tone) => tone === value.tone));

/** One row of a question of the host's: the label is the host's own word, and each value may be anyone's text. */
export type Fact = {
  readonly label: string;
  readonly values: ReadonlyArray<{
    readonly text: string;
    readonly was?: string;
    readonly note?: string;
    readonly help?: string;
    readonly warn?: string;
    readonly address?: true;
    /** The text names a connection. */
    readonly tile?: ConnectionTile;
    readonly environment?: ConnectionEnvironment;
  }>;
};

function isFactValue(value: unknown): boolean {
  return (
    isJsonObject(value) &&
    hasOnly(value, ['text', 'was', 'note', 'help', 'warn', 'address', 'tile', 'environment']) &&
    (value.tile === undefined || isTile(value.tile)) &&
    (value.environment === undefined || isEnvironment(value.environment)) &&
    isText(value.text) &&
    isOptionalText(value.was) &&
    isOptionalText(value.note) &&
    isOptionalText(value.help) &&
    isOptionalText(value.warn) &&
    (value.address === undefined || value.address === true)
  );
}

function isFact(value: unknown): boolean {
  return (
    isJsonObject(value) &&
    hasOnly(value, ['label', 'values']) &&
    isText(value.label) &&
    value.label !== '' &&
    Array.isArray(value.values) &&
    value.values.length > 0 &&
    value.values.every(isFactValue)
  );
}

/** What the host says the question is about, for display. Only `target` carries authority. */
export type Subject = Readonly<Record<(typeof subjectFields)[number], string>> & {
  /** Where the target is, where the question's target does not say it. */
  readonly scope?: Scope;
  /** The target has a scope that the host could not carry. */
  readonly scopeUnknown?: true;
};

/** The finding behind a fix or a rollback, by the ids of the check that found it. A rollback names the run it undoes. */
export type Origin = {
  readonly kind: 'fix' | 'rollback';
  readonly checkID: string;
  readonly checkVersion: string;
  readonly findingID: string;
  readonly fixID: string;
  readonly evidenceHash?: string;
  readonly ofRun?: string;
};

export type EvidenceRow = Readonly<Record<(typeof evidenceFields)[number], string>>;

/** One change of a preview. A value is the JSON text of what it was or will be, and is absent where the op has none or the host withheld it. */
export type Change = {
  readonly path: string;
  readonly op: (typeof changeOps)[number];
  /** The host's reading of `path`, on the lines of a plan. */
  readonly name?: string;
  readonly before?: string;
  readonly after?: string;
};

/** Why a fix or a rollback runs. The text is from the check and the changes are from the host's own preview. */
export type RunContext = {
  readonly checkID: string;
  readonly checkTitle?: string;
  readonly message?: string;
  readonly verification?: string;
  readonly evidence?: readonly EvidenceRow[];
  readonly changes?: readonly Change[];
  /** How many changes the preview found beyond the ones listed. */
  readonly omittedChanges?: number;
  /** When the preview was taken, in milliseconds since the epoch. Absent: no preview was taken. */
  readonly previewedAt?: number;
  /** Where what the server's dry run would store differs from the edit: `before` is what was asked for, `after` what the server would store. Only with a checked preview. */
  readonly serverChanges?: readonly Change[];
  /** How many such differences are not listed. */
  readonly omittedServerChanges?: number;
  /** The host computed the changes itself, from the stored object and the edited copy: the server has not checked them. Only with a preview. */
  readonly unchecked?: true;
  /** What else the person is told of the run. */
  readonly notes?: readonly Note[];
  /** The plugin whose check suggests a run of another plugin's action. */
  readonly suggestedBy?: { readonly id: string; readonly name: string };
  /** What the preview of a fix said beside its changes: the plugin's text and the host's notices of what it left out. */
  readonly warnings?: readonly string[];
};

/** A note in the host's words, or in a check's, which are quoted. */
export type Note = { readonly text: string; readonly source: 'host' | 'check' };

type BaseConfirmation = Readonly<Record<(typeof requestFields)[number], string>> & {
  readonly kind: 'window' | 'agent';
  readonly providerDeclared: boolean;
  /** The confirm command's own wording, from the action's declared confirmation. Absent from older hosts. */
  readonly label?: string;
  /** The word a person types before a deletion, or a destructive action on many, can be approved: how many, or the name of one that takes its contents with it. The host sets it. */
  readonly typedName?: string;
  readonly target: Target;
  /** Only the host's own questions have one: the relay's and the settings' do not. */
  readonly subject?: Subject;
  /** The connection of the question, as the host draws it. Absent: the host does not list it. */
  readonly connectionTile?: ConnectionTile;
  /** The word of its environment. Absent: nobody said one. */
  readonly connectionEnvironment?: ConnectionEnvironment;
  /** The title in its parts, where it has a value: `value` marks one, and `name` is the parameter it is of. `title` is the same as one text. */
  readonly titleParts?: readonly TitlePart[];
  /** The type that an action on a type is about, where the target names no object: its name for a person, and the dimension of its scope that selects objects by their id. */
  readonly typeTarget?: {
    readonly name: string;
    readonly id?: string;
    readonly idDimension?: string;
  };
  readonly origin?: Origin;
  /** The name of the connection does not say which one it is: its id is drawn beside it. */
  readonly showConnectionID?: true;
  /** RFC 3339: when the object of an agent's change was made, where the host looked. */
  readonly createdAt?: string;
  /** RFC 3339: when it was asked. */
  readonly requestedAt?: string;
  /** RFC 3339: when the person stopped an equal change of an agent, which may still run. Only the question about that change has one. */
  readonly stoppedAt?: string;
  /** The plugin whose page asked (a page's apply): the host sets it from the lane the call came on. Only a window's question has one. */
  readonly pageOf?: string;
  /** What that plugin's manifest calls it, beside its id. */
  readonly pageName?: string;
  /** The rows of a question of the host's about data sources or a credential, and the whole of it in lines, for the details. */
  readonly facts?: readonly Fact[];
  readonly detail?: string;
  /** The action runs on a connection of another plugin than its own: the host names the two, each by its manifest's name, which may be empty, and apart from it by its id. Only a window's question has one. */
  readonly borrowed?: Readonly<Record<(typeof borrowedFields)[number], string>> & {
    /** Everything the action was given, one entry for each parameter. */
    readonly given?: readonly Given[];
    /** The types the grant lets the action change on that connection, or read where it only reads, each by the owner's name or its key. Absent: not known. */
    readonly reach?: readonly string[];
  };
  /** Everything an action uses where its schema fills in some of what was not sent: access.Confirmation.Parameters. */
  readonly parameters?: readonly Given[];
  readonly context?: RunContext;
  /** What the graph counted of what depends on the one target of a destructive action that a window started. Only that question has it; a batch carries its counts with each target. */
  readonly dependentCounts?: DependentCounts;
  /** The resources that keys link to that one target, under the same rule. */
  readonly linkedEvidence?: LinkedEvidence;
};

/** One object of a plan, as the host read it. `changes` is empty where it already holds what would be written. */
export type PlannedTarget = {
  readonly kind: string;
  readonly id: string;
  readonly scope?: readonly string[];
  readonly chosen: boolean;
  readonly changes?: readonly Change[];
  readonly parameters?: readonly Given[];
  readonly notes?: readonly string[];
};
/** A chosen object that is not changed. No reason: the plugin said nothing of it. */
export type PlannedLeft = {
  readonly kind: string;
  readonly id: string;
  readonly scope?: readonly string[];
  readonly reason?: string;
};
/** What a run on chosen objects would write on a borrowed connection: access.Planned. The warnings and the reasons are the plugin's words, the rest the host's. */
export type Planned = {
  readonly targets: readonly PlannedTarget[];
  readonly left?: readonly PlannedLeft[];
  readonly dangers?: readonly string[];
  /** One object that is not written stops the rest. */
  readonly stops?: boolean;
  readonly warnings?: readonly string[];
  /** The plugin that acts serves connections of its own, which the list does not cover. */
  readonly ownAccess?: boolean;
  /** It takes the place of a question whose plan had changed by its yes. */
  readonly again?: boolean;
  /** The host made the plan, of a fix of several findings: the reasons of what is left are its own. */
  readonly ofHost?: boolean;
};

type Confirmation = BaseConfirmation &
  (
    | { readonly stage: 'group' | 'exact' | 'settings' | 'credential' | 'plugin-install' }
    | { readonly stage: 'action-plan'; readonly planned: Planned }
    | { readonly stage: NativeStage; readonly details: NativeDetails }
    /** What an end of the app, a plugin or a connection would cut off. `stopping`: they were asked to stop, and the window shows the wait. */
    | {
        readonly stage: 'end-operations';
        readonly operations: readonly EndedOperation[];
        readonly stopping: boolean;
        /** What else ends, in the host's words. */ readonly alsoEnds: string;
        /** A yes loses unsaved changes, which the title says. */ readonly unsaved: boolean;
        /** The tabs whose changes are lost, where the title counts them. */ readonly discards: readonly string[];
      }
  );

/** The title is a plugin's text, the state the host's word; `plugin` and `where` name the plugin that runs it, from the host's records, and the connection. */
export type EndedOperation = {
  readonly title: string;
  readonly state: string;
  readonly plugin: string;
  readonly where?: string;
  /** `where` as the host draws it. */
  readonly tile?: ConnectionTile;
  readonly environment?: ConnectionEnvironment;
};

export type TitlePart = { readonly text: string; readonly value?: true; readonly name?: string };

type Prompt = { readonly request: Confirmation; readonly challenge: string };
/** Draws the page in the theme that the host names. It is given what the host sent, which may be nothing. */
type OnTheme = (theme: unknown) => void;

export type ActionConfirmProps = {
  readonly request: Confirmation;
  readonly onDecision: (isApproved: boolean) => void;
  /** How often the host took no answer yet to a no: each time the question holds its Cancel back for a moment, and says so. */
  readonly refusedNos?: number;
  /**
   * Say, in CSS pixels, the height at which the page shows all of its content, whatever height the window has now.
   * Say it after each commit that can change it. The host sizes the window to it. A page that never says it keeps
   * the window's default height.
   */
  readonly onContentHeight?: (height: number) => void;
};

function isTarget(target: unknown): target is Target {
  if (typeof target !== 'object' || target === null || !('Scope' in target)) {
    return false;
  }

  const { Scope: scope } = target;
  return (
    targetFields.every((field) => typeof (target as Partial<Target>)[field] === 'string') &&
    (scope === null ||
      (typeof scope === 'object' &&
        !Array.isArray(scope) &&
        Object.values(scope).every((item) => typeof item === 'string')))
  );
}

const isJsonObject = (value: unknown): value is JsonObject =>
  typeof value === 'object' && value !== null && !Array.isArray(value);
const isText = (value: unknown): value is string => typeof value === 'string';
const isOptionalText = (value: unknown): value is string | undefined =>
  value === undefined || typeof value === 'string';
// The members of an object and no others: a member the page does not know is one it would not show.
const hasOnly = (value: JsonObject, fields: readonly string[]) =>
  Object.keys(value).every((key) => fields.includes(key));

// The host writes an instant as RFC 3339 with up to nine digits of fraction. Dates take three, and every engine reads those the same way.
const instant = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/;
function readInstant(text: string): number | undefined {
  const parts = instant.exec(text);
  const at =
    parts === null
      ? Number.NaN
      : Date.parse(`${parts[1]}.${(parts[2] ?? '').padEnd(3, '0').slice(0, 3)}${parts[3]}`);
  return Number.isNaN(at) ? undefined : at;
}

function decodeSubject(value: unknown): Subject | undefined {
  if (!isJsonObject(value) || !hasOnly(value, [...subjectFields, 'scope', 'scopeUnknown'])) {
    return undefined;
  }

  const { name, kind, meta, scope, scopeUnknown } = value;
  if (
    !isText(name) ||
    name === '' ||
    !isText(kind) ||
    !isText(meta) ||
    (scope !== undefined && !isScope(scope)) ||
    (scopeUnknown !== undefined && (scopeUnknown !== true || scope !== undefined))
  ) {
    return undefined;
  }

  return { name, kind, meta, scope, scopeUnknown };
}

const isTitlePart = (part: unknown) =>
  isJsonObject(part) &&
  hasOnly(part, ['text', 'value', 'name']) &&
  isText(part.text) &&
  part.text !== '' &&
  (part.value === undefined || part.value === true) &&
  isOptionalText(part.name);

const isEndedOperation = (value: unknown): value is EndedOperation =>
  isJsonObject(value) &&
  hasOnly(value, ['title', 'state', 'plugin', 'where', 'tile', 'environment']) &&
  (value.tile === undefined || isTile(value.tile)) &&
  (value.environment === undefined || isEnvironment(value.environment)) &&
  isText(value.title) &&
  isText(value.state) &&
  value.state !== '' &&
  isText(value.plugin) &&
  value.plugin !== '' &&
  isOptionalText(value.where);
const areEndedOperations = (value: unknown): value is readonly EndedOperation[] =>
  Array.isArray(value) && value.every(isEndedOperation);

const isTypeTarget = (value: unknown) =>
  isJsonObject(value) &&
  hasOnly(value, ['name', 'id', 'idDimension']) &&
  isText(value.name) &&
  isOptionalText(value.id) &&
  isOptionalText(value.idDimension);

function decodeOrigin(value: unknown): Origin | undefined {
  if (!isJsonObject(value) || !hasOnly(value, originFields)) {
    return undefined;
  }

  const { kind, checkID, checkVersion, findingID, fixID, evidenceHash, ofRun } = value;
  return (kind === 'fix' || kind === 'rollback') &&
    isText(checkID) &&
    isText(checkVersion) &&
    isText(findingID) &&
    isText(fixID) &&
    isOptionalText(evidenceHash) &&
    isOptionalText(ofRun)
    ? { kind, checkID, checkVersion, findingID, fixID, evidenceHash, ofRun }
    : undefined;
}

function decodeEvidence(value: unknown): readonly EvidenceRow[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }

  const rows: EvidenceRow[] = [];
  for (const row of value as unknown[]) {
    if (
      !isJsonObject(row) ||
      !hasOnly(row, evidenceFields) ||
      !isText(row.label) ||
      !isText(row.value)
    ) {
      return undefined;
    }

    rows.push({ label: row.label, value: row.value });
  }

  return rows;
}

function isGiven(value: unknown): boolean {
  return (
    isJsonObject(value) &&
    hasOnly(value, ['name', 'value', 'default', 'label', 'unset']) &&
    isText(value.name) &&
    isText(value.value) &&
    isOptionalText(value.label) &&
    [value.default, value.unset].every((mark) => mark === undefined || mark === true)
  );
}

function isBorrowed(value: unknown): boolean {
  return (
    isJsonObject(value) &&
    hasOnly(value, [...borrowedFields, 'given', 'reach']) &&
    borrowedFields.every((field) => isText(value[field])) &&
    value.asksID !== '' &&
    value.ownerID !== '' &&
    (value.reach === undefined ||
      (Array.isArray(value.reach) && value.reach.every((name) => isText(name) && name !== ''))) &&
    (value.given === undefined || (Array.isArray(value.given) && value.given.every(isGiven)))
  );
}

function decodeObject(value: unknown, more: readonly string[]): value is JsonObject {
  return (
    isJsonObject(value) &&
    hasOnly(value, ['kind', 'id', 'scope', ...more]) &&
    isText(value.kind) &&
    isText(value.id) &&
    value.id !== '' &&
    (value.scope === undefined || (Array.isArray(value.scope) && value.scope.every(isText)))
  );
}

/** A plan that cannot be drawn whole is no question: nothing of it is left out. */
function decodePlanned(value: unknown): Planned | undefined {
  if (
    !isJsonObject(value) ||
    !hasOnly(value, [
      'targets',
      'left',
      'dangers',
      'stops',
      'warnings',
      'ownAccess',
      'again',
      'ofHost',
    ]) ||
    !Array.isArray(value.targets) ||
    value.targets.length === 0 ||
    (value.stops !== undefined && value.stops !== true) ||
    (value.ownAccess !== undefined && value.ownAccess !== true) ||
    (value.again !== undefined && value.again !== true) ||
    (value.ofHost !== undefined && value.ofHost !== true) ||
    ![value.dangers, value.warnings].every(
      (lines) => lines === undefined || (Array.isArray(lines) && lines.every(isText)),
    ) ||
    (value.left !== undefined &&
      !(
        Array.isArray(value.left) &&
        value.left.every(
          (left) =>
            decodeObject(left, ['reason']) && (left.reason === undefined || isText(left.reason)),
        )
      ))
  ) {
    return undefined;
  }

  const targets: PlannedTarget[] = [];
  for (const target of value.targets as unknown[]) {
    if (
      !decodeObject(target, ['chosen', 'changes', 'parameters', 'notes']) ||
      typeof target.chosen !== 'boolean' ||
      (target.parameters !== undefined &&
        !(Array.isArray(target.parameters) && target.parameters.every(isGiven))) ||
      (target.notes !== undefined && !(Array.isArray(target.notes) && target.notes.every(isText)))
    ) {
      return undefined;
    }

    const changes = target.changes === undefined ? undefined : decodeChanges(target.changes);
    if (target.changes !== undefined && changes === undefined) {
      return undefined;
    }

    targets.push({ ...(target as unknown as PlannedTarget), changes });
  }

  return { ...(value as unknown as Planned), targets };
}

function decodeChanges(value: unknown): readonly Change[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }

  const changes: Change[] = [];
  for (const change of value as unknown[]) {
    if (
      !isJsonObject(change) ||
      !hasOnly(change, changeFields) ||
      !isText(change.path) ||
      !isOptionalText(change.name) ||
      !isOptionalText(change.before) ||
      !isOptionalText(change.after)
    ) {
      return undefined;
    }

    const { path, name, op, before, after } = change;
    if (op !== 'add' && op !== 'replace' && op !== 'remove') {
      return undefined;
    }

    changes.push({ path, name, op, before, after });
  }

  return changes;
}

// A byte bound of the host holds in code units too: a text is never longer here than it was there.
const isShortText = (value: unknown): value is string =>
  isText(value) && value.length <= MAX_NOTE_LENGTH;

function isNotes(value: unknown): value is readonly Note[] {
  return (
    Array.isArray(value) &&
    value.length <= MAX_NOTES &&
    value.every(
      (note) =>
        isJsonObject(note) &&
        hasOnly(note, noteFields) &&
        isShortText(note.text) &&
        (note.source === 'host' || note.source === 'check'),
    )
  );
}

function isSuggester(value: unknown): value is NonNullable<RunContext['suggestedBy']> {
  return (
    isJsonObject(value) &&
    hasOnly(value, ['id', 'name']) &&
    isShortText(value.id) &&
    isShortText(value.name)
  );
}

function isWarnings(value: unknown): value is readonly string[] {
  return Array.isArray(value) && value.length <= MAX_WARNINGS && value.every(isShortText);
}

function isOptionalCount(value: unknown): value is number | undefined {
  return (
    value === undefined || (typeof value === 'number' && Number.isSafeInteger(value) && value >= 0)
  );
}

function decodeContext(value: unknown): RunContext | undefined {
  if (!isJsonObject(value) || !hasOnly(value, contextFields)) {
    return undefined;
  }

  const {
    checkID,
    checkTitle,
    message,
    verification,
    evidence,
    changes,
    omittedChanges,
    unchecked,
    serverChanges,
    omittedServerChanges,
    notes,
    warnings,
    suggestedBy,
  } = value;
  const rows = evidence === undefined ? undefined : decodeEvidence(evidence);
  const listed = changes === undefined ? undefined : decodeChanges(changes);
  const stored = serverChanges === undefined ? undefined : decodeChanges(serverChanges);
  const previewedAt = isText(value.previewedAt) ? readInstant(value.previewedAt) : undefined;
  if (
    !isText(checkID) ||
    !isOptionalText(checkTitle) ||
    !isOptionalText(message) ||
    !isOptionalText(verification) ||
    !isOptionalCount(omittedChanges) ||
    !isOptionalCount(omittedServerChanges) ||
    (evidence !== undefined && rows === undefined) ||
    (changes !== undefined && listed === undefined) ||
    (value.previewedAt !== undefined && previewedAt === undefined) ||
    (notes !== undefined && !isNotes(notes)) ||
    (warnings !== undefined && !isWarnings(warnings)) ||
    (suggestedBy !== undefined && !isSuggester(suggestedBy)) ||
    // The host sends the mark only when it is true, and only with the time it computed the changes.
    (unchecked !== undefined && (unchecked !== true || previewedAt === undefined)) ||
    // What the server would store is known only from its dry run.
    (serverChanges !== undefined && stored === undefined) ||
    ((serverChanges !== undefined || omittedServerChanges !== undefined) &&
      (previewedAt === undefined || unchecked === true))
  ) {
    return undefined;
  }

  // The host takes the changes from its own preview. Without a preview there are none, and a question that lists some is not one the mark "No preview" could stand beside.
  if (previewedAt === undefined && ((listed?.length ?? 0) > 0 || (omittedChanges ?? 0) > 0)) {
    return undefined;
  }

  return {
    checkID,
    checkTitle,
    message,
    verification,
    evidence: rows,
    changes: listed,
    omittedChanges,
    previewedAt,
    unchecked: unchecked === true ? true : undefined,
    serverChanges: stored,
    omittedServerChanges,
    notes,
    warnings,
    suggestedBy,
  };
}

function decodePrompt(value: unknown): Prompt | undefined {
  if (
    typeof value !== 'object' ||
    value === null ||
    !('challenge' in value) ||
    typeof value.challenge !== 'string' ||
    !value.challenge ||
    !('request' in value) ||
    typeof value.request !== 'object' ||
    value.request === null
  ) {
    return undefined;
  }

  const data = value.request as Partial<BaseConfirmation> & {
    readonly stage?: unknown;
    readonly pluginID?: unknown;
    readonly operations?: unknown;
    readonly stopping?: unknown;
    readonly alsoEnds?: unknown;
    readonly unsaved?: unknown;
    readonly discards?: unknown;
    readonly planned?: unknown;
  };
  const { stage } = data;
  if (
    (data.kind !== 'window' && data.kind !== 'agent') ||
    typeof data.providerDeclared !== 'boolean' ||
    (data.label !== undefined && typeof data.label !== 'string') ||
    (data.typedName !== undefined &&
      (typeof data.typedName !== 'string' ||
        data.typedName === '' ||
        (stage !== 'resource-delete' && stage !== 'exact' && stage !== 'action-batch'))) ||
    !requestFields.every((field) => typeof data[field] === 'string') ||
    !data.id ||
    !data.sessionID ||
    !data.effect ||
    !isTarget(data.target) ||
    (stage !== 'group' && data.target.Action === '')
  ) {
    return undefined;
  }

  // A member that is there and wrong is not a question the page can show; one that is there and right is drawn from a copy of what was read, never from the object the host sent.
  const subject = data.subject === undefined ? undefined : decodeSubject(data.subject);
  const origin = data.origin === undefined ? undefined : decodeOrigin(data.origin);
  const context = data.context === undefined ? undefined : decodeContext(data.context);
  const dependentCounts =
    data.dependentCounts === undefined ? undefined : readDependentCounts(data.dependentCounts);
  const linkedEvidence =
    data.linkedEvidence === undefined ? undefined : readLinkedEvidence(data.linkedEvidence);
  const marksID: unknown = data.showConnectionID;
  // The host says what depends on a target, and what keys link to it, for the one question of a destructive action that a window started, and for no other.
  const destroys = stage === 'exact' && data.kind === 'window' && data.effect === 'destructive';
  if (
    (data.subject !== undefined && subject === undefined) ||
    (data.origin !== undefined && origin === undefined) ||
    (data.context !== undefined && context === undefined) ||
    (marksID !== undefined && marksID !== true) ||
    (data.connectionTile !== undefined && !isTile(data.connectionTile)) ||
    (data.connectionEnvironment !== undefined && !isEnvironment(data.connectionEnvironment)) ||
    (data.titleParts !== undefined &&
      !(
        Array.isArray(data.titleParts) &&
        data.titleParts.length > 0 &&
        data.titleParts.every(isTitlePart)
      )) ||
    (data.typeTarget !== undefined && !isTypeTarget(data.typeTarget)) ||
    // A page asks only through a window, and its plugin is named.
    (data.pageOf !== undefined &&
      (typeof data.pageOf !== 'string' || data.pageOf === '' || data.kind !== 'window')) ||
    (data.pageName !== undefined &&
      (typeof data.pageName !== 'string' || data.pageOf === undefined)) ||
    // The rows are the host's, also beside a plugin's words (what a yes to a read stands for); the lines are of its own questions alone.
    (data.facts !== undefined && (!Array.isArray(data.facts) || !data.facts.every(isFact))) ||
    (data.detail !== undefined && (data.providerDeclared || typeof data.detail !== 'string')) ||
    // So is a borrowed connection: a window's question, with both plugins named.
    (data.borrowed !== undefined &&
      (!isBorrowed(data.borrowed) || data.kind !== 'window' || data.subject === undefined)) ||
    (data.createdAt !== undefined &&
      (typeof data.createdAt !== 'string' ||
        Number.isNaN(Date.parse(data.createdAt)) ||
        data.kind !== 'agent' ||
        !data.incarnation)) ||
    (data.requestedAt !== undefined &&
      (typeof data.requestedAt !== 'string' || Number.isNaN(Date.parse(data.requestedAt)))) ||
    (data.stoppedAt !== undefined &&
      (typeof data.stoppedAt !== 'string' ||
        Number.isNaN(Date.parse(data.stoppedAt)) ||
        data.kind !== 'agent' ||
        stage !== 'exact')) ||
    (data.parameters !== undefined &&
      !(Array.isArray(data.parameters) && data.parameters.every(isGiven))) ||
    (data.dependentCounts !== undefined && (dependentCounts === undefined || !destroys)) ||
    (data.linkedEvidence !== undefined && (linkedEvidence === undefined || !destroys))
  ) {
    return undefined;
  }

  const request: BaseConfirmation = {
    ...(data as BaseConfirmation),
    subject,
    origin,
    context,
    dependentCounts,
    linkedEvidence,
  };
  const { challenge } = value;
  if (stage === 'action-plan') {
    const planned = decodePlanned(data.planned);
    // A window's question about another plugin's connection, or about a fix of several findings, with what would be written.
    return planned !== undefined &&
      request.kind === 'window' &&
      (planned.ofHost === true ? request.context !== undefined : request.borrowed !== undefined) &&
      (request.effect === 'write' || request.effect === 'destructive')
      ? { challenge, request: { ...request, stage, planned } }
      : undefined;
  }

  if (data.planned !== undefined) {
    return undefined;
  }

  if (
    stage === 'group' ||
    stage === 'exact' ||
    stage === 'settings' ||
    stage === 'credential' ||
    stage === 'plugin-install'
  ) {
    return { challenge, request: { ...request, stage } };
  }

  if (stage === 'end-operations') {
    const { stopping, alsoEnds = '', unsaved, operations = [], discards = [] } = data;
    // A question about unsaved changes, or about what else ends, may have no operation: every other has one.
    return request.kind === 'window' &&
      areEndedOperations(operations) &&
      (operations.length > 0 || unsaved === true || alsoEnds !== '') &&
      (stopping === undefined || stopping === true) &&
      (unsaved === undefined || unsaved === true) &&
      isText(alsoEnds) &&
      Array.isArray(discards) &&
      discards.every(isText)
      ? {
          challenge,
          request: {
            ...request,
            stage,
            operations,
            stopping: stopping === true,
            alsoEnds,
            unsaved: unsaved === true,
            discards,
          },
        }
      : undefined;
  }

  if (
    (stage !== 'action-batch' && stage !== 'resource-delete' && stage !== 'command') ||
    request.kind !== 'window' ||
    !request.target.Provider ||
    data.pluginID !== request.target.Provider ||
    (request.effect !== 'write' && request.effect !== 'destructive') ||
    request.providerDeclared !== (stage !== 'resource-delete') ||
    (stage === 'resource-delete' && request.effect !== 'destructive')
  ) {
    return undefined;
  }

  const details = readNativeDetails(stage, request);
  return details === undefined ? undefined : { challenge, request: { ...request, stage, details } };
}

async function getPrompt(signal: AbortSignal, onTheme: OnTheme | undefined): Promise<Prompt> {
  const response = await fetch(REQUEST_PATH, { ...privateFetch, signal });
  if (response.status !== 200) {
    throw new Error('Consent request unavailable');
  }

  const body: unknown = await response.json();
  const prompt = decodePrompt(body);
  if (!prompt) {
    throw new Error('Invalid consent request');
  }

  onTheme?.((body as { readonly theme?: unknown }).theme);

  return prompt;
}

/** Says that the question of an end is on the page, again on every answer, and hears what changed of it. The host holds each answer back for a while. */
async function live(
  signal: AbortSignal,
  onChange: (change: {
    readonly title: string;
    readonly operations: readonly EndedOperation[];
  }) => void,
): Promise<void> {
  while (!signal.aborted) {
    const response = await fetch(ALIVE_PATH, { ...privateFetch, signal, method: 'POST' });
    if (response.status !== 200 && response.status !== 204) {
      return;
    }

    const change: unknown = response.status === 200 ? await response.json() : undefined;
    if (isJsonObject(change) && isText(change.title) && areEndedOperations(change.operations)) {
      onChange({ title: change.title, operations: change.operations });
    }
  }
}

/** Sends the answer, and says whether the host took it: not in the moment after it brought the window to the front. */
async function sendDecision(challenge: string, approved: boolean): Promise<boolean> {
  const response = await fetch(ANSWER_PATH, {
    ...privateFetch,
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ challenge, approved }),
  });
  if (response.status === TOO_EARLY) {
    return false;
  }

  if (response.status !== 204) {
    throw new Error('Consent decision not acknowledged');
  }

  return true;
}

// What the page tells the host about its window. The window is hidden until the page says the prompt is drawn, and
// the height it reports then is the window's first. After that each new height resizes it. The window is hidden, so
// animation frames do not fire: force layout and wait for fonts, never for a frame. One request at a time and in order,
// so the last height the host hears is the page's latest. A failure only costs the host's own fallbacks (its timer, its
// default height), so results are ignored.
function windowSignals() {
  let height: number | undefined;
  let drawn = false;
  let sent: Promise<void> = Promise.resolve();
  const send = (path: string, value: number | undefined) => {
    sent = sent.then(async () => {
      try {
        await fetch(path, {
          ...privateFetch,
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ height: value }),
        });
      } catch {
        // Ignored: the host sizes and shows the window without it.
      }
    });
  };

  return {
    height(next: number) {
      if (next === height) {
        return;
      }

      height = next;
      if (drawn) {
        send(RESIZE_PATH, next);
      }
    },
    async rendered() {
      // Fonts that are still on their way change the height, which is then sent as a resize.
      document.documentElement.getBoundingClientRect();
      drawn = true;
      send(RENDERED_PATH, height);
      await sent;
    },
    // The host answered `rendered` once the window had the size the page asked for. The frame after the next one is drawn has been painted at that size. A window
    // that is not on the screen draws no frames and the page says nothing, which the host then does not wait for.
    async painted(lifetime: AbortSignal) {
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      if (!lifetime.aborted) {
        send(PAINTED_PATH, undefined);
        await sent;
      }
    },
  };
}

type PageState =
  | { readonly phase: 'confirm'; readonly prompt: Prompt }
  | { readonly phase: 'loading' | 'unavailable' | 'sent' | 'unacknowledged' };

const statusText = {
  loading: 'Loading action request…',
  unavailable: 'No action request is available. Close this window.',
  sent: 'Decision sent.',
  unacknowledged: 'Could not verify delivery of the decision. Close this window.',
} as const;

export function ConsentPage({
  Confirm,
  onTheme,
}: {
  readonly Confirm: ComponentType<ActionConfirmProps>;
  readonly onTheme?: OnTheme;
}) {
  const [state, setState] = useState<PageState>({ phase: 'loading' });
  const [signals] = useState(windowSignals);
  const answered = useRef(false);
  const [refusedNos, setRefusedNos] = useState(0);

  useEffect(() => {
    const lifetime = new AbortController();
    void getPrompt(lifetime.signal, onTheme).then(
      (prompt) => {
        if (!lifetime.signal.aborted) {
          // The window is hidden and stays so until the page says it drew the question. WebKit is slow with the timers of a page that nobody sees, so the
          // question is drawn, measured and reported in this turn, and nothing of it is left to a later one.
          flushSync(() => {
            setState({ phase: 'confirm', prompt });
          });
        }
      },
      () => {
        if (!lifetime.signal.aborted) {
          setState({ phase: 'unavailable' });
        }
      },
    );
    return () => {
      lifetime.abort();
    };
  }, [onTheme]);

  const isConfirming = state.phase === 'confirm';
  const isEnd = isConfirming && state.prompt.request.stage === 'end-operations';
  useLayoutEffect(() => {
    if (!isConfirming) {
      return undefined;
    }

    // Once per prompt, in its first commit: styles are final and the question is in the document, measured by its own effects before this one.
    const lifetime = new AbortController();
    const drawn = signals.rendered();
    void drawn.then(async () => signals.painted(lifetime.signal)).catch(() => undefined);
    if (isEnd) {
      // A page that lost its question stops here, and the host then asks in another way.
      void drawn
        .then(async () =>
          live(lifetime.signal, (change) => {
            setState((now) =>
              now.phase === 'confirm' && now.prompt.request.stage === 'end-operations'
                ? {
                    ...now,
                    prompt: { ...now.prompt, request: { ...now.prompt.request, ...change } },
                  }
                : now,
            );
          }),
        )
        .catch(() => undefined);
    }

    return () => {
      lifetime.abort();
    };
  }, [isConfirming, isEnd, signals]);

  if (state.phase !== 'confirm') {
    const hasError = state.phase === 'unavailable' || state.phase === 'unacknowledged';
    return (
      <p className={styles.waiting} role={hasError ? 'alert' : 'status'}>
        {statusText[state.phase]}
      </p>
    );
  }

  return (
    <Confirm
      request={state.prompt.request}
      refusedNos={refusedNos}
      onContentHeight={signals.height}
      onDecision={(isApproved) => {
        // One answer at a time, and never again a decision the host may have received. The question stays until the host has taken the answer: it may still change.
        if (answered.current) {
          return;
        }

        answered.current = true;
        void sendDecision(state.prompt.challenge, isApproved).then(
          (isTaken) => {
            if (isTaken) {
              setState({ phase: 'sent' });
            } else {
              answered.current = false;
              if (!isApproved) {
                setRefusedNos((count) => count + 1);
              }
            }
          },
          () => {
            setState({ phase: 'unacknowledged' });
          },
        );
      }}
    />
  );
}

export function mountConsent(Confirm: ComponentType<ActionConfirmProps>, onTheme?: OnTheme) {
  const root = document.getElementById('root');
  if (root === null) {
    throw new Error('Missing consent page root');
  }

  // The window can come up under a key that is held in another.
  guardHeldKeys(window);
  // The native window may be shown as soon as the GET arrives. Block
  // navigation via file drop and the browser context menu before requesting it.
  for (const event of ['dragenter', 'dragover', 'drop', 'contextmenu']) {
    window.addEventListener(
      event,
      (interaction) => {
        interaction.preventDefault();
      },
      true,
    );
  }

  // The faces are fetched with the document, which is loaded before there is a question: the first height is then the last.
  document.fonts?.forEach((face) => {
    void face.load().catch(() => undefined);
  });

  createRoot(root).render(<ConsentPage Confirm={Confirm} onTheme={onTheme} />);
}
