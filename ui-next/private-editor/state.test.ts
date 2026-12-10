import { describe, expect, it } from 'vitest';

import { editorBridge, type EditorBridge, type EditorEvent, type EditorSession, type ReviewPreview } from './bridge';
import { createEditorStore } from './state';

const baseline = 'kind: Test\ncount: 1\n';
const edited = 'kind: Test\ncount: 2\n';
const session: EditorSession = { event: 'session', snapshotId: 'opening', schemaKey: 'catalog-1', text: baseline, editable: true,
  target: { provider: 'test', connection: 'local', type: 'tests', name: 'object', scope: [] },
  requireReview: true, directByDefault: false, policyAvailable: true, rule: 'inherit', policyStamp: 'review-v1' };
const review = { action: 'review', policyStamp: session.policyStamp } as const;
const direct = { action: 'direct', policyStamp: 'direct-v2' } as const;
const preview: ReviewPreview = { event: 'preview', lease: 'first', requestId: 1, previewId: 'review',
  beforeText: baseline, effectiveText: edited,
  changes: [{ path: 'count', before: '1', after: '2' }], differences: [], retained: [] };

function fixture() {
  const handlers = new Set<(event: EditorEvent) => void>();
  const messages: Array<Parameters<EditorBridge['send']>[0]> = [];
  const store = createEditorStore({ send(message) {
    messages.push(message);
    return true;
  }, listen(handler) {
    handlers.add(handler);
    return () => {
      handlers.delete(handler);
    };
  } });
  const show = (event: EditorEvent) => {
    for (const handler of handlers) {
      handler(event);
    }
  };

  store.connect();
  show(session);
  show({ event: 'visibility', lease: 'first', selected: true });
  store.edit(edited);
  return { store, show, messages };
}

describe('private manifest draft', () => {
  it('confirms the exact reviewed text once, not buffered edits or duplicate activations', () => {
    const { store, show, messages } = fixture();
    store.apply(review);
    store.apply(review);
    show(preview);
    store.edit('kind: Test\ncount: 99\n');
    store.apply({ previewId: 'other' });
    store.apply({ previewId: preview.previewId });
    store.apply({ previewId: preview.previewId });
    expect(messages.filter(({ op }) => op === 'apply' || op === 'confirm')).toEqual([
      { op: 'apply', lease: 'first', requestId: 1, draft: edited, ...review },
      { op: 'confirm', lease: 'first', requestId: 2, previewId: 'review', draft: edited },
    ]);
  });

  it('rejects old previews and keeps the same draft and model when the tab returns', () => {
    const { store, show, messages } = fixture();
    const opening = store.read().document;
    store.apply(review);
    show({ event: 'visibility', lease: '', selected: false });
    show(preview);
    store.apply(review);
    show({ event: 'visibility', lease: 'again', selected: true });
    show(preview);
    expect(store.read().document).toBe(opening);
    store.apply(review);
    expect(messages.filter(({ op }) => op === 'apply' || op === 'confirm')).toEqual([
      { op: 'apply', lease: 'first', requestId: 1, draft: edited, ...review },
      { op: 'apply', lease: 'again', requestId: 2, draft: edited, ...review },
    ]);
  });

  it('does not apply again until a successful save has an authoritative new baseline', () => {
    const { store, show, messages } = fixture();
    store.apply(direct);
    show({ event: 'result', lease: 'first', requestId: 1, code: 'applied' });
    store.edit('kind: Test\ncount: 99\n');
    store.apply(direct);
    expect(store.read().document?.baseline).toBe(baseline);
    const saved = `${edited}addedByServer: true\n`;
    show({ ...session, snapshotId: 'saved', text: saved });
    expect(store.read().document).toMatchObject({ draft: saved, baseline: saved });
    expect(messages.filter(({ op }) => op === 'apply')).toHaveLength(1);
  });

  it('sends the intent and policy that were painted, not a newer policy', () => {
    const { store, show, messages } = fixture();
    show({ event: 'policy', lease: 'first', requireReview: false, directByDefault: true,
      policyAvailable: true, rule: 'inherit', policyStamp: direct.policyStamp });
    store.apply(review);
    expect(messages.at(-1)).toMatchObject({ op: 'apply', requestId: 1, ...review });
  });

  it('keeps a direct Apply pending across a palette or tab hide until its exact receipt', () => {
    const { store, show, messages } = fixture();
    store.apply(direct);
    show({ event: 'visibility', lease: '', selected: false });
    show({ event: 'visibility', lease: 'again', selected: true });
    show({ event: 'result', lease: 'first', requestId: 9, code: 'applied' });
    expect(store.read()).toMatchObject({ operation: 'apply', result: undefined });
    expect(store.read().document?.draft).toBe(edited);
    store.apply(direct);
    expect(messages.filter(({ op }) => op === 'apply')).toHaveLength(1);
    show({ event: 'result', lease: 'first', requestId: 1, code: 'OUTCOME_UNKNOWN' });
    expect(store.read()).toMatchObject({ stale: true, result: 'OUTCOME_UNKNOWN' });
    store.apply(direct);
    expect(messages.filter(({ op }) => op === 'apply')).toHaveLength(1);
  });

  it('keeps the exact document across an authorized fresh baseline and blocks stale Apply', () => {
    const { store, show, messages } = fixture();
    const version = store.read().document?.version;
    const latest = 'kind: Test\ncount: 3\n';
    show({ event: 'visibility', lease: '', selected: false });
    show({ ...session, snapshotId: 'latest', text: latest });
    show({ event: 'visibility', lease: 'again', selected: true });
    expect(store.read().document).toMatchObject({ version, draft: edited, baseline });
    store.apply(review);
    expect(messages.filter(({ op }) => op === 'apply')).toHaveLength(0);
    store.reset();
    expect(store.read().document).toMatchObject({ draft: latest, baseline: latest });
    expect(store.read().stale).toBe(false);
  });

  it('does not submit draft or policy before native selects the visibly identified resource', () => {
    const { store, show, messages } = fixture();
    show({ event: 'visibility', lease: 'unselected', selected: false });
    store.apply(review);
    store.setPolicy({ op: 'setRule', rule: 'direct', policyStamp: session.policyStamp });
    expect(messages.map(({ op }) => op)).toEqual(['ready', 'draftState', 'draftState']);
    store.selectResource();
    expect(messages.at(-1)).toEqual({ op: 'selectResource', lease: 'unselected' });
    expect(store.read().document?.draft).toBe(edited);
  });

  it('rebases explicitly onto a fresh status revision without reusing a preview', () => {
    const { store, show, messages } = fixture();
    store.apply(review);
    show(preview);
    show({ event: 'visibility', lease: '', selected: false });
    show({ ...session, snapshotId: 'status-tick', text: `${baseline}status: ready\n` });
    expect(messages.at(-1)).toMatchObject({ op: 'draftState', snapshotId: 'status-tick', dirty: true });
    show({ event: 'visibility', lease: 'new-visit', selected: true });
    store.rebase();
    expect(store.read().document?.draft).toContain('status: ready');
    expect(store.read().document?.draft).toContain('count: 2');
    store.apply({ previewId: preview.previewId });
    expect(messages.filter(({ op }) => op === 'confirm')).toHaveLength(0);
    store.apply(review);
    expect(messages.filter(({ op }) => op === 'apply')).toHaveLength(2);
    expect(messages.at(-1)).toMatchObject({ op: 'apply', lease: 'new-visit', draft: store.read().document?.draft });
  });

  it('refuses same-field overlap and retires the draft on a denied or replacement document', () => {
    const { store, show } = fixture();
    show({ ...session, snapshotId: 'overlap', text: 'kind: Test\ncount: 3\n' });
    store.rebase();
    expect(store.read()).toMatchObject({ stale: true, result: 'REBASE_CONFLICT', conflictField: '/count' });
    expect(store.read().document?.draft).toBe(edited);
    show({ event: 'clear' });
    store.rebase();
    expect(store.read().document).toBeUndefined();
    show({ ...session, snapshotId: 'replacement', text: 'kind: Test\ncount: 9\n' });
    expect(store.read().document?.draft).toBe('kind: Test\ncount: 9\n');
  });

  it('can reconcile an unknown outcome after an independent read with unchanged bytes', () => {
    const { store, show, messages } = fixture();
    store.apply(direct);
    show({ event: 'result', lease: 'first', requestId: 1, code: 'OUTCOME_UNKNOWN' });
    store.rebase();
    expect(store.read().stale).toBe(true);
    show({ ...session, snapshotId: 'reread' });
    store.reset();
    expect(store.read().stale).toBe(false);
    expect(messages.filter(({ op }) => op === 'apply')).toHaveLength(1);
    store.edit(edited);
    store.apply(review);
    expect(messages.at(-1)).toMatchObject({ op: 'apply', requestId: 2 });
  });
});

