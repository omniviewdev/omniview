import { Button, CodeEditor, ConfirmDialog, DiffEditor, EditorWorkspace, IconButton, Status, Text, tip, type EditorView, type StatusRole } from '@omniviewdev/kit';
import { useFieldOwnershipLens } from '@omniviewdev/manifest-field-ownership';
import { useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type MouseEvent } from 'react';
import { parseDocument } from 'yaml';

import { jsonToValue } from '../../packages/omniviewdev-runtime/src/resource/v2/value';

import type { ShellCommand } from './bridge';
import styles from './Editor.module.css';
import { PolicySheet, ReviewSheet } from './Sheets';
import type { EditorStore } from './state';

const views = [{ value: 'source', label: 'YAML' }, { value: 'review', label: 'Review changes' }] as const;

type Feedback = { readonly role: StatusRole; readonly text: string };
const feedback: Readonly<Record<string, Feedback>> = {
  EXPIRED: { role: 'attention', text: 'The preview expired. Review your draft again before applying.' },
  applied: { role: 'healthy', text: 'Changes applied. Reading the saved resource.' },
  POLICY_SAVED: { role: 'healthy', text: 'Apply preference saved.' },
  REVIEW_CANCELLED: { role: 'info', text: 'Review canceled. Your draft is kept.' },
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
  POLICY_CHANGED: { role: 'attention', text: 'Apply preferences changed. Review the current setting before trying again.' },
  POLICY_FAILED: { role: 'error', text: 'Could not save this Apply preference.' },
  POLICY_UNAVAILABLE: { role: 'attention', text: 'The Keychain preference is unavailable. Changes require review.' },
  UNCHANGED: { role: 'info', text: 'No resource fields changed.' },
};
const problem: Feedback = { role: 'error', text: 'Could not finish this request. Your draft is kept.' };

export function Editor({ store }: { readonly store: EditorStore }) {
  const state = useSyncExternalStore(store.subscribe, store.read);
  const { document, lease, schema, focus, preview, operation, result, stale } = state;
  const [view, setView] = useState<EditorView>('source');
  const [modal, setModal] = useState<{ kind: 'policy' | 'reset'; lease: string }>();
  const focused = useRef<HTMLElement | null>(null);
  const focusedOn = useRef(0);
  const composing = useRef(false);
  const modalKind = modal?.lease === lease ? modal?.kind : undefined;
  const baseline = document?.baseline;
  const identity = useMemo(() => {
    if (baseline === undefined) {
      return undefined;
    }

    const source = parseDocument(baseline, { prettyErrors: false, intAsBigInt: true });
    const fields = source.getIn(['metadata', 'managedFields']);
    return { kind: source.get('kind'), version: source.get('apiVersion'),
      ownership: fields === undefined ? undefined : jsonToValue(source.toJS({ maxAliasCount: 0 })) };
  }, [baseline]);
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
  const kind = typeof identity?.kind === 'string' ? identity.kind : 'Resource';
  const qualifier = target.scope?.map(entry => entry.value).join('/') ?? '';
  const qualifiedName = qualifier.length === 0 ? target.name : `${qualifier}/${target.name}`;
  const subject = `${kind} ${qualifiedName} · ${target.connection}`;
  const gvr = typeof identity?.version === 'string' ? `${identity.version} · ${target.type.split('/').at(-1)}` : target.type;
  const sourceUri = `file:///omniview/private-manifest/${version}/source.yaml`;
  const dirty = draft !== baseline;
  const latest = session.text !== baseline;
  const busy = operation !== undefined;
  const readOnly = !session.editable || lease === '' || busy || preview !== undefined;
  const blocked = !session.editable ? 'This manifest is read-only.' : stale ? 'Read the latest saved resource before applying again.' :
    !dirty ? 'There are no draft changes.' : lease === '' || preview !== undefined ? 'The editor is not active.' : undefined;
  const status: Feedback = operation === 'apply' ? { role: 'progress', text: 'Checking the draft on the cluster.' } :
    operation === 'confirm' ? { role: 'progress', text: 'Applying changes.' } :
      result !== undefined ? feedback[result] ?? problem : stale ? feedback.STALE :
        dirty ? { role: 'attention', text: 'Local draft' } : session.editable ? { role: 'info', text: 'Saved source' } :
          { role: 'info', text: 'Read-only source' };

  function apply(event: MouseEvent<HTMLButtonElement>) {
    if (!event.nativeEvent.isTrusted || composing.current) {
      return;
    }

    event.currentTarget.focus();
    store.apply();
  }

  return <>
    <section className={styles.surface} aria-label={`${kind} manifest editor`} onFocusCapture={event => {
      if (event.target instanceof HTMLElement) {
        focused.current = event.target;
      }
    }} onCompositionStart={() => {
      composing.current = true;
    }} onCompositionEnd={() => {
      composing.current = false;
    }}>
      <EditorWorkspace view={view} views={views} onViewChange={setView}
        actions={<>{ownership.picker}<IconButton label="Reset from saved source…" icon="rotate-cw" variant="ghost"
          disabledReason={dirty && !busy ? undefined : 'There are no draft changes to reset.'}
          {...tip('Reset from saved source…')} onClick={event => {
            event.currentTarget.focus();
            setModal({ kind: 'reset', lease });
          }} /></>}>
        <div className={styles.pane} hidden={view !== 'source'}>
          <CodeEditor uri={sourceUri} language="yaml" value={draft} schema={schema} onChange={store.edit}
            accessibleLabel={`${kind} YAML · ${target.name}`} autoFocus diagnostics readOnly={readOnly} presentation={ownership.presentation} />
        </div>
        {view !== 'review' ? null : <div className={styles.pane}>
          <DiffEditor uri={latest || stale ? `${sourceUri}/compare` : sourceUri} language="yaml"
            original={session.text} modified={draft} accessibleLabel={latest ? 'Latest saved YAML compared with local draft' : 'Local YAML changes'}
            schema={schema} onChange={latest || stale || readOnly ? undefined : store.edit} />
        </div>}
      </EditorWorkspace>
      <footer className={styles.footer} aria-label="Manifest editor actions">
        <div className={styles.feedback} role="status"><Status role={status.role}>{status.text}</Status></div>
        {session.editable ? <div className={styles.actions}>
          <IconButton label="Apply preferences" icon="settings" variant="ghost" {...tip('Apply preferences')}
            disabledReason={busy ? 'Wait for the active request.' : undefined} onClick={event => {
              event.currentTarget.focus();
              setModal({ kind: 'policy', lease });
            }} />
          <Button icon={session.requireReview ? 'split' : 'check'} variant="primary"
            disabledReason={blocked} busy={busy && operation !== 'policy'} onClick={apply}>
            {session.requireReview ? 'Review changes…' : 'Apply'}
          </Button>
        </div> : null}
      </footer>
    </section>
    {preview === undefined ? null : <ReviewSheet key={preview.previewId} subject={subject} preview={preview}
      applying={operation === 'confirm'} cancel={store.cancelReview} apply={apply} />}
    {modalKind === 'policy' && preview === undefined ? <PolicySheet policy={session} gvr={gvr} connection={target.connection}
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
