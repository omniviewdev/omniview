import { describe, expect, it } from 'vitest';

import type { EditorBridge, EditorEvent, EditorSession, ReviewPreview } from './bridge';
import { createEditorStore } from './state';

const baseline = 'kind: Test\ncount: 1\n';
const edited = 'kind: Test\ncount: 2\n';
const session: EditorSession = { event: 'session', text: baseline, editable: true,
  target: { provider: 'test', connection: 'local', type: 'tests', name: 'object', scope: [] },
  requireReview: true, directByDefault: false, policyAvailable: true };
const preview: ReviewPreview = { event: 'preview', lease: 'first', previewId: 'review',
  changes: [{ path: 'count', before: '1', after: '2' }], differences: [], retained: [] };

function fixture() {
  const handlers = new Set<(event: EditorEvent) => void>();
  const messages: Array<Parameters<EditorBridge['send']>[0]> = [];
  const store = createEditorStore({ send: message => messages.push(message), listen(handler) {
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
  show({ event: 'visibility', lease: 'first' });
  store.edit(edited);
  return { store, show, messages };
}

describe('private manifest draft', () => {
  it('confirms the exact reviewed text once, not buffered edits or duplicate activations', () => {
    const { store, show, messages } = fixture();
    store.apply();
    store.apply();
    show(preview);
    store.edit('kind: Test\ncount: 99\n');
    store.apply();
    store.apply();
    expect(messages.filter(({ op }) => op === 'apply' || op === 'confirm')).toEqual([
      { op: 'apply', lease: 'first', draft: edited },
      { op: 'confirm', lease: 'first', previewId: 'review', draft: edited },
    ]);
  });

  it('rejects old previews and keeps the same draft and model when the tab returns', () => {
    const { store, show, messages } = fixture();
    const opening = store.read().document;
    store.apply();
    show({ event: 'visibility', lease: '' });
    show(preview);
    store.apply();
    show({ event: 'visibility', lease: 'again' });
    show(preview);
    expect(store.read().document).toBe(opening);
    store.apply();
    expect(messages.filter(({ op }) => op === 'apply' || op === 'confirm')).toEqual([
      { op: 'apply', lease: 'first', draft: edited },
      { op: 'apply', lease: 'again', draft: edited },
    ]);
  });

  it('does not apply again until a successful save has an authoritative new baseline', () => {
    const { store, show, messages } = fixture();
    store.apply();
    show({ event: 'result', lease: 'first', code: 'applied' });
    store.edit('kind: Test\ncount: 99\n');
    store.apply();
    expect(store.read().document?.baseline).toBe(baseline);
    const saved = `${edited}addedByServer: true\n`;
    show({ ...session, text: saved });
    expect(store.read().document).toMatchObject({ draft: saved, baseline: saved });
    expect(messages.filter(({ op }) => op === 'apply')).toHaveLength(1);
  });
});