it('checks the encoded private envelope and permits a smaller edit after a local rejection', () => {
  const host = new EventTarget();
  const messages: string[] = [];
  const privateWindow = Object.assign(host, {
    webkit: { messageHandlers: { ovInlineEditor: {
      postMessage(message: string) {
        messages.push(message);
      },
    } } },
  });
  const bridge = editorBridge(privateWindow as unknown as Window);
  if (bridge === undefined) {
    throw new Error('Missing private test bridge');
  }

  const store = createEditorStore(bridge);
  const show = (detail: EditorEvent) => host.dispatchEvent(new CustomEvent('ov-inline-editor', { detail }));
  store.connect();
  show({ ...session, requireReview: false, policyStamp: direct.policyStamp });
  show({ event: 'visibility', lease: 'first', selected: true });
  store.edit('漢'.repeat(700_000));
  store.apply(direct);
  expect(store.read()).toMatchObject({ result: 'RESOURCE_LIMIT', operation: undefined });
  expect(messages.some(message => message.includes('"op":"apply"'))).toBe(false);
  store.edit(edited);
  store.apply(direct);
  expect(JSON.parse(messages.at(-1) ?? '')).toEqual({
    op: 'apply', lease: 'first', requestId: 2, draft: edited, ...direct,
  });
});

it('keeps current schema on a watch tick but never adopts a delayed or mismatched schema', () => {
  const { store, show } = fixture();
  const schema = { type: 'object', required: ['count'] };
  show({ event: 'schema', snapshotId: 'opening', schemaKey: 'catalog-1', schema });
  show({ ...session, snapshotId: 'watch-tick' });
  expect(store.read().schema).toBe(schema);

  show({ ...session, snapshotId: 'catalog-update', schemaKey: 'catalog-2' });
  show({ event: 'schema', snapshotId: 'watch-tick', schemaKey: 'catalog-1', schema });
  show({ event: 'schema', snapshotId: 'watch-tick', schemaKey: 'catalog-2', schema });
  show({ event: 'schema', snapshotId: 'catalog-update', schemaKey: 'catalog-1', schema });
  expect(store.read().schema).toBeUndefined();

  const next = { type: 'object', required: ['value'] };
  show({ event: 'schema', snapshotId: 'catalog-update', schemaKey: 'catalog-2', schema: next });
  expect(store.read().schema).toBe(next);
});
