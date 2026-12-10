import { Button, CodeEditor, ConfirmDialog, DiffEditor, EditorWorkspace, IconButton, Status, Text, tip, type EditorView, type StatusRole } from '@omniviewdev/kit';
import { useFieldOwnershipLens } from '@omniviewdev/manifest-field-ownership';
import { useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type FocusEvent, type MouseEvent } from 'react';

import type { ApplyIntent, ShellCommand } from './bridge';
import styles from './Editor.module.css';
import { PolicySheet, ReviewSheet } from './Sheets';
import { readEditorMetadata } from './sourceMetadata';
import { hasFreshSource, type EditorStore } from './state';

const views = [{ value: 'source', label: 'YAML' }, { value: 'review', label: 'Review changes' }] as const;

type Feedback = { readonly role: StatusRole; readonly text: string };
const feedback: Readonly<Record<string, Feedback>> = {
  EXPIRED: { role: 'attention', text: 'The preview expired. Review your draft again before applying.' },
  applied: { role: 'healthy', text: 'Changes applied. Reading the saved resource.' },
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
  const dirty = draft !== baseline;
  const latest = session.text !== baseline;
  const busy = operation !== undefined;
  const readOnly = !session.editable || lease === '' || busy || preview !== undefined;
  const canRebase = stale && dirty && hasFreshSource(state);
  const blocked = !session.editable ? 'This manifest is read-only.' : stale ? 'Read the latest saved resource before applying again.' :
    !dirty ? 'There are no draft changes.' : lease === '' || preview !== undefined ? 'The editor is not active.' : undefined;
  const status: Feedback = operation === 'apply' ? { role: 'progress', text: pending?.mayWrite === true ? 'Checking and applying changes.' : 'Checking the draft on the cluster.' } :
    operation === 'confirm' ? { role: 'progress', text: 'Applying changes.' } :
      result === 'REBASE_CONFLICT'
        ? { role: 'attention', text: `Both versions changed ${conflictField}. Keep the latest value there or reset from saved source.` } :
        result !== undefined ? feedback[result] ?? problem : stale ? feedback.STALE :
          dirty ? { role: 'attention', text: 'Local draft' } : session.editable ? { role: 'info', text: 'Saved source' } :
            { role: 'info', text: 'Read-only source' };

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
      <div className={styles.commandRow} aria-label="Manifest editor actions">
        {!session.editable ? null : <div className={styles.leading}>
          {selected ? <>
            <Button icon={session.requireReview ? 'split' : 'check'} variant="primary"
              disabledReason={blocked} busy={busy && operation !== 'policy'} onClick={event => {
                apply(event, { action: session.requireReview ? 'review' : 'direct', policyStamp: session.policyStamp });
              }}>
              {session.requireReview ? 'Review changes…' : 'Apply'}
            </Button>
            <IconButton label="Apply preferences" icon="settings" variant="ghost" {...tip('Apply preferences')}
              disabledReason={busy ? 'Wait for the active request.' : stale ? 'Read the latest saved resource first.' : undefined} onClick={event => {
                event.currentTarget.focus();
                setModal({ kind: 'policy', lease });
              }} />
          </> : <div className={styles.selection}><Button icon="check" disabledReason={busy || lease === '' ? 'Wait for the active request.' : undefined}
            onClick={event => {
              if (event.nativeEvent.isTrusted) {
                store.selectResource();
              }
            }}>Use this resource</Button></div>}
        </div>}
        <div className={styles.target}>
          <div role="group" aria-label="Apply target">
            <Text variant="title" selectable>{kind} {qualifiedName}</Text>
            <Text variant="caption" tone="muted" selectable>{target.connection} · {gvr}</Text>
          </div>
          <div role="status"><Status role={status.role}>{status.text}</Status></div>
        </div>
      </div>
      <EditorWorkspace view={view} views={views} onViewChange={setView}
        actions={<>{view === 'review' && canRebase ? <Button icon="rotate-cw" disabledReason={busy || !selected ? 'Wait for the active editor.' : undefined}
          onClick={event => {
            if (event.nativeEvent.isTrusted) {
              store.rebase();
            }
          }}>Rebase draft</Button> : null}{ownership.picker}<IconButton label="Reset from saved source…" icon="rotate-cw" variant="ghost"
          disabledReason={dirty && !busy ? undefined : 'There are no draft changes to reset.'}
          {...tip('Reset from saved source…')} onClick={event => {
            event.currentTarget.focus();
            setModal({ kind: 'reset', lease });
          }} /></>}>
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
