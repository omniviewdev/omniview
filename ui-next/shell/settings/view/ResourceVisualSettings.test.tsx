import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { WorkspacePagesContext } from '../workspacePages';
import { ResourceVisualSettings } from './ResourceVisualSettings';

afterEach(cleanup);

it('asks the workspace for the page', () => {
  const open = vi.fn();
  render(
    <WorkspacePagesContext value={open}>
      <ResourceVisualSettings level="h3" />
    </WorkspacePagesContext>,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Open Resource Visuals' }));
  expect(open).toHaveBeenCalledWith('resource-visuals');
});

it('draws no way to a page where there is no workspace', () => {
  const { container } = render(<ResourceVisualSettings level="h3" />);
  expect(container.childElementCount).toBe(0);
});
