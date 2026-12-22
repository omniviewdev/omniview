import { Badge, DiffView, Stack, Text, type DiffCell, type DiffGroup, type DiffRow } from '@omniviewdev/kit';
import type { ActionPreview, ActionPreviewChange } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { shownPath } from './editDraft';

// What the host says an apply would do: its own list of the changes, with the values it shows of each, what the server would store besides, its warnings and what stops it. The consent window shows the same list to the person who approves.

// A value the host did not put in its list is not guessed here.
const cell = (text: string | undefined): DiffCell => (text === undefined ? { kind: 'unknown', reason: 'Not shown' } : { kind: 'value', value: text });

function row({ path, op, before, after }: ActionPreviewChange, index: number): DiffRow {
  const named = { id: String(index), key: path === '' ? '(the object)' : shownPath(path), code: true };
  switch (op) {
    case 'add': return { ...named, status: 'added', after: cell(after) };
    case 'remove': return { ...named, status: 'removed', before: cell(before) };
    case 'replace': return { ...named, status: 'changed', before: cell(before), after: cell(after) };
  }
}

const group = (id: string, title: string, changes: readonly ActionPreviewChange[]): DiffGroup => ({ id, title, rows: changes.map(row), unchanged: { count: 0 } });

export function Review({ preview }: { readonly preview: ActionPreview }) {
  const { changes, warnings, blockers, server = [] } = preview;
  return (
    <Stack gap={8} align="stretch">
      {blockers.map((text, index) => (
        <div key={`b${String(index)}`} role="alert">
          <Badge label="Blocker" icon="status-error" tone="error" focusable={false} /> <Text selectable>{text}</Text>
        </div>
      ))}
      {warnings.map((text, index) => (
        <div key={`w${String(index)}`}>
          <Badge label="Warning" icon="triangle-alert" tone="warning" focusable={false} /> <Text selectable>{text}</Text>
        </div>
      ))}
      {changes.length === 0 && server.length === 0 ? <Text tone="muted">No changes are listed.</Text> : (
        <DiffView
          state="ready"
          aria-label="Changes of this edit"
          before={{ label: 'Stored', state: 'present' }}
          after={{ label: 'After the change', state: 'present' }}
          groups={[
            group('changes', 'Changes', changes),
            ...(server.length === 0 ? [] : [group('server', 'The server would also change, or would not keep', server)]),
          ]}
        />
      )}
    </Stack>
  );
}
