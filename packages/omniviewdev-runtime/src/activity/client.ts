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

// A producer capability belongs to this document, not an observing React mount.
// Unsubscribing a view leaves this capability valid until its heartbeat expires.
let producerSession: Promise<ActivitySubscription> | undefined;
let unclaimedSubscription: Promise<ActivitySubscription> | undefined;
function subscribeNative() {
  return invoke<ActivitySubscription>('Subscribe').then(subscription => {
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
  attach: (id: string) => invoke<ActivitySnapshot>('Attach', id).then(snapshot => projectActivityRecords(snapshot)),
  snapshot: () => invoke<ActivitySnapshot>('Snapshot').then(snapshot => projectActivityRecords(snapshot)),
  readRun: (id: string) => invoke<ActivityRunDetail>('ReadRun', id),
  unsubscribe: (id: string) => invoke<void>('Unsubscribe', id),
  listen: (id: string, apply: (change: ActivityChange) => void) =>
    Events.On(`activity/change/${id}`, (event) => {
      if (event.sender !== undefined && event.sender !== '') {
        return;
      }

      apply(projectActivityRecords(event.data as ActivityChange));
    }),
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

/** Stops a run for the person who pressed Stop in the host's own interface, whichever window started it. It is no member of `activityClient`, which a plugin can hold. */
export const stopRun = (id: string) => invoke<ActivityRecord>('StopRun', id).then(projectActivityRecord);
