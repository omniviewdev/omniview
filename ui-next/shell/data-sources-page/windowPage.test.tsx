import { describe, expect, it, vi } from 'vitest';
import type { DataSourcesPageDeps } from './DataSourcesPage';

const made = vi.hoisted(() => ({ deps: undefined as DataSourcesPageDeps | undefined }));
const opened = vi.hoisted(() => vi.fn());

vi.mock('./DataSourcesPage', () => ({
  createDataSourcesPage: (deps: DataSourcesPageDeps) => {
    made.deps = deps;
    return { Page: () => null };
  },
}));
vi.mock('../../plugins/host/hostPages', () => ({ openHostPage: opened }));
vi.mock('../credentials-page', () => ({ credentialsPage: { id: 'credentials' } }));
vi.mock('../plugins-page', () => ({ pluginsPage: { id: 'plugins' } }));

describe('the Data sources page of the window', () => {
  // In a new tab: its own tab is not left, so nothing typed on it is lost and nothing is asked.
  it('opens Credentials and Plugins in a new tab', async () => {
    await import('./windowPage');
    // Only handed on to the opener, which stands in here.
    const tabs: Parameters<NonNullable<DataSourcesPageDeps['openPlugins']>>[0] =
      Object.create(null);
    made.deps?.openCredentials?.(tabs);
    made.deps?.openPlugins?.(tabs);
    expect(opened.mock.calls.map(([, page, , how]) => [(page as { id: string }).id, how])).toEqual([
      ['credentials', 'new'],
      ['plugins', 'new'],
    ]);
  });
});
