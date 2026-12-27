import { Call, Events, type CancellablePromise } from '@wailsio/runtime';
import { startResourceOnlyAction } from '../action/tracked';
import { encodeActivityRequestJSON } from '../resource/v2/requestJSON';
import { projectActivityRecord, projectActivityRecords } from './proposals';
import type {
  ActivityChange,
  ActivityObservationError,
  ActivityRecord,
  ActivityRunDetail,
  ActivitySnapshot,
  ActivitySpec,
  ActivitySubscription,
  AlertRequest,
  BeginTaskRequest,
  FinishTaskRequest,
  ReportTaskRequest,
  ResolveAlertRequest,
  SetPresentationRequest,
} from './types';

const service = 'github.com/omniviewdev/omniview/backend/pkg/activity.FrontendService';
function invoke<T>(method: string, ...args: unknown[]): CancellablePromise<T> {
  return Call.ByName(`${service}.${method}`, ...args);
}

/** With the texts of messages. Where that is refused, as to the audit browser, without them. */
const withText = async <T>(method: 'Subscribe' | 'Attach' | 'Snapshot', ...args: unknown[]): Promise<T> =>
  invoke<T>(`${method}WithText`, ...args).catch(async () => invoke<T>(method, ...args));

// A producer capability belongs to this document, not an observing React mount.
// Unsubscribing a view leaves this capability valid until its heartbeat expires.
let producerSession: Promise<ActivitySubscription> | undefined;
let unclaimedSubscription: Promise<ActivitySubscription> | undefined;
function subscribeNative() {
  return withText<ActivitySubscription>('Subscribe').then(subscription => {
    const snapshot = projectActivityRecords(subscription.snapshot);
    return snapshot === subscription.snapshot ? subscription : { ...subscription, snapshot };
  });
}
function producer() {
  if (!producerSession) {
    producerSession = subscribeNative();
    unclaimedSubscription = producerSession;
  }
  return producerSession;
}
function subscribe(): Promise<ActivitySubscription> {
  if (unclaimedSubscription) {
    const subscription = unclaimedSubscription;
    unclaimedSubscription = undefined;
    return subscription;
  }
  const subscription = subscribeNative();
  producerSession ??= subscription;
  return subscription;
}
async function report(method: string, ...args: unknown[]): Promise<ActivityRecord> {
  const session = await producer();
  return invoke<ActivityRecord>(method, session.id, ...args).then(projectActivityRecord);
}
async function heartbeat(): Promise<void> {
  const current = producer();
  try {
    const session = await current;
    await invoke<void>('Heartbeat', session.id);
  } catch (error) {
    if (producerSession === current) {
      producerSession = undefined;
      unclaimedSubscription = undefined;
    }
    throw error;
  }
}

export const activityClient = {
  heartbeat,
  subscribe,
  attach: (id: string) => withText<ActivitySnapshot>('Attach', id).then(snapshot => projectActivityRecords(snapshot)),
  /** Attaches again, for the texts that the first time did not bring. */
  attachText: (id: string) => invoke<ActivitySnapshot>('AttachWithText', id).then(snapshot => projectActivityRecords(snapshot)),
  snapshot: () => withText<ActivitySnapshot>('Snapshot').then(snapshot => projectActivityRecords(snapshot)),
  readRun: (id: string) => invoke<ActivityRunDetail>('ReadRun', id),
  unsubscribe: (id: string) => invoke<void>('Unsubscribe', id),
  /** The host sends on one of the two: with the texts of messages, or without. */
  listen: (id: string, apply: (change: ActivityChange) => void) => {
    const stops = ['text', 'change'].map((feed) => Events.On(`activity/${feed}/${id}`, (event) => {
      if (event.sender !== undefined && event.sender !== '') {
        return;
      }

      apply(projectActivityRecords(event.data as ActivityChange));
    }));
    return () => {
      for (const stop of stops) stop();
    };
  },
  listenObservationErrors: (receive: (error: ActivityObservationError) => void) =>
    Events.On('activity/observation-error', (event) => {
      if (event.sender !== undefined && event.sender !== '') {
        return;
      }

      receive(event.data as ActivityObservationError);
    }),
  beginTask: (request: BeginTaskRequest) =>
    report('BeginTask', encodeActivityRequestJSON(request)),
  reportTask: (request: ReportTaskRequest) =>
    report('ReportTask', encodeActivityRequestJSON(request)),
  finishTask: (request: FinishTaskRequest) =>
    report('FinishTask', encodeActivityRequestJSON(request)),
  publishMessage: (request: ActivitySpec) =>
    report('PublishMessage', encodeActivityRequestJSON(request)),
  upsertAlert: (request: AlertRequest) =>
    report('UpsertAlert', encodeActivityRequestJSON(request)),
  resolveAlert: (request: ResolveAlertRequest) => report('ResolveAlert', request),
  setPresentation: (request: SetPresentationRequest) =>
    invoke<ActivityRecord>('SetPresentation', request).then(projectActivityRecord),
  clearHistory: () => invoke<void>('ClearHistory'),
  requestCancellation: (id: string) =>
    invoke<ActivityRecord>('RequestCancellation', id).then(projectActivityRecord),
  /** Brings the question a run waits for to the front. `another`: the one that is open is not of this run, and `other` is the run it is of. */
  showQuestion: (id: string) => invoke<{ readonly shown: boolean; readonly another: boolean; readonly other?: string }>('ShowQuestion', id),
  /** Asks which of these runs this window tells the person of. The others are told of elsewhere, or were already; `later`: ask again. */
  takeNotices: (ids: readonly string[], question: boolean, visible: boolean, focused: boolean) =>
    invoke<{ readonly mine: readonly string[]; readonly later: readonly string[] }>('TakeNotices', ids, question, visible, focused),
  startResourceAction: startResourceOnlyAction,
};
export type ActivityClient = typeof activityClient;

/** The host's question before a run is stopped. `apart`: a window of the host's asks it, so nothing is drawn here and the answer is sent at once. `none`: the stop only ends the watching, so there is nothing to ask, and `id` is empty. */
export type StopQuestion = { readonly id: string; readonly apart?: boolean; readonly none?: boolean };
type StopAnswer = { readonly record?: ActivityRecord; readonly question?: StopQuestion };

/** Keeps that a person has seen these records, with one write, for every window. */
export const markRead = async (ids: readonly string[]): Promise<void> => invoke<void>('MarkRead', ids);

/** What this window is to open because a person pressed a notification of the system. It is answered once. */
export const takeOpened = async (): Promise<{ readonly open: boolean; readonly run?: string }> => invoke('TakeOpened');

/** Asks the host what comes before a stop. Nothing is stopped. None of these is a member of `activityClient`, which a plugin can hold. */
export const askStop = (id: string) => invoke<StopQuestion>('AskStop', id);

/**
 * Stops a run for the person who pressed Stop in the host's own interface, whichever window started it. `question` is the one they said yes to. Without one, or where the host holds it no more, their press is the yes to a new one.
 * `undefined`: they said no in the host's window.
 */
export async function stopRun(id: string, question?: string): Promise<ActivityRecord | undefined> {
  const answer = await invoke<StopAnswer>('StopRun', id, question ?? (await askStop(id)).id);
  const { record } = answer.question === undefined ? answer : await invoke<StopAnswer>('StopRun', id, answer.question.id);
  return record === undefined ? undefined : projectActivityRecord(record);
}
