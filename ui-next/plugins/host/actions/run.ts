import { valueToJSONText, type ActivityRecord } from '@omniviewdev/runtime';
import {
  addressKey,
  ErrorTypes,
  parseAppError,
  type AccessRoute,
  type AppErrorProviderAccess,
  type ResourceReference,
  type Value,
} from '@omniviewdev/runtime/ui/v2';
import { declaredFacts, type DeclaredFact } from './formState';
import {
  AttachStreamAction,
  CancelStreamAction,
  ListenStreamAction,
  onPlanProgress,
  PlanAction,
  PlannedForm,
  StopPlan,
  StreamAction,
  assertHostActionRequestBudget,
  callHostAction,
  previewAction,
  retryAction,
  runBulkAction,
  startResourceAction,
  watchHostActionReadiness,
  withHostActionConnectionReady,
  type ActionQuestion,
  type ActionSnapshot,
  type Approval,
  type DeleteBatchRequest,
  type DeleteBatchResult,
  type HostActionBudgetRequest,
  type HostActionRequest,
} from '../../../../packages/omniviewdev-runtime/src/action/host';
import type { PreviewAsk } from './ActionParameters';
import { places } from './places';
import { pinActionReadiness } from './readiness';
import { firstAnswer, HOLD_MS, type Runs } from './firstAnswer';
import { actionTitle } from './title';
import type { Refused } from './refusal';
import {
  emptyParameters,
  EXPECTED_SOURCE_REVISION,
  needsParameters,
  requiresSourceRevision,
} from '../../../shell/core/actions/parameters';
import {
  ACCESS_CHECKING,
  ACCESS_NOT_CHECKED,
  ACCESS_UNKNOWN,
  pluginSays,
  sameReference,
} from './availability';
import type { Standing } from './asking';
import { loadAsking } from './dialogPart';
import type { ActionHost } from './host';
import { declaredBeside, recordRevisionOf, type ActionStore } from './store';
import { canPreview, isHostActionID, type ActionItemV1 } from './types';

type Watch = (changed: () => void) => () => void;
type LiveOptions = {
  readonly current?: () => boolean;
  readonly watch?: Watch;
  readonly signal?: AbortSignal;
};
type BulkOptions = LiveOptions & { readonly input?: Value };
/** The newest version of the object an action was chosen on, or why that object can no longer take it. */
export type Followed = ActionItemV1 | 'gone' | 'replaced' | 'withdrawn' | 'elsewhere';
/** What a person typed in a form. */
export type Typed = Refused['draft'];
type RunOptions = BulkOptions & {
  /** Whether the person is still where the action was chosen. With it, a form that can no longer be sent offers to be opened anew (`places`). */
  readonly stays?: (() => boolean) | undefined;
  /** What the form starts with: what was typed in the one it is opened in place of. */
  readonly draft?: Refused['draft'] | undefined;
  /** The objects a person chose an action that accepts them on, at least one: the host plans the run on them, asks and writes. */
  readonly planned?: readonly ResourceReference[] | undefined;
  /** Told the record of a run on chosen objects that ended and was not stopped. */
  readonly recorded?: ((record: ActivityRecord) => void) | undefined;
  /**
   * The same action on the newest version of the same object. With it, `current` speaks of the place alone, and a new version of the object withdraws nothing:
   * the form and the call belong to the object. `undefined` where it cannot be told just now, from which nothing is concluded.
   */
  readonly follow?: () => Followed | undefined;
  readonly authorize?: () => Promise<boolean>;
  /** Open the parameters dialog and start its preview at once, for an action that declares a dry run. Nothing runs until the person continues. */
  readonly preview?: boolean;
  readonly retryOf?: string;
  /** Optional predecessor guard, used only until the retry request is sent. */
  readonly retryCurrent?: () => boolean;
  /** Names what the action runs on in its parameters form, for a run that was started away from the resource's own page. */
  readonly subject?: string;
  /** Releases caller demand after admission/failure or after any visible read result closes. */
  readonly release?: () => void;
};
type DeleteOptions = {
  readonly request: DeleteBatchRequest;
  readonly current: () => boolean;
  readonly watch?: Watch;
  /** The plural of the targets' type, where the page names one. */
  readonly many?: string | undefined;
  /** Whether the delete has the person's yes: not while a question of the host's is open, also one that is asked a second time, and from a yes given in this window on. */
  readonly onAnswer?: ((yes: boolean) => void) | undefined;
  readonly execute: (
    request: DeleteBatchRequest & {
      readonly pluginID: string;
      readonly current: () => boolean;
      readonly watch: Watch;
      readonly approval: Approval;
    },
  ) => Promise<DeleteBatchResult>;
};
type ValidateInput = (input: Value) => void;
/** The members of a result that is a map of plain values, each with its value in words; `undefined` for a null. */
export type ResultFacts = ReadonlyArray<readonly [key: string, value: string | undefined]>;

/** What a dialog is about: the action's items, several for a batch, and the name the caller knows the target by. */
type About = {
  readonly items: readonly ActionItemV1[];
  readonly subject: string | undefined;
  /** What several of the targets are called, as the page that listed them says it. */
  readonly many?: string | undefined;
  /** The question is the host's delete: every one of its dialogs says who uses what is deleted. */
  readonly deletes?: true | undefined;
};
type DialogBase = { readonly id: number; readonly about: About };
type PreviewDialog = { readonly ask: PreviewAsk; readonly auto: boolean };
export type ActionDialog = DialogBase &
  (
    | {
        readonly kind: 'parameters';
        readonly item: ActionItemV1;
        readonly validateInput: ValidateInput;
        /** The read that says what stands in the form's fields now, for one object, where the action names one (`Descriptor.formState`). */
        readonly state?: FormStateSource | undefined;
        /** Why the form cannot be sent: it stays, with what was typed, and nothing is sent. */
        readonly blocked: string | undefined;
        /** Opens the form anew with what was typed, in place of the one that cannot be sent. `null`: not yet. Absent: the form can be sent, or cannot be opened anew. */
        readonly again?: ((typed: Refused['draft']) => void) | null | undefined;
        /** What the form starts with. */
        readonly draft?: Refused['draft'] | undefined;
        /** The form was sent and its first answer is awaited: it keeps what was typed, nothing is sent twice, and closing it leaves the run alone. */
        readonly sending?: boolean | undefined;
        /** While sent, closing it stops the run it waits for (a run on chosen objects): nothing of it is written without the host's question. */
        readonly stops?: boolean | undefined;
        /** Why the server refused what was sent last, in the words a list of runs shows for it. */
        readonly failure?: string | undefined;
        /** Present only when the action declares a dry run. */
        readonly preview: PreviewDialog | undefined;
        /** The last run of this form, refused by field. */
        readonly refused: Refused | undefined;
        readonly keep: (draft: Refused['draft']) => void;
        /** The input changed: a submit that waits is of the input before, and is dropped. */
        readonly edit: () => void;
        readonly submit: (input: Value) => void;
        readonly dismiss: () => void;
      }
    /** `facts`: a result of plain values, by name. Any other shape is `text`. */
    | {
        readonly kind: 'result';
        readonly message: string;
        readonly text: string | undefined;
        readonly facts?: ResultFacts | undefined;
        readonly dismiss: () => void;
      }
    | { readonly kind: 'failure'; readonly message: string; readonly dismiss: () => void }
    /** The host has the plugin plan a run on chosen objects. Its question opens in its own window; dismissing this stops the run, and `stopping` says that it was. */
    | {
        readonly kind: 'planning';
        readonly stopping?: boolean | undefined;
        /** The host's question is open: the run waits for the person's yes. */
        readonly asked?: boolean | undefined;
        /** The write that is under way, counted from 1, where the host has said the person's yes was followed by one. */
        readonly writing?: { readonly at: number; readonly of: number } | undefined;
        readonly dismiss: () => void;
      }
    /** What the host asks before the run: nothing has run. */
    | {
        readonly kind: 'question';
        readonly question: ActionQuestion;
        /** Why it can no longer be approved: it then stays, saying so, with its button off. */
        readonly blocked: string | undefined;
        /** The dialog is drawn before the host has asked: what the window holds says what it is on. */
        readonly reading?: boolean | undefined;
        /** The verb was pressed before the host asked: it works until the question is here. */
        readonly pressed?: boolean | undefined;
        /** Why a press from before the question did not count. */
        readonly notice?: string | undefined;
        /** What keeps one dialog through its question's arrival; else each question has its own. */
        readonly mount?: string | undefined;
        /** `typed`: what was typed for the yes, where something had to be. */
        readonly answer: (yes: boolean, typed?: string) => void;
        readonly dismiss: () => void;
      }
  );

/** `version` changes when the object does: an answer from before is dropped and the read is made again. */
export type FormStateSource = {
  readonly version: string | undefined;
  /** The lines the read says it answers about what the action would hit (`declaredFacts`). */
  readonly facts?: readonly DeclaredFact[] | undefined;
  /** Whether the host reads it from the chosen objects, and not the plugin: it then says why it shows no value (`parseFormState`). */
  readonly host?: boolean | undefined;
  readonly read: (signal: AbortSignal) => Promise<Value>;
};

