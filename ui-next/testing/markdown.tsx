import { Markdown } from '@omniviewdev/kit';
import { cleanup, render } from '@testing-library/react';
import { vi } from 'vitest';

/**
 * Loads the chunk the kit's Markdown draws with, which it fetches the first time one is drawn. Call it from `beforeAll`: on a loaded runner that load takes seconds, and inside a test it is charged to the
 * test's timeout and to its `findBy`.
 */
export async function loadMarkdown(): Promise<void> {
  render(<Markdown source="ready" />);
  await vi.dynamicImportSettled();
  cleanup();
}
