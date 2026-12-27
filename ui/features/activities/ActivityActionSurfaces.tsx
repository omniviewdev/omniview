import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Dialog, Spinner } from '@omniviewdev/base-ui';
import type { CancellablePromise } from '@wailsio/runtime';
import {
  ActivitySurfaces,
  parseAppError,
  useActivityActions,
  withConnectionReady,
  type ActionDescriptor,
  type ActionRequest,
  type ActivityAction,
  type ActivityRecord,
  type ResourceActionProposal,
  type ResourceNavigationIntent,
} from '@omniviewdev/runtime';
import { ResourceClient } from '@omniviewdev/runtime/api';
import useRightDrawer from '@/hooks/useRightDrawer';
import { ActionParameterFields } from './ActionParameterFields';
import {
  actionParameterValue,
  createActionParameterDraft,
  type ActionParameterDraft,
} from './actionParameters';
import styles from './ActivityActionSurfaces.module.css';

type Review = {
  pluginID: string;
  request: ResourceActionProposal;
  descriptor: ActionDescriptor;
  record: ActivityRecord;
  draft: ActionParameterDraft;
};

type Props = {
  onNavigateResource?: (target: ResourceNavigationIntent) => Promise<void>;
};

function targetName(request: ResourceActionProposal): string {
  return request.typeTarget?.type ?? request.reference?.address.id ?? '';
}

async function discoverAction(pluginID: string, request: ResourceActionProposal): Promise<ActionDescriptor> {
  const instance = request.reference?.address;
  const hasTypeTarget = request.typeTarget !== undefined;
  const type = request.typeTarget?.type ?? instance?.type;
  if (
    type === undefined ||
    type === '' ||
    targetName(request) === '' ||
    // The native type request can also carry a zero-valued reference.
    (hasTypeTarget && instance !== undefined && (instance.type !== '' || instance.id !== ''))
  ) {
    throw new Error('The action has no single canonical resource target.');
  }

  const descriptor = await withConnectionReady(pluginID, request.route.connection, async () =>
    ResourceClient.GetAction(pluginID, request.route, type, request.action),
  );
  if (descriptor.hidden === true || descriptor.presentation?.agentOnly === true || descriptor.effect === 'open-ui') {
    throw new Error(
      'This action is no longer advertised. Open the resource to review its available actions.',
    );
  }

  if (descriptor.scope !== (hasTypeTarget ? 'type' : 'instance')) {
    throw new Error(
      'The advertised action target has changed. Open the resource to review its available actions.',
    );
  }

  return descriptor;
}

// Cancellation and release are best effort. A cleanup failure must not replace the read outcome or notify an unmounted surface.
const ignoreReadCleanupFailure = () => undefined;

async function awaitReadCall<T>(call: CancellablePromise<T>, signal: AbortSignal): Promise<T> {
  const abort = () => {
    void call.cancel(signal.reason).catch(ignoreReadCleanupFailure);
  };

  signal.addEventListener('abort', abort, { once: true });
  try {
    return await call;
  } finally {
    signal.removeEventListener('abort', abort);
  }
}

async function observeReadStream(handle: string, signal: AbortSignal): Promise<void> {
  let unsubscribe: (() => void) | undefined;
  let abort: (() => void) | undefined;
  let attachment: CancellablePromise<ResourceClient.ActionSnapshot> | undefined;
  try {
    await new Promise<void>((resolve, reject) => {
      const receive = ({ terminal, event }: ResourceClient.ActionSnapshot) => {
        if (!terminal) {
          return;
        }

        if (event.type === 'complete') {
          resolve();
        } else if (event.error) {
          reject(Object.assign(new Error(event.error.detail), event.error));
        } else if (event.type === 'cancelled') {
          reject(Object.assign(new Error('The action was cancelled.'), { name: 'AbortError' }));
        } else {
          reject(new Error('The action did not complete.'));
        }
      };

      // Subscribe before attach so a terminal event delivered before the attach response is not lost.
      unsubscribe = ResourceClient.ListenStreamAction(handle, receive);
      abort = () => {
        reject(new Error('The action was cancelled.'));
      };

      signal.addEventListener('abort', abort, { once: true });
      attachment = ResourceClient.AttachStreamAction(handle);
      void attachment.then(receive, reject);
    });
  } finally {
    if (abort) {
      signal.removeEventListener('abort', abort);
    }

    unsubscribe?.();
    if (signal.aborted && attachment) {
      void attachment.cancel(signal.reason).catch(ignoreReadCleanupFailure);
    }
  }
}