export type ActionRunner = {
  readonly runAction: (item: ActionItemV1, options?: RunOptions) => Promise<void>;
  /** Returns the admitted parent; its terminal outcome is reported by the activity feed. */
  readonly runBulk: (
    items: readonly ActionItemV1[],
    options?: BulkOptions,
  ) => Promise<ActivityRecord>;
  readonly runDelete: (item: ActionItemV1, options: DeleteOptions) => Promise<DeleteBatchResult>;
  /** Puts the host's question of a run that a page made, and answers the person's word: `false` also where it cannot be put. */
  readonly askPage: (
    item: ActionItemV1,
    question: ActionQuestion,
    page: { readonly stands: () => boolean; readonly watch: Watch; readonly signal: AbortSignal },
  ) => Promise<boolean>;
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => ActionDialog | null;
  /**
   * The actions whose run waits on the host (native confirmation or dispatch) and has not started streaming or ended.
   * Stable between changes, so it is a store snapshot; `subscribe` notifies when it changes.
   */
  readonly getPending: () => ReadonlySet<string> | undefined;
  /** Whether this exact action on this exact target waits on the host. */
  readonly pending: (item: ActionItemV1) => boolean;
  readonly busy: () => boolean;
  /** Where the question of the run in hand is open, here or in a window of the host's that can be raised, brings it to the front and answers `true`: a press made meanwhile is for that question, and nothing is said of it. */
  readonly front: () => boolean;
  /** Raises the window of the host's that asks about a run of the plugin's, and answers whether a record names one to raise; it answers no question. */
  readonly raise: (plugin: string) => boolean;
  readonly dispose: () => void;
};

const stale = 'This action is no longer available for the current target.';
const remade = 'The connection changed. Open the action again.';
export const changedPage = 'This page changed.';
const lapses = {
  gone: 'This resource is no longer here. It was deleted, or it left this view.',
  replaced:
    'This resource was replaced by another one with the same name. Close this form and open the action on the new one.',
  withdrawn: 'This action is no longer offered for this resource.',
  elsewhere: 'Another resource is in focus now. Go back to this one to continue.',
} as const;
const mayBeReplaced =
  'This resource changed and may have been replaced by another one with the same name. Close this form and open the action again.';
const unread = 'Waiting for the resource to be read again.';
/** What a call handed to the host is withdrawn for, said for a call that waited on the host's question and for one that did not. */
type Withdrawal = { readonly asked: string; readonly unasked: string };
const moved: Withdrawal = {
  asked: 'The page, connection or selection changed',
  unasked: 'The page, connection or selection changed',
};
const replacedObject: Withdrawal = {
  asked: 'This resource was replaced by another one with the same name',
  unasked: 'The resource was replaced',
};
const goneObject: Withdrawal = {
  asked: 'This resource is no longer here',
  unasked: 'The resource left this view or was deleted',
};
const changedObject: Withdrawal = {
  asked: 'This resource changed and may have been replaced',
  unasked: 'The resource changed and may have been replaced',
};

/**
 * A call that the host asks the person about runs nothing while the question is open, and withdrawing it takes the question away. The window cannot see
 * the answer before the host's reply: an approval given just before is said. One that the host asks nothing about may already be on its way.
 */
function withdrawnCall(why: Withdrawal, asked: boolean): string {
  return asked
    ? `${why.asked}, so the action was cancelled. Nothing was sent, unless you had just approved it: then check Activity.`
    : `${why.unasked} after the action was sent. Check Activity to see whether it ran.`;
}

/** Whether a form of the action has something to fill: only then is its button the person's yes, as the host holds it too. */
const hasParameters = ({ paramsSchema }: ActionItemV1['descriptor']): boolean =>
  Object.keys(paramsSchema?.properties ?? {}).length > 0;

/** The host's own rule for asking before it runs (`DescriptorRequiresConfirmation`). */
function asksFirst({ confirmation, effect, connectionOwner }: ActionItemV1['descriptor']): boolean {
  return connectionOwner !== undefined || confirmation !== undefined || effect === 'destructive';
}

const catalogChanged = 'The available actions changed. Select the action again.';
const failed = 'The action could not be completed.';
const unavailable = 'The source is unavailable.';
const unknown = 'The action outcome is unknown.';
const cancelled = 'The action was cancelled.';
const invalidBatch = 'This set of targets cannot run the action together.';
const maxBulkTargets = 50;
const resultLimit = 8192;
const activityTitleLimit = 512;

export class RunIssue extends Error {
  constructor(
    message: string,
    readonly show = true,
  ) {
    super(message);
  }
}

class CatalogResetIssue extends RunIssue {
  constructor(message = catalogChanged) {
    super(message);
  }
}

class BusyIssue extends RunIssue {
  constructor() {
    super('Another action is already running in this window.', false);
  }
}

/** What the dialog of the app's own window withdraws a delete for, before the host has asked: the person left it, or the host did not ask in time. */
export const WITHDRAWN = {
  left: {
    type: ErrorTypes.ACTION_DECLINED,
    code: 'DECLINED',
    status: 499,
    title: 'Declined',
    detail: 'The request was not approved.',
    recovery: 'none',
    notDispatched: true,
  },
  unanswered: {
    type: ErrorTypes.RESOURCE_TIMEOUT,
    code: 'TIMEOUT',
    status: 408,
    title: 'No answer',
    detail: 'No answer. Nothing was sent.',
    recovery: 'none',
    notDispatched: true,
  },
} as const;

/** The person declined in the native confirmation. That is their choice, not a failure to report. */
class DeniedIssue extends RunIssue {
  constructor() {
    super('The request was not approved.', false);
  }
}

/** Identifies one action on one target without its observed incarnation, so the key survives a refresh. */
export function actionPendingKey({
  ref: {
    action,
    target: { pluginID, route, reference, typeTarget },
  },
}: ActionItemV1): string {
  const place =
    reference !== undefined
      ? [
          'instance',
          reference.address.provider,
          reference.address.authority,
          reference.address.type,
          reference.address.id,
          reference.address.scope.map(({ dimension, value }) => [dimension, value]),
        ]
      : typeTarget !== undefined
        ? ['type', typeTarget.provider, typeTarget.authority, typeTarget.type, typeTarget.scope]
        : ['route'];
  return JSON.stringify([pluginID, route.connection, action, place]);
}

/** Identifies a batch command by its action across targets, for the control that offers it. */
export function bulkPendingKey(pluginID: string, connection: string, action: string): string {
  return JSON.stringify([pluginID, connection, action, 'bulk']);
}

/** `follow` for an action of what is offered now: the item of the same action on the same object, verified by the host's own check. */
export function followActive(
  host: Pick<ActionHost, 'active' | 'current' | 'gone'>,
  item: ActionItemV1,
): () => Followed | undefined {
  const key = actionPendingKey(item);
  const { pluginID, route, reference } = item.ref.target;
  return () => {
    if (reference !== undefined && host.gone(item)) {
      return 'gone';
    }

    let offersOthers = false;
    let elsewhere = false;
    for (const one of host.active()) {
      const { target } = one.ref;
      if (actionPendingKey(one) === key) {
        if (target.reference?.incarnation !== reference?.incarnation) {
          return 'replaced';
        }

        return host.current(one) ? one : undefined;
      }

      if (
        reference !== undefined &&
        target.reference !== undefined &&
        target.pluginID === pluginID &&
        target.route.connection === route.connection
      ) {
        const same = sameReference(reference, target.reference);
        offersOthers ||= same;
        elsewhere ||= !same;
      }
    }

    return offersOthers ? 'withdrawn' : elsewhere ? 'elsewhere' : undefined;
  };
}

/** For void event handlers. Direct callers receive the same fixed failure shown in the window. */
export function triggerAction(
  runner: ActionRunner,
  item: ActionItemV1,
  options?: RunOptions,
): void {
  void runner.runAction(item, options).catch((error: unknown) => {
    if (!(error instanceof RunIssue)) {
      throw error;
    }
  });
}

/**
 * What a person reads when the plugin said its credential cannot do the action. The plugin's own sentence is quoted and attributed
 * to it; every other word, and the counts, are the host's.
 */
function deniedByPlugin(
  plugin: string,
  { reason, denied, targets }: AppErrorProviderAccess,
): string {
  if (targets > 1) {
    return `The action was not run: ${plugin} reports that ${denied} of ${targets} selected resources are not allowed for your credential.`;
  }

  return reason === undefined
    ? `The action was not run: ${plugin} reports that your credential does not allow it.`
    : `The action was not run. ${pluginSays(plugin, reason)}`;
}

/** What a person reads when the plugin does not allow them the action, which the host asks before it runs anything; `undefined` for any other failure. */
function denialOf(error: unknown, plugin: string): string | undefined {
  const { code, providerAccess } = parseAppError(error);
  return code === 'FORBIDDEN' && providerAccess !== undefined
    ? deniedByPlugin(plugin, providerAccess)
    : undefined;
}

function publicIssue(error: unknown, plugin = 'The plugin'): RunIssue {
  if (error instanceof RunIssue) {
    return error;
  }

  const { code } = parseAppError(error);
  if (code === 'DECLINED') {
    return new DeniedIssue();
  }

  if (code === 'CANCELLED') {
    return new RunIssue(cancelled);
  }

  const denial = denialOf(error, plugin);
  if (denial !== undefined) {
    return new RunIssue(denial);
  }

  // A source that did not answer is said in the host's own sentence: the fixed words alone name nothing a person can do. No word of a provider's is in it.
  if (code === 'UNAVAILABLE' || code === 'CONNECTION_ERROR') {
    return new RunIssue(`${failed} ${unavailable}`);
  }

  return code === 'RESET_REQUIRED' ? new CatalogResetIssue() : new RunIssue(failed);
}

const planStopped = 'Cancelled. Nothing more is written.';
const planUnheard =
  'Cancelled, but Omniview did not answer: it is not known what was written. Look in Activity.';
/** How long a stopped run has to say what it wrote before its outcome is said to be not known. */
const stopAnswerMs = 5000;

/** The host's title and sentence for a refused plan, with why: the host has quoted a plugin's words as the plugin's. */
function plannedRefusal(error: unknown, plugin: string): RunIssue {
  const { code, title, detail, suggestions = [] } = parseAppError(error);
  if (code === 'DECLINED' || code === 'CANCELLED' || detail === undefined) {
    return publicIssue(error, plugin);
  }

  return new RunIssue([`${title}: ${detail}`, ...suggestions].join(' '));
}

function requestFor(item: ActionItemV1, input: Value): HostActionRequest {
  const { action, target } = item.ref;
  const base = { route: target.route, action, input, expectedDescriptor: item.descriptor };
  if (target.reference !== undefined) {
    return { ...base, reference: target.reference };
  }

  if (target.typeTarget !== undefined) {
    return { ...base, typeTarget: target.typeTarget };
  }

  return base;
}

