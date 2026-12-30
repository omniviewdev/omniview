import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type { Environment } from '../organization/types';
import { NOT_READ, UNKNOWN } from '../doubt';
import type { TabContext } from '../core/tabs';
import { staticTabs } from '../testing';
import { PanelProvider } from './context';
import { SessionPlace, useOtherPage } from './SessionPlace';
import { BodyFrame, staticPanel } from './testing';
import { EnvironmentsContext } from '../organization/environment';

afterEach(cleanup);

const at = (key: string): TabContext => ({
  plugin: { id: 'acme', name: 'Acme' },
  connection: { id: key, name: key, visual: `connection:acme/${key}` },
});
const page = (title: string, context?: TabContext) => ({
  title,
  icon: 'box' as const,
  path: [title],
  context,
});

function Place({ context }: { readonly context: TabContext | undefined }) {
  const other = useOtherPage(context);
  return <SessionPlace session={{ title: 'orders/app', scope: '', context }} other={other} />;
}

function draw(context: TabContext | undefined, environment?: Environment) {
  const tabs = staticTabs(
    [page('North', at('north')), page('South', at('south')), page('Home')],
    0,
  );
  const panel = { ...staticPanel() };
  render(
    <EnvironmentsContext value={{ of: () => environment, follow: () => () => undefined }}>
      <PanelProvider panel={panel}>
        <BodyFrame tabs={tabs}>
          <Place context={context} />
        </BodyFrame>
      </PanelProvider>
    </EnvironmentsContext>,
  );
  return tabs;
}

const place = () => document.querySelector('[data-shell-part="sessionPlace"]');
const warning = () => document.querySelector('[data-shell-part="otherPage"]');

describe('whose session it is', () => {
  it('says the connection with its tile, the word of production and what the session is of', () => {
    draw(at('north'), { word: 'Live', production: true });
    expect(place()?.querySelector('[data-ov-part="avatar"]')).not.toBeNull();
    expect(screen.getByText('north')).toBeInTheDocument();
    expect(screen.getByText('Live')).toHaveAttribute('data-production');
    expect(screen.getByText('orders/app')).toBeInTheDocument();
  });

  it('says no word of an environment that is not production, and one that nobody can say it of without the plate, unless the word itself does', () => {
    draw(at('north'), { word: 'Staging', production: false });
    expect(screen.queryByText('Staging')).toBeNull();
    cleanup();
    draw(at('north'), { word: 'Staging' });
    expect(screen.getByText('Staging')).not.toHaveAttribute('data-production');
    cleanup();
    draw(at('north'), { word: 'Production' });
    expect(screen.getByText('Production')).toHaveAttribute('data-production');
  });

  it('says no word before the first answer', () => {
    draw(at('north'), NOT_READ);
    expect(place()).toHaveTextContent(/^\S*\s*north\s*orders\/app$/);
    expect(document.querySelector('[data-shell-part="plate"]')).toBeNull();
    cleanup();
    draw(at('north'), UNKNOWN);
    expect(screen.getByText(UNKNOWN.word)).toBeInTheDocument();
  });

  it('says that the page is of another connection beside all it says, in a place that is there before', () => {
    const tabs = draw(at('north'), { word: 'Live', production: true });
    expect(warning()).toBeEmptyDOMElement();
    act(() => {
      tabs.goto(2);
    });
    expect(warning()).toHaveTextContent('Page shows south');
    expect(place()).toHaveTextContent('north');
    expect(place()).toHaveTextContent('Live');
    expect(place()).toHaveTextContent('orders/app');
    act(() => {
      tabs.goto(3);
    });
    expect(warning()).toBeEmptyDOMElement();
  });

  it('says the session alone where it is of no connection', () => {
    draw(undefined);
    expect(place()?.querySelector('[data-ov-part="avatar"]')).toBeNull();
    expect(screen.getByText('orders/app')).toBeInTheDocument();
    expect(warning()).toBeEmptyDOMElement();
  });
});
