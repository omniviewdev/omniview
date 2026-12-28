import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { EditorProblemIndicator } from './EditorStatus';

it('keeps diagnostics focus in the toolbar when editing clears the last problem', () => {
  const goToFirst = vi.fn();
  const view = render(
    <EditorProblemIndicator
      problems={{ errors: 1, warnings: 0, schemaUnavailable: false, goToFirst }}
    />,
  );
  const action = screen.getByRole('button', { name: 'Go to problem' });
  action.focus();
  fireEvent.click(action);
  expect(goToFirst).toHaveBeenCalledOnce();

  view.rerender(
    <EditorProblemIndicator
      problems={{ errors: 0, warnings: 0, schemaUnavailable: false, goToFirst }}
    />,
  );
  const status = screen.getByRole('button', {
    name: 'Document diagnostics',
    description: 'No problems reported',
  });
  expect(document.activeElement).toBe(status);
  expect(screen.getByRole('status').textContent).toBe('No problems reported');
  fireEvent.click(status);
  expect(goToFirst).toHaveBeenCalledOnce();
});