/** What changes when the object of `item` does. */
const versionOf = (item: ActionItemV1): string | undefined =>
  recordRevisionOf(item) ?? item.expectedSourceRevision;

/**
 * The read that fills the form of `item`: one of the same catalog and scope, finite, with nothing to enter and nothing to ask a person, who did not ask for
 * it (a run on a borrowed connection is asked every time). Without it the form says nothing of what stands.
 */
function formStateOf(item: ActionItemV1): FormStateSource | undefined {
  const {
    descriptor: { formState, scope },
    ref: { target },
  } = item;
  if (formState === undefined) {
    return undefined;
  }

  // What the catalog declares, and not what its menus offer: the read that fills a form is hidden from them.
  const descriptor = declaredBeside(item)?.get(formState);
  if (
    descriptor === undefined ||
    descriptor.scope !== scope ||
    descriptor.effect !== 'read' ||
    descriptor.streaming ||
    asksFirst(descriptor) ||
    (descriptor.paramsSchema?.required?.length ?? 0) > 0
  ) {
    return undefined;
  }

  const read: ActionItemV1 = { ref: { action: formState, target }, descriptor };
  return {
    version: versionOf(item),
    facts: declaredFacts(descriptor.outputSchema),
    read: async (signal) =>
      callHostAction({
        pluginID: target.pluginID,
        request: requestFor(read, emptyParameters(descriptor)),
        signal,
      }),
  };
}

/**
 * What stands in the chosen objects of a run that accepts them, for the parameters that name a path: the host's own read, which runs no code of the plugin that
 * declares the action. A read that fails says of each such field that it is not known.
 */
function plannedFormOf(
  item: ActionItemV1,
  items: readonly ActionItemV1[],
): FormStateSource | undefined {
  const {
    descriptor,
    ref: {
      target: { pluginID, route },
    },
  } = item;
  const named = Object.entries(descriptor.paramsSchema?.properties ?? {})
    .filter(([, property]) => property.path !== undefined)
    .map(([name]) => name);
  if (named.length === 0) {
    return undefined;
  }

  const chosen = items.flatMap(
    ({
      ref: {
        target: { reference },
      },
    }) => (reference === undefined ? [] : [reference]),
  );
  const unknown = (): Value => ({
    kind: 'map',
    value: {
      fields: {
        kind: 'map',
        value: Object.fromEntries(
          named.map((name) => [
            name,
            { kind: 'map', value: { stands: { kind: 'string', value: 'unknown' } } },
          ]),
        ),
      },
    },
  });
  return {
    version: undefined,
    host: true,
    read: async (signal) => {
      signal.throwIfAborted();
      const call = PlannedForm(pluginID, {
        route,
        action: item.ref.action,
        input: emptyParameters(descriptor),
        expectedDescriptor: descriptor,
        chosen,
      });
      const stop = () => {
        void call.cancel();
      };

      signal.addEventListener('abort', stop, { once: true });
      try {
        return (await call).value;
      } catch {
        signal.throwIfAborted();
        return unknown();
      } finally {
        signal.removeEventListener('abort', stop);
      }
    },
  };
}

/** The dry run of the same request the run would send: same target, same pinned descriptor, same bound revision. */
function previewFor(
  chosen: ActionItemV1,
  newest: () => ActionItemV1,
  store: ActionStore,
  check: () => void,
  beforeDispatch?: () => Promise<void>,
): PreviewAsk | undefined {
  if (!canPreview(chosen)) {
    return undefined;
  }

  const {
    ref: {
      target: { pluginID },
    },
  } = chosen;
  return async (value, signal) => {
    const item = newest();
    const revision = revisionOf(item);
    const request = requestFor(
      item,
      revision === undefined ? value : bindSourceRevision(value, revision),
    );
    let sent = false;
    try {
      return await withHostActionConnectionReady(
        pluginID,
        request.route,
        async () => {
          signal.throwIfAborted();
          check();
          sent = true;
          return previewAction(pluginID, request, signal);
        },
        beforeDispatch,
      );
    } catch (error) {
      const { code } = parseAppError(error);
      if (code === 'RESET_REQUIRED') {
        store.refreshAfterReset(item);
      }

      // A missing or unreadable reply after dispatch cannot prove the plugin did nothing.
      if (
        sent &&
        (code === undefined ||
          code === 'ACTIVITY_OBSERVATION_LOST' ||
          code === 'PARTIAL_RESULT' ||
          code === 'TIMEOUT' ||
          code === 'CANCELLED' ||
          code === 'UNAVAILABLE' ||
          code === 'CONNECTION_ERROR')
      ) {
        return 'unknown';
      }

      throw error;
    }
  };
}

/** The revision the item binds its input to, where its action requires one. */
function revisionOf({ descriptor, expectedSourceRevision }: ActionItemV1): string | undefined {
  return requiresSourceRevision(descriptor) ? expectedSourceRevision : undefined;
}

function fitsActivityTitle(title: string): boolean {
  return (
    title.length > 0 &&
    title.length <= activityTitleLimit &&
    (title.length * 3 <= activityTitleLimit ||
      new TextEncoder().encode(title).length <= activityTitleLimit)
  );
}

function rejectRevisionMismatch(input: Value, revision: string): void {
  if (input.kind === 'map' && Object.hasOwn(input.value, EXPECTED_SOURCE_REVISION)) {
    const supplied = input.value[EXPECTED_SOURCE_REVISION];
    if (supplied?.kind !== 'string' || supplied.value !== revision) {
      throw new TypeError('The supplied source revision does not match the displayed resource.');
    }
  }
}

function bindSourceRevision(input: Value, revision: string): Value {
  if (input.kind !== 'map') {
    throw new TypeError('A source revision requires an action input object.');
  }

  rejectRevisionMismatch(input, revision);
  // Own the bound field even when the caller supplied the same value.
  return {
    kind: 'map',
    value: { ...input.value, [EXPECTED_SOURCE_REVISION]: { kind: 'string', value: revision } },
  };
}

function singleEnvelope(
  item: ActionItemV1,
  input: Value,
  tracked: boolean,
  retryOf: string | undefined,
  revision: string | undefined,
  catalogToken: string | undefined,
): Exclude<HostActionBudgetRequest, { lane: 'bulk' }> {
  const request = requestFor(
    item,
    revision === undefined ? input : bindSourceRevision(input, revision),
  );
  const observation = catalogToken === undefined ? undefined : { catalogToken };
  if (retryOf !== undefined) {
    return { lane: 'retry', request: { request, retryOf, ...observation } };
  }

  if (tracked) {
    const { label } = item.descriptor;
    const title = fitsActivityTitle(label)
      ? label
      : fitsActivityTitle(request.action)
        ? request.action
        : 'Resource action';
    return {
      lane: 'tracked',
      request: {
        pluginID: item.ref.target.pluginID,
        request,
        presentation: { title },
        ...observation,
      },
    };
  }

  return { lane: item.descriptor.streaming ? 'stream' : 'unary', request };
}

function assertBulk(items: readonly ActionItemV1[]): void {
  const first = items[0];
  const anchor = first?.ref.target.reference?.address;
  const descriptor = first?.descriptor;
  if (
    anchor === undefined ||
    descriptor?.scope !== 'instance' ||
    descriptor?.bulk !== true ||
    requiresSourceRevision(descriptor) ||
    (descriptor.effect !== 'write' && descriptor.effect !== 'destructive') ||
    isHostActionID(descriptor.id)
  ) {
    throw new RunIssue(invalidBatch);
  }

  const keys = new Set<string>();
  for (const item of items) {
    const target = item.ref.target;
    const address = target.reference?.address;
    if (
      address === undefined ||
      item.descriptor !== descriptor ||
      item.ref.action !== descriptor.id ||
      target.pluginID !== first.ref.target.pluginID ||
      target.route.connection !== first.ref.target.route.connection ||
      address.provider !== anchor.provider ||
      address.authority !== anchor.authority ||
      address.type !== anchor.type
    ) {
      throw new RunIssue(invalidBatch);
    }

    const key = addressKey(address);
    if (key === undefined || keys.has(key)) {
      throw new RunIssue(invalidBatch);
    }

    keys.add(key);
  }
}

function requireKnownAdmission(state: string | undefined): void {
  if (state === 'unknown') {
    throw new RunIssue(unknown);
  }

  if (state === 'cancelled') {
    throw new RunIssue(cancelled);
  }

  if (state === 'failed' || state === 'denied') {
    throw new RunIssue(failed);
  }
}

type NativeCall = { cancel: () => unknown };

function stopNative(call: NativeCall | undefined): void {
  if (call !== undefined) {
    void Promise.resolve(call.cancel()).catch(() => undefined);
  }
}

/** Stop waiting immediately, but still drain any reply so a late handle can be released. */
async function untilAbort<T>(work: Promise<T>, signal: AbortSignal): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const abort = () => {
      reject(publicIssue(signal.reason));
    };

    if (signal.aborted) {
      abort();
    } else {
      signal.addEventListener('abort', abort, { once: true });
    }

    void work.then(resolve, reject).finally(() => {
      signal.removeEventListener('abort', abort);
    });
  });
}

async function nativeUntilSettled<T>(
  call: Promise<T> & NativeCall,
  signal: AbortSignal,
): Promise<T> {
  const stop = () => {
    stopNative(call);
  };

  signal.addEventListener('abort', stop, { once: true });
  try {
    return await call;
  } finally {
    signal.removeEventListener('abort', stop);
  }
}

type MutationEnvelope = Extract<HostActionBudgetRequest, { lane: 'tracked' | 'bulk' | 'retry' }>;

