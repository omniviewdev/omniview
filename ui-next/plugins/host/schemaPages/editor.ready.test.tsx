import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { ObjectEditorHold, preloadEditor, useObjectEditor, type EditTarget } from './editor';

vi.mock('./edit', () => ({ EditSheet: () => <dialog open aria-label="Editor" /> }));

beforeAll(installDialog);
afterEach(cleanup);

function Edit() {
  const editor = useObjectEditor();
  const target = {
    name: 'pump',
    base: { record: { reference: { incarnation: '1' } } },
  } as unknown as EditTarget;
  const open = () => {
    editor.open(target);
  };

  return (
    <button type="button" tabIndex={0} onClick={open}>
      Edit
    </button>
  );
}

// React holds what follows a fallback back for up to 300 ms: an editor that was asked for ahead has none.
it('draws the editor in the press that opens it when it was asked for ahead', async () => {
  await preloadEditor();
  render(
    <ObjectEditorHold>
      <Edit />
    </ObjectEditorHold>,
  );
  act(() => {
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
  });
  expect(screen.getByRole('dialog', { name: 'Editor' })).toBeInTheDocument();
});
