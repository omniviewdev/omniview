import { Button, CodeEditor, ConfirmDialog, DiffEditor, EditorWorkspace, Icon, IconButton, Popover, Status, Text, tip, type EditorView, type MenuItem, type StatusRole } from '@omniviewdev/kit';
import { useFieldOwnershipLens } from '@omniviewdev/manifest-field-ownership';
import { useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type FocusEvent, type MouseEvent } from 'react';

import type { ApplyIntent, ShellCommand } from './bridge';
import styles from './Editor.module.css';
import { PolicySheet, ReviewSheet } from './Sheets';
import { readEditorMetadata } from './sourceMetadata';
import { hasFreshSource, type EditorStore } from './state';

const views = [{ value: 'source', label: 'YAML' }, { value: 'review', label: 'Diff' }] as const;

type Feedback = { readonly role: StatusRole; readonly text: string };
const feedback: Readonly<Record<string, Feedback>> = {
  EXPIRED: { role: 'attention', text: 'The preview expired. Review your draft again before applying.' },
  applied: { role: 'progress', text: 'Changes applied. Reading the saved resource.' },
  POLICY_SAVED: { role: 'healthy', text: 'Apply preference saved.' },
  REVIEW_CANCELLED: { role: 'info', text: 'Review canceled. Your draft is kept.' },
  SAVED: { role: 'healthy', text: 'Changes applied.' },
  INVALID_INPUT: { role: 'error', text: 'The draft must contain one valid YAML manifest for this resource.' },
  INVALID_REQUEST: { role: 'error', text: 'The cluster rejected this draft. Check the manifest identity and editable fields.' },
  RESOURCE_LIMIT: { role: 'error', text: 'This change exceeds the complete review limit. Split it into smaller changes.' },
  FORBIDDEN: { role: 'error', text: 'The cluster did not authorize this change.' },
  UNAUTHORIZED: { role: 'error', text: 'Sign in before applying these changes.' },
  UNSUPPORTED: { role: 'error', text: 'Apply is not supported for this resource.' },
  OUTCOME_UNKNOWN: { role: 'attention', text: 'Apply outcome unknown. Read the latest source before trying again.' },
  STALE: { role: 'attention', text: 'The saved source could not be verified. Your draft is kept.' },
  CONFLICT: { role: 'attention', text: 'The saved resource changed. Your draft is kept.' },
  RESET_REQUIRED: { role: 'attention', text: 'Read the latest saved resource before trying again.' },
  APPLY_CONFLICT: { role: 'attention', text: 'The cluster reported a field conflict. Your draft is kept.' },
  POLICY_CHANGED: { role: 'attention', text: 'Apply preferences changed. Review the current setting before trying again.' },
  POLICY_FAILED: { role: 'error', text: 'Could not save this Apply preference.' },
  POLICY_UNAVAILABLE: { role: 'attention', text: 'The Keychain preference is unavailable. Changes require review.' },
  UNCHANGED: { role: 'info', text: 'No resource fields changed.' },
  REBASED: { role: 'info', text: 'Draft rebased onto the latest saved source. Review the new changes before applying.' },
  REBASE_INVALID: { role: 'error', text: 'The draft could not be rebased. Check the YAML or reset from saved source.' },
};
const problem: Feedback = { role: 'error', text: 'Could not finish this request. Your draft is kept.' };