/** Settles when the window shows, or rejects with the signal's reason. */
export async function shown(signal: AbortSignal): Promise<void> {
  const { promise, resolve, reject } = Promise.withResolvers<void>();
  const look = () => {
    if (!document.hidden) {
      resolve();
    }
  };

  const stop = () => {
    reject(signal.reason);
  };

  document.addEventListener('visibilitychange', look);
  signal.addEventListener('abort', stop, { once: true });
  try {
    signal.throwIfAborted();
    look();
    await promise;
  } finally {
    document.removeEventListener('visibilitychange', look);
    signal.removeEventListener('abort', stop);
  }
}

async function admitMutation(
  pluginID: string,
  route: AccessRoute,
  signal: AbortSignal,
  envelope: MutationEnvelope,
  dispatch: () => void,
  beforeDispatch?: () => Promise<void>,
  // The plugin whose connection `route` names: another than `pluginID` for an action that borrows one.
  readyIn = pluginID,
  approval?: Approval,
): Promise<ActivityRecord> {
  let receipt: ActivityRecord | undefined;
  let handed = false;
  // A question that could not be put was answered in place of a run: nothing ran.
  let unasked = false;
  const asking: Approval | undefined =
    approval === undefined
      ? undefined
      : {
          ...approval,
          ask: async (question) => {
            try {
              return await approval.ask(question);
            } catch (error) {
              unasked = true;
              throw error;
            }
          },
        };
  const work = withHostActionConnectionReady(
    readyIn,
    route,
    async () => {
      let settled = false;
      // A raw Wails reply can already have queued its projection when readiness invalidates.
      const stop = () => {
        queueMicrotask(() => {
          if (!settled) {
            stopNative(call);
          }
        });
      };

      const finish = () => {
        settled = true;
        signal.removeEventListener('abort', stop);
      };

      const observe = (record: ActivityRecord) => {
        receipt = record;
        finish();
      };

      // Nothing unsent is sent from a window out of sight: what has become of its place is not known there, and is judged when it shows.
      if (document.hidden) {
        await shown(signal);
      }

      dispatch();
      // Hold the native promise itself: an async wrapper would erase its cancellation.
      const call =
        envelope.lane === 'tracked'
          ? startResourceAction(envelope.request, observe, asking)
          : envelope.lane === 'bulk'
            ? runBulkAction(pluginID, envelope.request, observe, asking)
            : retryAction(pluginID, envelope.request, observe, asking);
      // Only now is there a call: what the request's own encoding refused never left the window.
      handed = true;
      const observed = call.then(
        (record) => {
          if (!settled) {
            observe(record);
          }

          return record;
        },
        (error: unknown) => {
          finish();
          throw error;
        },
      );
      if (!settled) {
        if (signal.aborted) {
          stop();
        } else {
          signal.addEventListener('abort', stop, { once: true });
        }
      }

      return observed;
    },
    beforeDispatch,
  );
  const record = await untilAbort(work, signal).catch((error: unknown) => {
    // A lost readiness fence cannot undo a durable admission the host acknowledged.
    if (receipt === undefined) {
      // Only the person's decline is DECLINED; a refused permission stays FORBIDDEN and is reported as the failure it is.
      const { code, notDispatched } = parseAppError(error);
      if (code === 'DECLINED') {
        throw new DeniedIssue();
      }

      // The host answers a start before anything is sent, and says so with every failure. A call that was handed over and ended without that word lost its
      // answer on the way: the host may have taken the write. What the window ended itself keeps its own reason.
      if (handed && !unasked && notDispatched !== true && !signal.aborted) {
        throw new RunIssue(unknown);
      }

      throw error;
    }

    return receipt;
  });
  return record;
}

function releaseStream(handle: string): void {
  // A closed window or changed epoch can already have released this owner-bound handle.
  void Promise.resolve(CancelStreamAction(handle)).catch(() => undefined);
}

async function terminalSnapshot(handle: string, signal: AbortSignal): Promise<Value | undefined> {
  let stop: (() => void) | undefined;
  let attaching: NativeCall | undefined;
  try {
    const terminal = new Promise<Value | undefined>((resolve, reject) => {
      const receive = ({ terminal, event }: ActionSnapshot) => {
        if (!terminal) {
          return;
        }

        switch (event.type) {
          case 'complete':
            resolve(event.data);
            break;
          case 'cancelled':
            reject(new RunIssue(cancelled));
            break;
          case 'error':
            reject(
              event.error?.code === 'RESET_REQUIRED'
                ? new CatalogResetIssue()
                : new RunIssue(failed),
            );
            break;
          case 'unknown':
            reject(
              event.error?.code === 'RESET_REQUIRED'
                ? new CatalogResetIssue(unknown)
                : new RunIssue(unknown),
            );
            break;
          case 'progress':
          case 'ready':
            reject(new RunIssue(unknown));
            break;
        }
      };

      // Subscribe before the first attach so the attach/event race cannot miss completion.
      stop = ListenStreamAction(handle, receive);
      const initial = AttachStreamAction(handle);
      attaching = initial;
      void initial.then(
        (snapshot) => {
          attaching = undefined;
          receive(snapshot);
        },
        (error: unknown) => {
          attaching = undefined;
          reject(
            parseAppError(error).code === 'RESET_REQUIRED'
              ? new CatalogResetIssue(unknown)
              : new RunIssue(unknown),
          );
        },
      );
    });
    return await untilAbort(terminal, signal);
  } finally {
    stop?.();
    stopNative(attaching);
  }
}

async function streamRead(
  pluginID: string,
  request: HostActionRequest,
  signal: AbortSignal,
  dispatch: () => void,
  beforeDispatch: (() => Promise<void>) | undefined,
  approval: Approval,
): Promise<Value | undefined> {
  const work = withHostActionConnectionReady(
    pluginID,
    request.route,
    async () => {
      dispatch();
      const handle = await nativeUntilSettled(StreamAction(pluginID, request, approval), signal);
      try {
        signal.throwIfAborted();
        return await terminalSnapshot(handle, signal);
      } finally {
        releaseStream(handle);
      }
    },
    beforeDispatch,
  );
  return untilAbort(work, signal);
}

/** The most members a result is drawn as named facts; a longer one is its text. */
const resultFacts = 24;

function factsOf(value: Value): ResultFacts | undefined {
  if (value.kind !== 'map') {
    return undefined;
  }

  const entries = Object.entries(value.value);
  if (
    entries.length === 0 ||
    entries.length > resultFacts ||
    entries.some(([, member]) => member.kind === 'list' || member.kind === 'map')
  ) {
    return undefined;
  }

  return entries.map(([key, member]) => {
    if (member.kind === 'string' || member.kind === 'timestamp') {
      return [key, member.value];
    }

    return [key, member.kind === 'null' ? undefined : valueToJSONText(member)];
  });
}

function displayResult(
  item: ActionItemV1,
  value: Value | undefined,
): { message: string; text: string | undefined; facts?: ResultFacts | undefined } {
  const { outputSchema, hidden, confirmation } = item.descriptor;
  // A null or an empty map is nothing to show.
  const empty =
    value?.kind === 'null' || (value?.kind === 'map' && Object.keys(value.value).length === 0);
  if (
    outputSchema === undefined ||
    hidden === true ||
    confirmation !== undefined ||
    value === undefined ||
    value === null ||
    empty
  ) {
    return { message: 'The action finished.', text: undefined };
  }

  const text = valueToJSONText(value);
  if (text.length > resultLimit) {
    return { message: 'The action finished. Its result is too large to display.', text: undefined };
  }

  // The text stays beside the facts: a dialog that did not load says it.
  return { message: 'The action finished.', text, facts: factsOf(value) };
}

type Active = {
  readonly abort: AbortController;
  readonly changed: () => void;
  /** The plugin of a run whose question the host asks in a window of its own. */
  elsewhere?: string;
};
type Intent = {
  readonly id: number;
  readonly signal: AbortSignal;
  readonly current: () => boolean;
  readonly check: () => void;
  /**
   * `writes` marks a send after which only the host's record says what happened, and says whether the host asks before it runs it. `readyIn` is the plugin whose
   * connection `route` names: another than `pluginID` for an action that borrows one.
   */
  readonly sent: (
    pluginID: string,
    route: AccessRoute,
    writes?: { readonly asked: boolean },
    readyIn?: string,
  ) => void;
  readonly cancel: () => void;
  readonly withdraw: (issue: RunIssue) => void;
  readonly approval: (ask: Asked) => Approval;
  /** `approval` whose dialog is drawn at once, before the host asks; `close` takes it off where the host never did. */
  readonly early: (ask: Asked) => Approval & { readonly close: () => Promise<void> };
  /** Lets another run begin while this one only waits for the host. */
  readonly free: () => void;
  /** The host's record answered the last send: the run takes back nothing that it sent. */
  readonly answered: () => void;
};
/** How the host's question of a run is put to the person. */
export type Asked = {
  /** What it is on: every target of a batch. */
  readonly about: About;
  /** The person pressed the button of the host's form: that was the yes. */
  readonly reviewed?: boolean;
  /** Whether the person is still where the run was started, with what it was started on. */
  readonly stands: () => boolean;
  /** Why what it is on can no longer take it. */
  readonly why?: () => string | undefined;
  /** A connection to follow while the question is open, for a run that has no readiness watch of its own here. */
  readonly follows?: { readonly pluginID: string; readonly route: AccessRoute };
};

/** One runner per window. The store supplies catalog-issued items with body-free targets. */
/** A connection as a form found it: whether it has since come to reach another system, what is said of that, and a way to hear that it may have. */
export type Moves = (
  pluginID: string,
  connection: string,
) => {
  readonly moved: () => boolean;
  readonly sentence: () => string;
  readonly watch: (notify: () => void) => () => void;
};

