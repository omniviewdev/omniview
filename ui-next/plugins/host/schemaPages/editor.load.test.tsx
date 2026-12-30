import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { ObjectEditorHold, useObjectEditor, type EditTarget } from './editor';

// A part that does not give the editor, as a chunk that does not load gives nothing.
vi.mock('./edit', () => ({
  get EditSheet(): never {
    throw new Error('offline');
  },
}));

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

it('says that the editor did not open when its part does not load, and can be closed', async () => {
  render(
    <ObjectEditorHold>
      <Edit />
    </ObjectEditorHold>,
  );
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
  });
  const dialog = await screen.findByRole('dialog', { name: 'Editor not opened' });
  expect(dialog).toHaveTextContent('pump cannot be edited now.');
  // Asked again where it stands: the window is not reloaded, which would drop what is typed elsewhere in it.
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
  });
  expect(screen.queryByRole('button', { name: 'Reload window' })).toBeNull();
  expect(await screen.findByRole('dialog', { name: 'Editor not opened' })).toBeInTheDocument();
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Close editor' }));
  });
  expect(screen.queryByRole('dialog')).toBeNull();
});
