import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { ObjectEditorHold, useObjectEditor, type EditTarget } from './editor';

// A part that is slow to come.
vi.mock('./edit', async () => new Promise(() => undefined));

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

it('shows that the editor is coming, and can be called off before it is there', async () => {
  render(
    <ObjectEditorHold>
      <Edit />
    </ObjectEditorHold>,
  );
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
  });
  expect(screen.getByRole('dialog', { name: 'Opening editor' })).toBeInTheDocument();
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  });
  expect(screen.queryByRole('dialog')).toBeNull();
});