/** `native`: the window is the app's own, which the host answers with a question; a page served to a browser is asked in the host's window. */
export function createActionRunner(
  store: ActionStore,
  moves?: Moves,
  native = false,
  runs?: Runs,
  /** Told of the title of a run whose form closed because the window can no longer hear its runs: no notice comes from a record that cannot be read. */
  unheard: (title: string) => void = () => undefined,
): ActionRunner {
  let dialog: ActionDialog | null = null;
  let resultCurrent: (() => boolean) | undefined;
  let releaseResult: (() => void) | undefined;
  let active: Active | undefined;
  /** Runs that gave the window up and still wait for the host. */
  const away = new Set<AbortController>();
  /** Who waits for the window to be free. */
  const waiting: Array<() => void> = [];
  const freed = () => {
    for (const resolve of waiting.splice(0)) {
      resolve();
    }
  };

  let pending: ReadonlySet<string> | undefined;
  let disposed = false;
  let nextID = 0;
  const listeners = new Set<() => void>();

  const setPending = (next: ReadonlySet<string> | undefined) => {
    if (next === pending) {
      return;
    }

    pending = next;
    for (const listener of listeners) {
      listener();
    }
  };

  let afterwards: (() => void) | undefined;

  const showAsked = async (id: string) => {
    const told = await runs?.showQuestion?.(id);
    // The question in front may be another run's: it is the one to answer first.
    if (told?.shown === false && told.another && told.other !== undefined) {
      await runs?.showQuestion?.(told.other);
    }
  };

  const raise = (plugin: string) => {
    const asked = runs
      ?.getSnapshot()
      .find((record) => record.asking === true && record.source.pluginID === plugin);
    if (asked === undefined) {
      return false;
    }

    void showAsked(asked.id).catch((error: unknown) => {
      console.warn('The question could not be shown', error);
    });
    return true;
  };

  const front = () => {
    if (dialog?.kind !== 'question') {
      // With nothing to raise the press is not swallowed: it is answered as any other while the window is busy.
      return active?.elsewhere !== undefined && raise(active.elsewhere);
    }

    // Its Cancel, unless the person is already in it. It is the question's: a sheet under it has one of its own.
    const cancel = document.querySelector<HTMLElement>(
      '[data-ov-question] [data-ov-part="cancel"]',
    );
    if (cancel?.closest('dialog')?.contains(document.activeElement) === false) {
      cancel.focus();
    }

    return true;
  };

  const show = (next: ActionDialog | null) => {
    if (next === dialog) {
      return;
    }

    dialog = next;
    if (next?.kind !== 'result') {
      resultCurrent = undefined;
      const release = releaseResult;
      releaseResult = undefined;
      release?.();
    }

    for (const listener of listeners) {
      listener();
    }
  };

  const stopWatchingStore = store.subscribe(() => {
    active?.changed();
    if (resultCurrent !== undefined && !resultCurrent()) {
      show(null);
    }
  });

  /** Whether the dialog on screen is the one of a run that is under way: its form that waits, or its status. */
  const runShown = (id: number) =>
    dialog?.id === id &&
    (dialog.kind === 'planning' || (dialog.kind === 'parameters' && dialog.sending === true));

  const dismiss = (id: number) => {
    if (dialog?.id === id && (dialog.kind === 'result' || dialog.kind === 'failure')) {
      show(null);
    }
  };

  const ask = async (
    { id, signal, cancel }: Intent,
    item: ActionItemV1,
    validateInput: ValidateInput,
    preview?: PreviewDialog,
    refused?: Refused,
    keep: (draft: Refused['draft']) => void = () => undefined,
    about: About = { items: [item], subject: undefined },
    blocked?: string,
    admit: (value: Value) => boolean = () => true,
    edit: () => void = () => undefined,
    typed?: Refused['draft'],
  ): Promise<Value> => {
    return new Promise<Value>((resolve, reject) => {
      const abort = () => {
        reject(publicIssue(signal.reason));
      };

      signal.addEventListener('abort', abort, { once: true });
      show({
        id,
        about,
        kind: 'parameters',
        item,
        blocked,
        validateInput,
        preview,
        refused,
        keep,
        edit,
        dismiss: cancel,
        draft: typed,
        state:
          item.descriptor.accepts !== undefined
            ? plannedFormOf(item, about.items)
            : about.items.length === 1
              ? formStateOf(item)
              : undefined,
        submit: (value) => {
          if (dialog?.id !== id || dialog.kind !== 'parameters' || !admit(value)) {
            return;
          }

          signal.removeEventListener('abort', abort);
          resolve(value);
        },
      });
    });
  };

  async function invoke<T>(
    available: () => boolean,
    options: LiveOptions | undefined,
    work: (intent: Intent) => Promise<T>,
    {
      catalogItem,
      about,
      showErrors = true,
      currentBeforeSend,
      release,
      revise,
      interrupted,
    }: {
      /** Whether the open form can no longer be sent for a change under it: it then stays, saying so, and nothing of it is sent. */
      readonly interrupted?: (current: () => boolean) => boolean;
      /** Hears each change that leaves the run current, to bring its form up to the newest version. */
      readonly revise?: (intent: Intent) => void;
      readonly catalogItem?: ActionItemV1 | undefined;
      /** What a failure is said to be about. Without it (a run that shows no errors) no failure dialog is shown. */
      readonly about?: About | undefined;
      readonly showErrors?: boolean;
      readonly currentBeforeSend?: () => boolean;
      readonly release?: () => void;
    } = {},
  ): Promise<T> {
    if (disposed) {
      release?.();
      throw new RunIssue(cancelled, false);
    }

    const id = ++nextID;
    // A second press cannot replace a draft or in-flight invocation.
    if (active !== undefined) {
      // The pending control or the open question already says why; a second press is dropped without a window.
      front();
      release?.();
      throw new BusyIssue();
    }

    const abort = new AbortController();
    const { signal } = abort;
    const run: Active = {
      abort,
      changed: () => {
        if (showErrors) {
          changed();
        } else {
          recheck?.();
        }
      },
    };
    /** Gives the window up while the run only waits for the host: the next one is taken at once. */
    const free = () => {
      if (active === run) {
        active = undefined;
        away.add(abort);
        freed();
      }
    };

    /** Takes the window back for a further question, once no other run has it. */
    const take = async () => {
      while (active !== undefined && active !== run) {
        await new Promise<void>((resolve) => {
          waiting.push(resolve);
        });
      }

      active = run;
      away.delete(abort);
    };

    const isLive = options?.current;
    let ready = true;
    let preflight = currentBeforeSend;
    // A window out of sight (minimised, asleep or covered, which is all one to the engine) tells nothing new of its place: it is judged again when it shows.
    const current = () =>
      ready &&
      (document.hidden || (available() && (isLive?.() ?? true) && (preflight?.() ?? true)));
    const check = () => {
      signal.throwIfAborted();
      if (!current()) {
        throw new RunIssue(stale);
      }
    };

    const demand = options?.signal;
    const retire = () => {
      if (dialog?.id === id && dialog.kind === 'result') {
        show(null);
      } else {
        abort.abort(new RunIssue(cancelled, false));
      }
    };

    const cancel = () => {
      if (dialog?.id === id && dialog.kind === 'parameters') {
        retire();
      }
    };

    const withdraw = (issue: RunIssue) => {
      abort.abort(issue);
    };

    let intent: Intent | undefined;
    /** Looks again at what the question on screen was asked about, while one is. */
    let recheck: (() => void) | undefined;
    const changed = () => {
      if (recheck !== undefined) {
        recheck();
      } else if (dialog?.kind === 'result' && dialog.id === id) {
        if (!current()) {
          show(null);
        }
        // A form has nothing on its way, so a connection made again fails nothing: it stays.
      } else if (!signal.aborted && !interrupted?.(current)) {
        if (!current()) {
          // A write handed to the host is withdrawn: what is said of it depends on whether the host had a question to hold it at.
          withdraw(
            new RunIssue(written === undefined ? stale : withdrawnCall(moved, written.asked)),
          );
        } else if (intent !== undefined) {
          revise?.(intent);
        }
      }
    };

    let unwatchReadiness: (() => void) | undefined;
    let dispatched = false;
    let written: { readonly asked: boolean } | undefined;
    let owner = catalogItem?.ref.target.pluginID;
    const sent = (
      pluginID: string,
      route: AccessRoute,
      writes?: { readonly asked: boolean },
      readyIn = pluginID,
    ) => {
      dispatched = true;
      written = writes;
      owner = pluginID;
      // Native retry admission publishes a successor before consent, retiring the predecessor.
      preflight = undefined;
      // A form that a run sent back is run again.
      unwatchReadiness?.();
      unwatchReadiness = watchHostActionReadiness(readyIn, route, () => {
        ready = false;
        changed();
      });
    };

    const questions = (asked: Asked, early: boolean) => {
      let standing: Promise<Standing> | undefined;
      const stand = async () =>
        (standing ??= loadAsking().then(({ standQuestion }) =>
          standQuestion(
            {
              id,
              signal,
              show,
              shown: () => dialog,
              ready: () => ready,
              withdraw: (why) => {
                abort.abort(WITHDRAWN[why]);
              },
              hold: (next) => {
                recheck = next;
              },
              lose: () => {
                ready = false;
                recheck?.();
              },
            },
            asked,
          ),
        ));
      if (early) {
        // A dialog that did not load is said by the question itself.
        void stand().then(
          (question) => {
            question.open();
          },
          () => undefined,
        );
      }

      return {
        reviewed: asked.reviewed,
        ask: async (question: ActionQuestion) => {
          const put = await stand();
          const sentAs = written;
          // Nothing runs while the person is asked.
          written = undefined;
          // A question the host puts itself takes no place here.
          if (!question.apart) {
            await take();
          }

          if (question.apart) {
            run.elsewhere = asked.about.items[0]?.ref.target.pluginID;
          }

          // While the person is asked, nothing runs: no control says that it waits on the host.
          const waited = pending;
          if (!question.apart) {
            setPending(undefined);
          }

          const yes = await put.ask(question);
          if (yes) {
            setPending(waited);
          }

          written = yes && sentAs !== undefined ? { asked: false } : undefined;
          return yes;
        },
        close: async () => {
          (await standing?.catch(() => undefined))?.close();
        },
      };
    };

    const approval = (asked: Asked): Approval => questions(asked, false);
    const early = (asked: Asked) => questions(asked, true);

    // Delete observes its own cancellable receipt; do not race away acknowledged outcomes.
    active = run;
    let unwatch: (() => void) | undefined;
    try {
      if (demand?.aborted) {
        retire();
      } else {
        demand?.addEventListener('abort', retire, { once: true });
      }

      if (showErrors) {
        unwatch = options?.watch?.(changed);
      }

      check();
      intent = {
        id,
        signal,
        current,
        check,
        sent,
        cancel,
        withdraw,
        approval,
        early,
        free,
        answered: () => {
          written = undefined;
        },
      };
      return await work(intent);
    } catch (error) {
      if (!showErrors) {
        throw error;
      }

      const reported = publicIssue(error, owner);
      const issue = signal.aborted ? publicIssue(signal.reason, owner) : reported;
      if (dispatched && catalogItem !== undefined && reported instanceof CatalogResetIssue) {
        store.refreshAfterReset(catalogItem);
      }

      if (!disposed) {
        show(
          issue.show && about !== undefined
            ? {
                id,
                about,
                kind: 'failure',
                message: issue.message,
                dismiss: () => {
                  dismiss(id);
                },
              }
            : null,
        );
      }

      throw issue;
    } finally {
      away.delete(abort);
      if (active === run) {
        active = undefined;
        setPending(undefined);
        freed();
      }

      const clean = () => {
        demand?.removeEventListener('abort', retire);
        unwatch?.();
        unwatchReadiness?.();
        release?.();
      };

      if (dialog?.kind === 'result' && dialog.id === id) {
        releaseResult = clean;
      } else {
        clean();
      }

      // What waited for this run to be over, as the form that takes the place of its.
      const next = afterwards;
      afterwards = undefined;
      next?.();
    }
  }

  async function runAction(item: ActionItemV1, options?: RunOptions): Promise<void> {
    const { descriptor } = item;
    const follow = options?.follow;
    const needsRevision = requiresSourceRevision(descriptor);
    // A catalog receipt alone does not prove that its instance is still displayed.
    const hasEvidence =
      !needsRevision ||
      (Boolean(item.expectedSourceRevision) &&
        (options?.current !== undefined || follow !== undefined));
    // The newest version of the object, and why it cannot take the action, as `follow` last told.
    let latest = item;
    /** `why` withdraws a call already handed to the host: for an object that is gone, is another one, or may be. */
    let lapse: { readonly message: string; readonly why?: Withdrawal } | undefined;
    const reference = item.ref.target.reference;
    // Without an incarnation nothing tells a new version from another object under the same name.
    const unpinned = reference !== undefined && reference.incarnation === undefined;
    /** Whether `follow` could tell just now. */
    const look = (): boolean => {
      if (follow === undefined) {
        return true;
      }

      const seen = document.hidden ? undefined : follow();
      if (seen === undefined) {
        return false;
      }

      if (typeof seen === 'string') {
        if (lapse?.message !== mayBeReplaced) {
          const why =
            seen === 'replaced' ? replacedObject : seen === 'gone' ? goneObject : undefined;
          lapse = { message: lapses[seen], ...(why === undefined ? {} : { why }) };
        }

        return true;
      }

      if (
        lapse?.message === mayBeReplaced ||
        (unpinned && seen.unpinnedVersion !== item.unpinnedVersion)
      ) {
        lapse = { message: mayBeReplaced, why: changedObject };
        return true;
      }

      latest = seen;
      const { disabledReason } = seen;
      // What the person reads and confirms must still be the declaration they chose. A catalog read again declares it in a new object.
      if (
        !store.current(seen) ||
        (seen.descriptor !== descriptor &&
          JSON.stringify(seen.descriptor) !== JSON.stringify(descriptor)) ||
        (needsRevision && !seen.expectedSourceRevision)
      ) {
        lapse = {
          message:
            needsRevision && !seen.expectedSourceRevision ? lapses.withdrawn : catalogChanged,
        };
      } else if (
        disabledReason !== undefined &&
        disabledReason !== ACCESS_NOT_CHECKED &&
        disabledReason !== ACCESS_CHECKING &&
        disabledReason !== ACCESS_UNKNOWN
      ) {
        // The provider arm was answered when the action was chosen; a new version has no answer yet, and the plugin enforces it.
        lapse = { message: `This action is no longer offered: ${disabledReason}` };
      } else {
        lapse = undefined;
      }

      return true;
    };

    let sentToHost = false;
    let held: Value | undefined;
    const revise = ({ id, withdraw }: Intent) => {
      const told = look();
      if (dialog?.kind === 'parameters' && dialog.id === id && dialog.sending !== true) {
        if (held !== undefined) {
          if (told) {
            dialog.submit(held);
          }
        } else if (
          dialog.blocked !== lapse?.message ||
          (needsRevision && dialog.item.expectedSourceRevision !== latest.expectedSourceRevision) ||
          (dialog.state !== undefined && dialog.state.version !== versionOf(latest))
        ) {
          const state = dialog.state && { ...dialog.state, version: versionOf(latest) };
          show({ ...dialog, item: latest, blocked: lapse?.message, state });
        }
      } else if (sentToHost && lapse?.why !== undefined) {
        withdraw(new RunIssue(withdrawnCall(lapse.why, asksFirst(descriptor))));
      }
    };

    const available = () =>
      hasEvidence &&
      item.disabledReason === undefined &&
      (follow !== undefined || store.current(item));
    // The connection as the action found it (of another plugin than the action's own, where it borrows one).
    const opened = pinActionReadiness(
      item.descriptor.connectionOwner ?? item.ref.target.pluginID,
      item.ref.target.route,
    );
    // A connection that comes to reach another system takes its open form with it: what was typed was meant for the other one.
    const move = moves?.(
      item.descriptor.connectionOwner ?? item.ref.target.pluginID,
      item.ref.target.route.connection,
    );
    let looked: (() => void) | undefined;
    const unwatchMove = move?.watch(() => {
      if (!move.moved()) {
        return;
      }

      if (dialog?.kind === 'parameters' && dialog.sending !== true) {
        dialog.dismiss();
      } else {
        looked?.();
      }
    });
    const stays = options?.stays;
    const openAgain = (typed: Refused['draft']) => {
      const take = places.find(item);
      const open = typeof take === 'function' ? take() : undefined;
      if (open !== undefined && dialog?.kind === 'parameters') {
        afterwards = () => {
          open(typed, options?.preview === true);
        };

        dialog.dismiss();
      }
    };

    /** A form that lapsed stays lapsed, and from then on the pages that stand are asked of it. */
    let lapsed = false;
    let unwatch: (() => void) | undefined;
    /**
     * Keeps the open form where it can no longer be sent for a change under it: its connection was made again, or, where the place can open it anew, what it was opened on was read again while the person stayed. Nothing was sent, so nothing
     * failed. A connection that was removed ends the form.
     *
     * Opened anew it is by a page that stands then, which need not be the one it was opened on.
     */
    const keptForm = (current: () => boolean) => {
      if (dialog?.kind !== 'parameters' || dialog.sending === true || opened.removed()) {
        return false;
      }

      const here = stays?.() === true;
      if (!lapsed) {
        if (!opened.madeAgain() && !(here && !current())) {
          return false;
        }

        lapsed = true;
        unwatch = stays && places.watch(() => keptForm(current));
      }

      const found = here ? places.find(item) : undefined;
      // An object that is no longer there is said to be gone: there is nothing to open the form on.
      const blocked = found === 'gone' ? lapses.gone : opened.madeAgain() ? remade : changedPage;
      const again = !here || found === 'gone' ? undefined : found === undefined ? null : openAgain;
      // Only a change is shown: what draws it asks this again.
      if (dialog.blocked !== blocked || dialog.again !== again) {
        show({ ...dialog, blocked, again });
      }

      return true;
    };

    const planned = options?.planned;
    // What every dialog of the run is about. A run on chosen objects is about them, each on the connection the action runs on, and not about the action alone.
    const about: About = {
      items:
        planned === undefined
          ? [item]
          : (planned.map((reference) => ({
              ...item,
              ref: { ...item.ref, target: { ...item.ref.target, reference } },
            })) as [ActionItemV1, ...ActionItemV1[]]),
      subject: planned === undefined || planned.length === 1 ? options?.subject : undefined,
    };
    return invoke(
      available,
      options,
      async (intent) => {
        const {
          ref: {
            action,
            target: { pluginID },
          },
        } = item;
        const { id, signal, check, current, sent } = intent;
        const { authorize, retryOf } = options ?? {};
        // The plugin whose connection the route names: another than the action's own where it borrows one.
        const readyIn = item.descriptor.connectionOwner ?? pluginID;
        /** Before anything is sent: the place stands and the newest version takes the action. */
        const verify = () => {
          check();
          look();
          if (lapse !== undefined) {
            throw new RunIssue(lapse.message);
          }
        };

        if (!store.current(item)) {
          throw new RunIssue(stale);
        }

        if (descriptor.effect === 'open-ui') {
          throw new RunIssue('This action requires a local UI handler.');
        }

        const tracked = descriptor.effect === 'write' || descriptor.effect === 'destructive';
        if (isHostActionID(action) || (retryOf !== undefined && (!tracked || retryOf === ''))) {
          throw new RunIssue(stale);
        }

        const supplied = options?.input;
        if (retryOf !== undefined && needsRevision && supplied !== undefined) {
          rejectRevisionMismatch(supplied, item.expectedSourceRevision!);
        }

        const beforeDispatch =
          authorize === undefined
            ? undefined
            : async () => {
                verify();
                if (!(await authorize())) {
                  throw new RunIssue(stale);
                }
              };

        const previewFirst = options?.preview === true;
        const dryRun = previewFor(item, () => latest, store, verify, beforeDispatch);
        // Only an action that declares a dry run, asked for by a person with no input already in hand, opens in preview mode.
        if (
          previewFirst &&
          (dryRun === undefined || retryOf !== undefined || supplied !== undefined)
        ) {
          throw new RunIssue(stale);
        }

        const asks =
          (retryOf !== undefined || supplied === undefined) &&
          (needsParameters(descriptor) || previewFirst);
        let refused: Refused | undefined;
        // What the form showed when it was submitted is what runs.
        let shown = latest;
        const fits = (value: Value) => {
          const catalogToken = tracked ? store.catalogToken(latest) : undefined;
          assertHostActionRequestBudget(
            pluginID,
            singleEnvelope(latest, value, tracked, retryOf, revisionOf(latest), catalogToken),
          );
        };

        /**
         * Whether the form's submit is taken: not while the newest version cannot take the action, or moved the revision the form shows. A page reads its object
         * again for each version, so a press can fall in between: it is held, and taken as soon as the object can be told.
         */
        const admit = (value: Value): boolean => {
          if (keptForm(current)) {
            return false;
          }

          if (follow !== undefined && current() && dialog?.kind === 'parameters') {
            const told = look();
            held = told ? undefined : value;
            const moved =
              needsRevision && latest.expectedSourceRevision !== dialog.item.expectedSourceRevision;
            if (!told || lapse !== undefined || moved) {
              show({
                ...dialog,
                item: latest,
                blocked: lapse?.message ?? (told ? undefined : unread),
              });
              return false;
            }
          }

          shown = latest;
          return true;
        };

        const edit = () => {
          if (held !== undefined && dialog?.kind === 'parameters') {
            held = undefined;
            show({ ...dialog, item: latest, blocked: lapse?.message });
          }
        };

        const sendWrite = (route: AccessRoute) => {
          verify();
          sent(pluginID, route, { asked: asksFirst(descriptor) }, readyIn);
          signal.throwIfAborted();
          sentToHost = true;
        };

        // The host's question, where it asks one: a form's button was the yes already.
        const approval = intent.approval({
          about: { items: [item], subject: options?.subject },
          reviewed: asks && hasParameters(descriptor),
          stands: current,
          why: () => {
            look();
            return move?.moved() === true ? move.sentence() : lapse?.message;
          },
        });
        looked = () => {
          active?.changed();
        };

        let failure: string | undefined;
        // What was typed for a run that comes back to its form after the status of it took the form's place.
        let kept: Refused['draft'] | undefined;
        /** A form that was not accepted asks again, with what was typed and why. */
        const again = (draft: Refused['draft'], why: string) => {
          check();
          kept = draft;
          refused = undefined;
          failure = why;
          sentToHost = false;
          intent.answered();
          setPending(undefined);
        };
        // Once, and again for each run that sends the form back: with the fields it refused, or with the server's words.
        for (;;) {
          let draft: Refused['draft'] = {};
          // A form sent back keeps what was typed, so it reopens and says what it cannot send.
          if (refused === undefined && failure === undefined) {
            verify();
          }

          shown = latest;
          held = undefined;
          // A run with no form takes its input at once: nothing of it waits a turn.
          let input: Value;
          if (asks) {
            const answered = ask(
              intent,
              latest,
              fits,
              dryRun === undefined ? undefined : { ask: dryRun, auto: previewFirst },
              refused,
              (value) => {
                draft = value;
              },
              about,
              lapse?.message,
              admit,
              edit,
              kept ?? options?.draft,
            );
            if (failure !== undefined && dialog?.kind === 'parameters') {
              show({ ...dialog, failure });
            }

            input = await answered;
          } else {
            input =
              retryOf === undefined && supplied !== undefined
                ? structuredClone(supplied)
                : emptyParameters(descriptor);
          }

          verify();
          if (planned !== undefined) {
            const { action } = shown.ref;
            const token = crypto.randomUUID();
            // The host asks in its own window about what was planned: this window sends no yes, and can only stop. It hears
            // of each write as it begins, and at the end the call's own answer says what was written.
            let stopping = false;
            let writing: { readonly at: number; readonly of: number } | undefined;
            let asked = false;
            let overdue: ReturnType<typeof setTimeout> | undefined;
            const { promise: unanswered, reject: giveUp } = Promise.withResolvers<never>();
            const cancelPlan = () => {
              // A second press is the same wish.
              if (stopping) {
                return;
              }

              stopping = true;
              planningNow();
              overdue = setTimeout(() => {
                giveUp(new RunIssue(planUnheard));
              }, stopAnswerMs);
              // A stop that is refused or lost stops nothing: the wait ends at once, which withdraws the call, so that nothing
              // more is written.
              void Promise.resolve(StopPlan(pluginID, token)).catch(() => {
                giveUp(new RunIssue(planUnheard));
              });
            };

            const planningNow = () => {
              show({ id, about, kind: 'planning', stopping, asked, writing, dismiss: cancelPlan });
            };

            // A form stays with what was typed until the host asks: a field the plugin refuses is marked in it.
            if (asks && dialog?.kind === 'parameters') {
              show({
                ...dialog,
                sending: true,
                stops: true,
                failure: undefined,
                blocked: undefined,
                dismiss: cancelPlan,
              });
            } else {
              planningNow();
            }

            setPending(new Set([actionPendingKey(item)]));
            // The host may write once the person has said yes in its window: a withdrawal after that says to check Activity.
            sent(pluginID, shown.ref.target.route, { asked: true }, readyIn);
            const call = PlanAction(
              pluginID,
              {
                route: shown.ref.target.route,
                action,
                input,
                expectedDescriptor: shown.descriptor,
                chosen: planned,
              },
              token,
            );
            const drop = () => {
              stopNative(call);
            };

            signal.addEventListener('abort', drop, { once: true });
            const deaf = onPlanProgress(token, (at, of) => {
              asked = of === 0;
              writing = asked ? undefined : { at, of };
              // A dialog of something else that took this one's place stays.
              if (runShown(id)) {
                planningNow();
              }
            });
            let answer: {
              readonly record?: ActivityRecord;
              readonly message?: string;
              readonly sent?: readonly string[];
            };
            try {
              answer = await Promise.race([call, unanswered]);
            } catch (error) {
              if (signal.aborted) {
                throw error;
              }

              if (!stopping) {
                const { code, fields } = parseAppError(error);
                // A field the plugin refused, or what would change did not hold: nothing was written, and the form says it
                // over what was typed, at the field where one is named.
                if (
                  !asks ||
                  code === 'RESET_REQUIRED' ||
                  (fields === undefined && code !== 'CONFLICT')
                ) {
                  throw plannedRefusal(error, pluginID);
                }

                check();
                intent.answered();
                setPending(undefined);
                kept = draft;
                refused = fields === undefined ? undefined : { draft, fields };
                failure =
                  fields === undefined ? plannedRefusal(error, pluginID).message : undefined;
                continue;
              }

              // A run that sent nothing is over with its question. Of any other end of a stopped one, the outcome is not told.
              if (parseAppError(error).notDispatched === true) {
                show(null);
                return;
              }

              drop();
              throw new RunIssue(planUnheard);
            } finally {
              clearTimeout(overdue);
              signal.removeEventListener('abort', drop);
              deaf();
            }

            // Nothing is checked again here: what was written is written, wherever the person stands now. A person who
            // stopped the run is told what was written, and nothing where nothing was. Else the host says where nothing
            // was written, or there is more to do, and the run's record says the rest.
            if (!stopping && answer.record !== undefined) {
              options?.recorded?.(answer.record);
            }

            const said = stopping
              ? answer.sent?.length
                ? planStopped
                : undefined
              : answer.message;
            show(
              said === undefined || said === ''
                ? null
                : {
                    id,
                    about,
                    kind: 'result',
                    message: said,
                    text: stopping ? answer.sent?.join('\n') : undefined,
                    dismiss: () => {
                      dismiss(id);
                    },
                  },
            );
            return;
          }

          const catalogToken = tracked ? store.catalogToken(shown) : undefined;
          const envelope = singleEnvelope(
            shown,
            input,
            tracked,
            retryOf,
            revisionOf(shown),
            catalogToken,
          );
          // A form whose write can be refused stays, with what was typed, until the first answer; every other run closes its form at once, and the triggering control shows the wait.
          const gone = new AbortController();
          const waits =
            runs !== undefined &&
            asks &&
            dialog?.kind === 'parameters' &&
            (envelope.lane === 'tracked' || envelope.lane === 'retry')
              ? runs
              : undefined;
          if (waits !== undefined && dialog?.kind === 'parameters') {
            show({
              ...dialog,
              sending: true,
              failure: undefined,
              dismiss: () => {
                show(null);
                gone.abort();
              },
            });
          } else {
            show(null);
          }

          setPending(new Set([actionPendingKey(item)]));

          if (envelope.lane === 'tracked' || envelope.lane === 'retry') {
            const { route } = envelope.request.request;
            let record: ActivityRecord;
            try {
              record = await admitMutation(
                pluginID,
                route,
                signal,
                envelope,
                () => {
                  sendWrite(route);
                },
                beforeDispatch,
                readyIn,
                approval,
              );
            } catch (error) {
              const denial = asks ? denialOf(error, pluginID) : undefined;
              if (denial === undefined || gone.signal.aborted) {
                throw error;
              }

              again(draft, denial);
              continue;
            }

            // Admission is not completion. The operation's host-owned activity reports its outcome.
            const answer =
              waits === undefined || gone.signal.aborted
                ? 'taken'
                : await firstAnswer(
                    record,
                    waits,
                    AbortSignal.any([signal, gone.signal]),
                    descriptor.streaming ? HOLD_MS : undefined,
                  );
            // An admission the host acknowledged is no failure, whatever ended the wait.
            const heard = !gone.signal.aborted && !signal.aborted;
            if (heard && typeof answer === 'object') {
              // Refused: the form asks again, with what was typed and the server's words.
              kept = draft;
              failure = answer.refused;
              sentToHost = false;
              intent.answered();
              setPending(undefined);
              continue;
            }

            // With a form that waited, the run's own notice says how it ended, from its record: a second voice here could only contradict it.
            if (waits === undefined) {
              requireKnownAdmission(record.task?.state);
            } else if (heard && answer === 'lost') {
              unheard(actionTitle(item, 1, options?.subject));
            }

            show(null);
            return;
          }

          verify();
          const { request } = envelope;
          let value: Value | undefined;
          try {
            value =
              envelope.lane === 'stream'
                ? await streamRead(
                    pluginID,
                    request,
                    signal,
                    () => {
                      verify();
                      sent(pluginID, request.route);
                      signal.throwIfAborted();
                    },
                    beforeDispatch,
                    approval,
                  )
                : await callHostAction({
                    pluginID,
                    request,
                    signal,
                    authorize,
                    approval,
                    current: () => {
                      if (!current()) {
                        return false;
                      }

                      sent(pluginID, request.route, undefined, readyIn);
                      return !signal.aborted;
                    },
                  });
          } catch (error) {
            const denial = asks ? denialOf(error, pluginID) : undefined;
            if (denial !== undefined) {
              again(draft, denial);
              continue;
            }

            const { code, fields } = parseAppError(error);
            // Changed actions come first: the catalog is read again, and what was typed is not for the form of the new action.
            if (!asks || fields === undefined || code === 'RESET_REQUIRED') {
              throw error;
            }

            check();
            setPending(undefined);
            refused = { draft, fields };
            failure = undefined;
            continue;
          }

          check();
          resultCurrent = current;
          show({
            id,
            about: { items: [item], subject: options?.subject },
            kind: 'result',
            ...displayResult(item, value),
            dismiss: () => {
              dismiss(id);
            },
          });
          return;
        }
      },
      {
        catalogItem: item,
        about,
        revise: follow === undefined ? undefined : revise,
        interrupted: keptForm,
        currentBeforeSend: options?.retryOf === undefined ? undefined : options.retryCurrent,
        release: () => {
          unwatch?.();
          unwatchMove?.();
          options?.release?.();
        },
      },
    );
  }

  async function runBulk(
    items: readonly ActionItemV1[],
    options?: BulkOptions,
  ): Promise<ActivityRecord> {
    // The caller's selection may change while the common form is open. Never dispatch that new set.
    const selected = items.length <= maxBulkTargets ? [...items] : [];
    return invoke(
      () => selected.every((item) => item.disabledReason === undefined && store.current(item)),
      options,
      async (intent) => {
        assertBulk(selected);
        const first = selected[0];
        const { pluginID, route } = first.ref.target;
        const { descriptor } = first;
        const { signal, check, sent } = intent;
        const catalogToken = store.catalogToken(first);
        const request = (input: Value) => ({
          ...(catalogToken === undefined ? undefined : { catalogToken }),
          requests: selected.map(({ ref }) => {
            const { reference } = ref.target;
            if (reference === undefined) {
              throw new RunIssue(invalidBatch);
            }

            return { route, reference, action: ref.action, expectedDescriptor: descriptor, input };
          }),
        });
        const supplied = options?.input;
        const asks = supplied === undefined && needsParameters(descriptor);
        const about: About = { items: selected, subject: undefined };
        // A new version of a target is the host's to judge: the question stands while the person and what they selected do.
        const approval = intent.approval({
          about,
          reviewed: supplied === undefined && hasParameters(descriptor),
          stands: () => options?.current?.() ?? true,
        });
        let typed: Refused['draft'] | undefined;
        const keep = (draft: Refused['draft']) => {
          typed = draft;
        };
        let failure: string | undefined;
        let record: ActivityRecord;
        // Once, and again for each batch that the plugin does not allow: with what was typed and why.
        for (;;) {
          let input: Value;
          if (asks) {
            const answered = ask(
              intent,
              first,
              (value) => {
                assertHostActionRequestBudget(pluginID, { lane: 'bulk', request: request(value) });
              },
              undefined,
              undefined,
              keep,
              about,
              undefined,
              undefined,
              undefined,
              typed,
            );
            if (failure !== undefined && dialog?.kind === 'parameters') {
              show({ ...dialog, failure });
            }

            input = await answered;
          } else {
            input =
              supplied === undefined ? emptyParameters(descriptor) : structuredClone(supplied);
          }

          check();
          show(null);
          setPending(
            new Set([
              bulkPendingKey(pluginID, route.connection, first.ref.action),
              ...selected.map(actionPendingKey),
            ]),
          );
          try {
            record = await admitMutation(
              pluginID,
              route,
              signal,
              { lane: 'bulk', request: request(input) },
              () => {
                check();
                sent(pluginID, route, { asked: asksFirst(descriptor) });
                signal.throwIfAborted();
              },
              undefined,
              pluginID,
              approval,
            );
            break;
          } catch (error) {
            failure = asks ? denialOf(error, pluginID) : undefined;
            if (failure === undefined) {
              throw error;
            }

            check();
            intent.answered();
            setPending(undefined);
          }
        }

        requireKnownAdmission(record.task?.state);
        if (record.task === undefined) {
          throw new RunIssue(unknown);
        }

        show(null);
        return record;
      },
      {
        catalogItem: selected[0],
        about: selected.length === 0 ? undefined : { items: selected, subject: undefined },
      },
    );
  }

  async function runDelete(
    item: ActionItemV1,
    { request, current: origin, watch, execute, many, onAnswer }: DeleteOptions,
  ): Promise<DeleteBatchResult> {
    let delegated = false;
    return invoke(
      () => item.disabledReason === undefined && store.current(item),
      { current: origin },
      async ({ current, signal, approval, early, free }) => {
        const {
          action,
          target: { pluginID, route, reference },
        } = item.ref;
        if (
          !isHostActionID(action) ||
          reference === undefined ||
          route.connection !== request.route.connection
        ) {
          throw new RunIssue(stale);
        }

        const anchor = addressKey(reference.address);
        if (
          anchor === undefined ||
          !request.targets.some(
            ({ reference: exact }) =>
              exact.incarnation === reference.incarnation && addressKey(exact.address) === anchor,
          )
        ) {
          throw new RunIssue(stale);
        }

        show(null);
        delegated = true;
        // What changes in the object is the host's to judge: the question, and the delete, stand while the page and the connection do.
        const stands = () => !signal.aborted && origin();
        const about = {
          items: request.targets.map((exact) => ({
            ...item,
            ref: { ...item.ref, target: { ...item.ref.target, reference: exact.reference } },
          })),
          subject: undefined,
          many,
          deletes: true as const,
        };
        const asked: Asked = { about, stands, follows: { pluginID, route } };
        // The app's own window draws the dialog at once, while the host reads what goes with the delete. A page served to a browser is asked in the host's window, and a connection that is known to be down is refused at once.
        let down = false;
        watchHostActionReadiness(pluginID, route, () => {
          down = true;
        })();
        const question = native && !down ? early(asked) : undefined;
        const held = question ?? approval(asked);
        // Without a dialog of its own here, the run only waits; with one, from its answer on.
        if (question === undefined) {
          free();
        }

        const work = execute({
          pluginID,
          route,
          targets: request.targets,
          current: () => !signal.aborted && current(),
          approval: {
            ...held,
            ask: async (one: ActionQuestion) => {
              onAnswer?.(false);
              const yes = await held.ask(one);
              free();
              // A question that the host asks in a window of its own has its yes there: this one is not told.
              if (yes && !one.apart) {
                onAnswer?.(true);
              }

              return yes;
            },
          },
          watch: (changed) => {
            const both = () => {
              changed();
              active?.changed();
            };

            const unstore = store.subscribe(both);
            const unwatch = watch?.(both);
            signal.addEventListener('abort', both, { once: true });
            return () => {
              unstore();
              unwatch?.();
              signal.removeEventListener('abort', both);
            };
          },
        });
        if (question === undefined) {
          return work;
        }

        // Left before the host asked, or not asked in time: nothing was approved, so the run is over at once, whenever the host answers.
        const over = new Promise<never>((_, reject) => {
          signal.addEventListener(
            'abort',
            () => {
              const why = Object.values(WITHDRAWN).find((one) => one === signal.reason);
              if (why !== undefined) {
                reject(Object.assign(new Error(why.detail), why));
              }
            },
            { once: true },
          );
        });
        return Promise.race([over, work]).finally(question.close);
      },
      { showErrors: false },
    ).catch((error: unknown) => {
      if (delegated) {
        throw error;
      }

      const problem = publicIssue(error);
      const refusal =
        problem instanceof BusyIssue
          ? { type: ErrorTypes.RESOURCE_LIMIT, status: 429, code: 'RESOURCE_LIMIT' }
          : { type: ErrorTypes.RESOURCE_RESET_REQUIRED, status: 409, code: 'RESET_REQUIRED' };
      throw Object.assign(problem, refusal, {
        title: 'Delete not started',
        detail: problem.message,
        recovery: 'none',
        notDispatched: true,
      });
    });
  }

  const askPage: ActionRunner['askPage'] = async (item, question, { stands, watch, signal }) =>
    invoke(
      () => true,
      { current: stands, watch, signal },
      async ({ approval }) =>
        approval({
          about: { items: [item], subject: undefined },
          stands,
          follows: item.ref.target,
        }).ask(question),
    )
      // Another run holds the window, or the page is gone already: nobody was asked, and nothing is approved.
      .catch(() => false);

  return {
    runAction,
    runBulk,
    runDelete,
    askPage,
    subscribe: (listener) => {
      if (!disposed) {
        listeners.add(listener);
      }

      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => dialog,
    getPending: () => pending,
    pending: (item) => pending?.has(actionPendingKey(item)) === true,
    front,
    raise,
    busy: () => active !== undefined,
    dispose: () => {
      if (disposed) {
        return;
      }

      disposed = true;
      stopWatchingStore();
      for (const abort of [...away, active?.abort]) {
        abort?.abort(new RunIssue(cancelled, false));
      }

      show(null);
      listeners.clear();
    },
  };
}