export function Editor({ store }: { readonly store: EditorStore }) {
  const state = useSyncExternalStore(store.subscribe, store.read);
  const { document, lease, selected, schema, focus, preview, operation, pending, result, stale, conflictField } = state;
  const [view, setView] = useState<EditorView>('source');
  const [modal, setModal] = useState<{ kind: 'policy' | 'reset'; lease: string }>();
  const focused = useRef<HTMLElement | null>(null);
  const focusedOn = useRef(0);
  const composing = useRef(false);
  const modalKind = modal?.lease === lease ? modal?.kind : undefined;
  const baseline = document?.baseline;
  const identity = useMemo(() => baseline === undefined ? undefined : readEditorMetadata(baseline), [baseline]);
  const ownership = useFieldOwnershipLens({
    active: view === 'source',
    baseline: identity?.ownership,
    documentKey: String(document?.version),
    value: document?.draft ?? '',
    foldText: identity?.ownership === undefined ? undefined : baseline,
  });

  useLayoutEffect(() => {
    if (lease === '' || focusedOn.current === focus) {
      return;
    }

    focusedOn.current = focus;
    const previous = focused.current;
    if (previous?.isConnected && previous.getClientRects().length > 0) {
      previous.focus({ preventScroll: true });
    } else if (window.document.activeElement instanceof HTMLElement) {
      window.document.activeElement.blur();
    }
  }, [focus, lease]);

  useLayoutEffect(() => {
    const keydown = (event: KeyboardEvent) => {
      if (!event.isTrusted || event.isComposing || event.altKey || event.defaultPrevented || store.read().lease === '') {
        return;
      }

      let command: ShellCommand;
      if (event.metaKey && !event.ctrlKey && !event.shiftKey && event.key.toLowerCase() === 'k') {
        command = 'palette';
      } else if (event.ctrlKey && !event.metaKey && event.key === 'Tab') {
        command = event.shiftKey ? 'previousTab' : 'nextTab';
      } else {
        return;
      }

      event.preventDefault();
      event.stopImmediatePropagation();
      if (!event.repeat) {
        store.command(command);
      }
    };

    window.addEventListener('keydown', keydown, true);
    return () => {
      window.removeEventListener('keydown', keydown, true); 
    };
  }, [store]);

  const dirty = document !== undefined && document.draft !== baseline;
  const busy = operation !== undefined;
  const canRebase = stale && dirty && hasFreshSource(state);
  const editable = document?.session.editable === true;
  const moreActions = useMemo<readonly MenuItem[] | undefined>(() => {
    if (!editable) {
      return undefined;
    }

    const items: MenuItem[] = [{
      kind: 'action', id: 'reset', label: 'Reset from saved source…', icon: 'rotate-cw',
      disabled: busy ? 'Wait for the active request.' : !dirty ? 'There are no draft changes to reset.' : undefined,
      onSelect: () => {
        setModal({ kind: 'reset', lease });
      },
    }];
    if (selected) {
      items.push({
        kind: 'action', id: 'apply-preferences', label: 'Apply preferences', icon: 'settings',
        disabled: busy ? 'Wait for the active request.' : stale ? 'Read the latest saved resource first.' : undefined,
        onSelect: () => {
          setModal({ kind: 'policy', lease });
        },
      });
    }

    return [{ kind: 'group', id: 'manifest', label: 'Manifest', items }];
  }, [busy, dirty, editable, lease, selected, stale]);

  if (document === undefined) {
    return <div className={styles.loading} role="status"><Text>Loading manifest editor</Text></div>;
  }

  const { session, draft, version } = document;
  const { target } = session;
  const kind = identity?.kind ?? 'Resource';
  const qualifier = target.scope.map(entry => entry.value).join('/');
  const qualifiedName = qualifier.length === 0 ? target.name : `${qualifier}/${target.name}`;
  const subject = `${kind} ${qualifiedName} · ${target.connection}`;
  const apiVersion = target.apiVersion ?? identity?.apiVersion;
  const gvr = apiVersion === undefined ? target.type : `${apiVersion} · ${target.type.split('/').at(-1)}`;
  const sourceUri = `file:///omniview/private-manifest/${version}/source.yaml`;
  const latest = session.text !== baseline;
  const readOnly = !session.editable || lease === '' || busy || preview !== undefined;
  const blocked = !session.editable ? 'This manifest is read-only.' : stale ? 'Read the latest saved resource before applying again.' :
    !dirty ? 'There are no draft changes.' : lease === '' || preview !== undefined ? 'The editor is not active.' : undefined;
  const status: Feedback | undefined = operation === 'apply' ? { role: 'progress', text: pending?.mayWrite === true ? 'Checking and applying changes.' : 'Checking the draft on the cluster.' } :
    operation === 'confirm' ? { role: 'progress', text: 'Applying changes.' } :
      result === 'REBASE_CONFLICT'
        ? { role: 'attention', text: `Both versions changed ${conflictField}. Keep the latest value there or reset from saved source.` } :
        result !== undefined ? feedback[result] ?? problem : stale ? feedback.STALE : undefined;
  const sourceStatus = !session.editable ? 'Read-only' : dirty ? 'Local draft' : undefined;
  const canSelect = session.editable && !selected;

  function rememberInput(event: FocusEvent<HTMLElement>) {
    const { target } = event;
    if (target instanceof HTMLTextAreaElement || target instanceof HTMLInputElement || (target instanceof HTMLElement && target.isContentEditable)) {
      focused.current = target;
    }
  }

  function apply(event: MouseEvent<HTMLButtonElement>, intent: ApplyIntent | { readonly previewId: string }) {
    if (!event.nativeEvent.isTrusted || composing.current) {
      return;
    }

    event.currentTarget.focus();
    store.apply(intent);
  }

  return <>
    <section className={styles.surface} aria-label={`${kind} manifest editor`} onCompositionStart={() => {
      composing.current = true;
    }} onCompositionEnd={() => {
      composing.current = false;
    }}>
      <EditorWorkspace view={view} views={views} onViewChange={setView}
        leading={session.editable && selected ? <div className={styles.consent}>
          <Button size="compact" icon={session.requireReview ? 'split' : 'check'} variant="primary"
            disabledReason={blocked} busy={busy && operation !== 'policy'} onClick={event => {
              apply(event, { action: session.requireReview ? 'review' : 'direct', policyStamp: session.policyStamp });
            }}>
            {session.requireReview ? 'Review…' : 'Apply'}
          </Button>
        </div> : undefined}
        identity={<div className={styles.context}>
          <div className={styles.target}>
            <Popover
              label={session.editable ? 'Apply target' : 'Resource identity'}
              description={sourceStatus === undefined ? `${subject} · ${gvr}` : `${subject} · ${gvr} · ${sourceStatus}`}
              face={
                <span className={styles.targetFace}>
                  <span className={styles.targetLabel}>Target</span>
                  <span className={styles.targetName}><bdi>
                    {qualifier !== '' && <span className={styles.targetQualifier}>{qualifier}/</span>}{target.name}
                  </bdi></span>
                  <span className={styles.targetSeparator}>·</span>
                  <span className={styles.targetConnection}><bdi>{target.connection}</bdi></span>
                  <Icon name="chevron-down" size={12} />
                </span>
              }>
              <dl className={styles.targetDetails}>
                <dt>Resource</dt><dd><Text selectable>{kind} {qualifiedName}</Text></dd>
                <dt>Connection</dt><dd><Text selectable>{target.connection}</Text></dd>
                <dt>API resource</dt><dd><Text selectable>{gvr}</Text></dd>
              </dl>
            </Popover>
          </div>
          <span role="status" className={styles.announcement}>{status?.text ?? sourceStatus}</span>
          {status !== undefined ? <div className={styles.feedback}>
            <Popover label="Editor status" description={status.text} face={
              status.role === 'healthy' ? <Icon name="status-success" /> :
                <span className={styles.feedbackFace}><Status role={status.role}>{status.text}</Status></span>
            }>
              <Text as="p" selectable>{status.text}</Text>
            </Popover>
          </div> : sourceStatus !== undefined && <span className={styles.sourceStatus} data-draft={session.editable ? '' : undefined} {...tip(sourceStatus)}>
            <span>{sourceStatus}</span>
          </span>}
        </div>}
        actions={<>
          {view === 'review' && canRebase && <IconButton icon="rotate-cw" label="Rebase draft" variant="ghost"
            {...tip('Rebase draft')} disabledReason={busy || !selected ? 'Wait for the active editor.' : undefined} onClick={event => {
              if (event.nativeEvent.isTrusted) {
                store.rebase();
              }
            }} />}
          {ownership.picker}
          {/* Selection stays in the tools group, away from the leading consent hit target. */}
          {canSelect && <Button size="compact" disabledReason={busy || lease === '' ? 'Wait for the active request.' : undefined}
            onClick={event => {
              if (event.nativeEvent.isTrusted) {
                store.selectResource();
              }
            }}>Use this resource</Button>}
        </>}
        moreActions={moreActions}>
        <div className={styles.pane} hidden={view !== 'source'} onFocusCapture={rememberInput}>
          <CodeEditor uri={sourceUri} language="yaml" value={draft} schema={schema} onChange={store.edit}
            accessibleLabel={`${kind} YAML · ${target.name}`} autoFocus diagnostics readOnly={readOnly} presentation={ownership.presentation} />
        </div>
        {view !== 'review' ? null : <div className={styles.pane} onFocusCapture={rememberInput}>
          <DiffEditor uri={latest || stale ? `${sourceUri}/compare` : sourceUri} language="yaml"
            original={session.text} modified={draft} accessibleLabel={latest ? 'Latest saved YAML compared with local draft' : 'Local YAML changes'}
            schema={schema} onChange={latest || stale || readOnly ? undefined : store.edit} />
        </div>}
      </EditorWorkspace>
    </section>
    {preview === undefined ? null : <ReviewSheet key={preview.previewId} subject={`${subject} · ${gvr}`} preview={preview}
      applying={operation === 'confirm'} cancel={store.cancelReview} apply={event => {
        apply(event, { previewId: preview.previewId });
      }} />}
    {selected && modalKind === 'policy' && preview === undefined ? <PolicySheet policy={session} gvr={gvr} connection={target.connection}
      busy={operation === 'policy'} feedback={result?.startsWith('POLICY_') === true ? status : undefined}
      close={() => {
        setModal(undefined);
      }} save={store.setPolicy} /> : null}
    {modalKind !== 'reset' ? null : <ConfirmDialog title="Reset editor" icon="rotate-cw" tone="danger"
      subject={{ name: qualifiedName, kind }} message="Replace the local draft with the saved source." confirmLabel="Reset"
      onCancel={() => {
        setModal(undefined);
      }} onConfirm={() => {
        store.reset();
        setView('source');
        setModal(undefined);
      }} />}
  </>;
}