async function runReadAction(
  pluginID: string, request: ActionRequest, streaming: boolean, signal: AbortSignal,
): Promise<void> {
  signal.throwIfAborted();
  if (streaming) {
    // Opening can wait for native consent. Cancel that wait when the review closes.
    const handle = await awaitReadCall(ResourceClient.StreamAction(pluginID, request), signal);
    try {
      signal.throwIfAborted();
      await observeReadStream(handle, signal);
    } finally {
      // Release a handle even if it arrived as the review closed, or is already terminal.
      void ResourceClient.CancelStreamAction(handle).catch(ignoreReadCleanupFailure);
    }

    return;
  }

  await awaitReadCall(ResourceClient.Action(pluginID, request), signal);
}

/** Host actions compose resource review/navigation into provider-neutral activity UI. */
export function ActivityActionSurfaces({ onNavigateResource }: Props) {
  const { startResourceAction } = useActivityActions();
  const [review, setReview] = useState<Review | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [requiresReview, setRequiresReview] = useState(false);
  const reviewing = useRef(false);
  const submitting = useRef(false);
  const mounted = useRef(true);
  const reading = useRef<AbortController | null>(null);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      reading.current?.abort();
    };
  }, []);

  const close = useCallback(() => {
    if (submitting.current) {
      const read = reading.current;
      if (!read) {
        return;
      }

      reading.current = null;
      submitting.current = false;
      read.abort();
      setBusy(false);
    }

    setReview(null);
    setError('');
    setRequiresReview(false);
    reviewing.current = false;
  }, []);

  const handleAction = useCallback(
    async (action: ActivityAction, record: ActivityRecord) => {
      if (action.kind === 'navigate-resource') {
        if (!onNavigateResource) {
          throw new Error('Resource navigation is unavailable in this window.');
        }

        await onNavigateResource(action.target);
        return;
      }

      if (action.kind !== 'resource-action') {
        throw new Error('This action must be handled by the activity controller.');
      }

      if (reviewing.current) {
        throw new Error('Finish reviewing the current action first.');
      }

      reviewing.current = true;
      try {
        const { pluginID, request } = action.intent;
        const descriptor = await discoverAction(pluginID, request);
        const draft = createActionParameterDraft(descriptor.paramsSchema, request.input);
        if (!mounted.current) {
          reviewing.current = false;
          return;
        }

        setError('');
        setRequiresReview(false);
        setReview({ pluginID, request, descriptor, record, draft });
      } catch (cause) {
        reviewing.current = false;
        throw cause;
      }
    },
    [onNavigateResource],
  );

  const submit = async (event: React.SyntheticEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!review || submitting.current || requiresReview) {
      return;
    }

    setError('');
    let input: ResourceActionProposal['input'];
    try {
      input = actionParameterValue(review.descriptor.paramsSchema, review.draft);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Review the action parameters.');
      return;
    }

    submitting.current = true;
    setBusy(true);
    const read = review.descriptor.effect === 'read' ? new AbortController() : null;
    reading.current = read;
    const request: ActionRequest = { ...review.request, input, expectedDescriptor: review.descriptor };
    try {
      if (read) {
        await withConnectionReady(
          review.pluginID,
          request.route.connection,
          async () => runReadAction(review.pluginID, request, review.descriptor.streaming, read.signal),
          { pinGeneration: true },
        );
      } else {
        await withConnectionReady(review.pluginID, request.route.connection, async () =>
          startResourceAction({
            pluginID: review.pluginID,
            request,
            presentation: {
              title: review.descriptor.label,
              actions: review.record.presentation.actions?.filter(
                (action) => action.kind === 'navigate-resource',
              ),
            },
          }),
        );
      }

      submitting.current = false;
      if (mounted.current && !read?.signal.aborted) {
        close();
      }
    } catch (cause) {
      if (mounted.current && !read?.signal.aborted) {
        const failure = parseAppError(cause);
        setError(failure.detail || failure.title || 'The action could not be started.');
        if (failure.code === 'RESET_REQUIRED' || failure.recovery === 'refreshContract') {
          setRequiresReview(true);
          setReview((current) =>
            current ? { ...current, request: { ...current.request, input } } : current,
          );
        }
      }
    } finally {
      if (!read?.signal.aborted) {
        reading.current = null;
        submitting.current = false;
        if (mounted.current) {
          setBusy(false);
        }
      }
    }
  };

  const refreshReview = async () => {
    if (!review || submitting.current) {
      return;
    }

    submitting.current = true;
    setBusy(true);
    try {
      const descriptor = await discoverAction(review.pluginID, review.request);
      const draft = createActionParameterDraft(descriptor.paramsSchema, review.request.input);
      if (mounted.current) {
        setReview({ ...review, descriptor, draft });
        setRequiresReview(false);
        setError('');
      }
    } catch (cause) {
      if (mounted.current) {
        const failure = parseAppError(cause);
        setError(failure.detail || failure.title);
      }
    } finally {
      submitting.current = false;
      if (mounted.current) {
        setBusy(false);
      }
    }
  };

  const canHandleAction = useCallback(
    (action: ActivityAction) =>
      action.kind === 'resource-action' ||
      (action.kind === 'navigate-resource' && onNavigateResource !== undefined),
    [onNavigateResource],
  );

  const confirmation = review?.descriptor.confirmation;
  const destructive = review?.descriptor.effect === 'destructive';
  const needsConsent = destructive || confirmation !== undefined;
  return (
    <>
      <ActivitySurfaces onAction={handleAction} canHandleAction={canHandleAction} />
      {review && (
        <Dialog open size="sm" onClose={close}>
          <Dialog.Title>{review.descriptor.label}</Dialog.Title>
          <Dialog.Body>
            <p className={styles.Context}>
              {review.pluginID} · {review.request.route.connection} ·{' '}
              {targetName(review.request)}
            </p>
            <form
              id="activity-action-review"
              onSubmit={(event) => {
                void submit(event);
              }}
            >
              <ActionParameterFields
                schema={review.descriptor.paramsSchema}
                draft={review.draft}
                disabled={busy || requiresReview}
                onChange={(draft) => {
                  setReview((current) => (current ? { ...current, draft } : current)); 
                }
                }
              />
            </form>
            {review.descriptor.description && (
              <details className={styles.Help}>
                <summary>Action details</summary>
                <p>{review.descriptor.description}</p>
              </details>
            )}
            {confirmation?.message && (
              <p className={destructive ? styles.Warning : undefined} role={destructive ? 'alert' : undefined}>
                {confirmation.message.replaceAll('{name}', () => targetName(review.request))}
              </p>
            )}
            {error && (
              <p className={styles.Error} role="alert">
                {error}
              </p>
            )}
          </Dialog.Body>
          <Dialog.Footer>
            <Button
              color="neutral"
              variant="ghost"
              disabled={busy && (requiresReview || review.descriptor.effect !== 'read')}
              onClick={close}
            >
              Cancel
            </Button>
            {requiresReview && (
              <Button
                disabled={busy}
                onClick={() => {
                  void refreshReview();
                }}
              >
                Review updated action
              </Button>
            )}
            <Button
              type="submit"
              form="activity-action-review"
              color={destructive ? 'danger' : 'brand'}
              disabled={busy || requiresReview}
              startDecorator={busy ? <Spinner size="xs" /> : undefined}
            >
              {needsConsent ? 'Continue to confirmation' : review.descriptor.label}
            </Button>
          </Dialog.Footer>
        </Dialog>
      )}
    </>
  );
}

export function WorkspaceActivitySurfaces() {
  const { showResourceSidebar } = useRightDrawer();
  return <ActivityActionSurfaces onNavigateResource={showResourceSidebar} />;
}
