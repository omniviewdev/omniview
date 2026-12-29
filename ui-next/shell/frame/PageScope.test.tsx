import { DataView, MenuHost, PageHeader, WorkspaceToolbar } from '@omniviewdev/kit';
import { cleanup, render, screen, within } from '@testing-library/react';
import { Activity } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import type { ShellLaneFace } from '../registration';
import { createScopeSeat, LinedPages, RowScope } from './PageScope';

afterEach(cleanup);

const HERE = { units: [] };
const NOWHERE = { getSnapshot: () => HERE, subscribe: () => () => undefined };

const scope: readonly ShellLaneFace[] = [
  { icon: 'box', label: 'Cluster', text: 'prod-eu', role: 'connection' },
  {
    icon: 'package',
    label: 'Namespace',
    text: 'web',
    dimension: 'namespace',
    picker: {
      title: 'Namespaces',
      placeholder: 'Search',
      empty: 'None',
      icon: 'package',
      options: [],
      current: undefined,
      onChoose: () => undefined,
    },
  },
  { icon: 'package', label: 'Fixed', text: 'pinned' },
];

const List = ({ title }: { readonly title: string }) => (
  <DataView<{ id: string }>
    label={title}
    header={<PageHeader title={title} />}
    toolbar={
      <WorkspaceToolbar label={`Search ${title}`}>
        <input type="search" aria-label={`Find ${title}`} />
      </WorkspaceToolbar>
    }
    table={{ rows: [], getRowKey: ({ id }) => id, columns: [] }}
    footer={{ shown: 0, total: { kind: 'exact', value: 0 }, noun: 'item', plural: 'items' }}
  />
);

function mount() {
  const seat = createScopeSeat();
  const draw = (page: 'list' | 'bare') => (
    <MenuHost>
      <div data-testid="row">
        <RowScope seat={seat} label="scope" faces={scope.slice(1, 2)} />
      </div>
      <div data-testid="pages">
        <LinedPages places={NOWHERE} seat={seat} label="scope" scope={scope}>
          <Activity mode={page === 'list' ? 'visible' : 'hidden'}>
            <List title="Pods" />
          </Activity>
          <Activity mode={page === 'bare' ? 'visible' : 'hidden'}>
            <p>A page with no header</p>
          </Activity>
        </LinedPages>
      </div>
    </MenuHost>
  );
  const { rerender } = render(draw('list'));
  return {
    show: (page: 'list' | 'bare') => {
      rerender(draw(page));
    },
  };
}

describe('what a page is read in', () => {
  it('stands before the search of the page, once, and never says the connection again', () => {
    mount();
    const line = screen.getByTestId('pages');
    expect(within(line).getByText('web')).toBeVisible();
    expect(screen.getAllByText('web')).toHaveLength(1);
    expect(screen.queryByText('prod-eu')).toBeNull();
    expect(screen.queryByText('pinned')).toBeNull();
  });

  it('stands in the row of the tabs for a page that has no line, and goes back with the page', () => {
    const { show } = mount();
    show('bare');
    expect(within(screen.getByTestId('row')).getByText('web')).toBeVisible();
    show('list');
    expect(within(screen.getByTestId('row')).queryByText('web')).toBeNull();
  });
});
