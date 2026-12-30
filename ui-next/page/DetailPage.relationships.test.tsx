import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type {
  DetailPageDefinition,
  DetailSource,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import { DetailPage } from './DetailPage';

// The host's own section of the Overview, over an invented widget page: it stands after the plugin's sections and before what contributors add, only in the Overview and only while the page shows the object, and the page that is given none draws none. The
// section itself is `plugins/host/relationships`: here it is a plain node, since the page reads no data layer.

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [
    { id: 'overview', label: 'Overview' },
    { id: 'parts', label: 'Parts' },
  ],
};

const view: DetailView = {
  state: { role: 'running', label: 'Running' },
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          rows: [{ label: 'Site', cell: { kind: 'text', text: 'north' } }],
        },
      ],
    },
    parts: { kind: 'custom', content: <p>the parts</p> },
  },
};

const ready: DetailSource = {
  state: { kind: 'ready' },
  view,
  refreshing: false,
  refresh: async () => undefined,
};

afterEach(() => {
  cleanup();
});

const mine = <p data-testid="relationships">mine</p>;

describe('the Relationships section of the Overview', () => {
  it("stands after the plugin's sections, in the page, and draws nothing when the page is given none", () => {
    const { rerender } = render(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={ready}
        relationships={mine}
      />,
    );

    const details = document.querySelector('[data-detail-section="details"]');
    const section = screen.getByTestId('relationships');
    expect(details?.compareDocumentPosition(section)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);

    rerender(<DetailPage definition={definition} params={{ name: 'lathe-4' }} source={ready} />);
    expect(screen.queryByTestId('relationships')).toBeNull();
  });

  it('is the last card: after what the strip adds after the main sections, which its late arrival so does not push', () => {
    render(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={ready}
        relationships={mine}
        renderStrip={(strip) => (
          <div>
            {strip.header}
            {strip.panel(<p data-testid="after">from a contributor</p>)}
          </div>
        )}
      />,
    );

    expect(
      screen.getByTestId('after').compareDocumentPosition(screen.getByTestId('relationships')),
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  });

  it('is not drawn in a tab that is not the Overview, nor while the page has no object to show', () => {
    const { rerender } = render(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={ready}
        relationships={mine}
      />,
    );
    expect(screen.getByTestId('relationships')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('tab', { name: 'Parts' }));
    expect(screen.getByText('the parts')).toBeInTheDocument();
    expect(screen.queryByTestId('relationships')).toBeNull();

    rerender(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={{
          state: { kind: 'loading' },
          view: undefined,
          refreshing: false,
          refresh: async () => undefined,
        }}
        relationships={mine}
      />,
    );
    expect(screen.queryByTestId('relationships')).toBeNull();
    rerender(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={{
          state: { kind: 'not-found' },
          view: undefined,
          refreshing: false,
          refresh: async () => undefined,
        }}
        relationships={mine}
      />,
    );
    expect(screen.queryByTestId('relationships')).toBeNull();
  });
});
