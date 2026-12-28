import { ThemeProvider, VisualSourceProvider, type LinkActivation } from '@omniviewdev/kit';
import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi, type Mock } from 'vitest';
import { createPanelStore, type PanelStore, type Route } from '../core/panel';
import type { VisualSubject } from '../core/tabs';
import { fakeVisuals, type FakeVisuals } from '../testingVisuals';
import { PanelProvider } from './context';
import type { PanelCard } from './host';
import { SessionCard } from './SessionCard';
import { staticPanel } from './testing';

// The card of a session, as it is drawn (the hover card's content): what a session its plugin's unload ended says while the plugin is off, and that the way back to its resource works again when the plugin
// returns (A21). The words of the card are `card.test.ts`'s; the model is `core/panel`'s; what is under test here is that the card follows the model while it is open, and that what cannot work cannot be pressed.

const route: Route = { plugin: 'acme', contribution: 'item', params: { name: 'worker' } };
const described: PanelCard = {
  kind: 'Logs',
  resource: { label: 'Item worker', kind: 'Item', route },
  facts: [['Source', 'worker/app']],
};
const UNLOADED = 'The plugin was unloaded.';

const watched = vi.hoisted(() => vi.fn<(key?: string) => void>());
vi.mock('@omniviewdev/runtime/ui/v2', async (importOriginal) => ({
  ...(await importOriginal<typeof Runtime>()),
  useWatchedVisual: watched,
}));

type Mounted = {
  readonly store: PanelStore;
  readonly open: Mock<(activation: LinkActivation) => void>;
  readonly user: UserEvent;
};

function mount(): Mounted {
  const store = createPanelStore();
  store.registerTool({ id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 });
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  store.openSession({
    id: 's1',
    tool: 'logs',
    plugin: 'acme',
    title: 'worker/app',
    state: 'running',
    route,
  });
  const open = vi.fn<(activation: LinkActivation) => void>();
  const panel = staticPanel({
    store,
    cardOf: () => described,
    linkOf: (to) => ({ href: `#/${to.plugin}/${to.contribution}`, open }),
  });
  render(
    <ThemeProvider>
      <PanelProvider panel={panel}>
        <SessionCard id="s1" />
      </PanelProvider>
    </ThemeProvider>,
  );
  return { store, open, user: userEvent.setup() };
}

const unload = (store: PanelStore) => {
  act(() => {
    store.syncPlugins([]);
  });
};

const reload = (store: PanelStore) => {
  act(() => {
    store.syncPlugins([{ id: 'acme', tools: [] }]);
  });
};

afterEach(() => {
  cleanup();
  watched.mockClear();
});

describe('the card of a session whose plugin is live', () => {
  it('names the resource as a link to its page, and has a button that opens it', async () => {
    const { open, user } = mount();
    expect(screen.getByRole('link', { name: 'Item worker' })).toHaveAttribute(
      'href',
      '#/acme/item',
    );
    const button = screen.getByRole('button', { name: 'Open Item' });
    expect(button).not.toHaveAttribute('aria-disabled');
    await user.click(button);
    expect(open).toHaveBeenCalledTimes(1);
  });
});

describe('the card of a session the unload of its plugin ended (A21)', () => {
  it('says the plugin was unloaded, in the state and as the reason, and the session is ended', () => {
    const { store } = mount();
    unload(store);
    expect(screen.getByText('Ended')).toBeInTheDocument();
    expect(screen.getAllByText(UNLOADED).length).toBeGreaterThan(0);
    expect(store.getSnapshot().sessions.s1).toMatchObject({
      state: 'ended',
      held: true,
      cause: UNLOADED,
    });
  });

  it('cannot open the resource while the plugin is off: its name is text, not a link, and the button is unavailable for the sentence the card prints, so pressing it does nothing', async () => {
    const { store, open, user } = mount();
    unload(store);
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.getByText('Item worker')).toBeInTheDocument();
    const button = screen.getByRole('button', { name: 'Open Item' });
    expect(button).toHaveAttribute('aria-disabled', 'true');
    expect(button).toHaveAccessibleDescription(UNLOADED);
    // The card prints the same sentence where it is read: under the state.
    expect(screen.getByText(UNLOADED, { selector: 'p' })).toBeInTheDocument();
    await user.click(button);
    expect(open).not.toHaveBeenCalled();
  });

  it('works again when the plugin returns, while the card is open: the name is a link and the button opens the resource; the session is still ended', async () => {
    const { store, open, user } = mount();
    unload(store);
    reload(store);
    expect(screen.getByRole('link', { name: 'Item worker' })).toHaveAttribute(
      'href',
      '#/acme/item',
    );
    const button = screen.getByRole('button', { name: 'Open Item' });
    expect(button).not.toHaveAttribute('aria-disabled');
    await user.click(button);
    expect(open).toHaveBeenCalledTimes(1);
    expect(store.getSnapshot().sessions.s1).toMatchObject({ state: 'ended', held: true });
    expect(screen.getByText('Ended')).toBeInTheDocument();
  });

  it('is the same card the second time the plugin goes: it does not remember that it was back', async () => {
    const { store, open, user } = mount();
    unload(store);
    reload(store);
    unload(store);
    expect(screen.queryByRole('link')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Open Item' }));
    expect(open).not.toHaveBeenCalled();
  });
});

describe('the card of a session about a resource', () => {
  const RESOURCE = 'res:["omniview.address.v1","acme","north","acme:/items",[],"worker"]';
  const TYPE = 'type:acme/acme:/items';

  function mountAbout(subject: VisualSubject | undefined, visuals: FakeVisuals) {
    const store = createPanelStore();
    store.registerTool({ id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 });
    store.syncPlugins([{ id: 'acme', tools: [] }]);
    store.openSession({
      id: 's1',
      tool: 'logs',
      plugin: 'acme',
      title: 'worker/app',
      state: 'running',
      route,
      subject,
    });
    const panel = staticPanel({ store, cardOf: () => described });
    render(
      <VisualSourceProvider source={visuals.source}>
        <ThemeProvider>
          <PanelProvider panel={panel}>
            <SessionCard id="s1" />
          </PanelProvider>
        </ThemeProvider>
      </VisualSourceProvider>,
    );
    const card = document.querySelector<HTMLElement>('[data-shell-part="sessionCard"]');
    if (card === null) {
      throw new Error('the card was not drawn');
    }

    return card;
  }

  const glyphsIn = (root: Element | null | undefined): Array<string | null> =>
    [...(root?.querySelectorAll('[data-ov-glyph]') ?? [])].map((glyph) =>
      glyph.getAttribute('data-ov-glyph'),
    );

  it("draws the tool's glyph with the resource as a badge on it in the head, and the resource as the window's store has it before its name", () => {
    const card = mountAbout(
      { visual: RESOURCE, type: TYPE, fallback: 'box' },
      fakeVisuals({ [RESOURCE]: { icon: 'layers' } }),
    );
    const head = card.firstElementChild;
    // The tool's glyph is the head's, and the resource is its badge: the card names the tool by it and the resource by the badge.
    expect(glyphsIn(head)).toEqual(['scroll-text', 'layers']);
    expect(glyphsIn(card.querySelector('[data-ov-size="20"]'))).toEqual(['layers']);
    expect(watched).toHaveBeenCalledWith(RESOURCE);
  });

  it("draws the kind's glyph where the store knows neither the resource nor its type, and the tool's glyph alone in the head of a session that is about no resource", () => {
    const about = mountAbout({ visual: RESOURCE, type: TYPE, fallback: 'box' }, fakeVisuals());
    expect(glyphsIn(about.firstElementChild)).toEqual(['scroll-text', 'box']);
    expect(glyphsIn(about.querySelector('[data-ov-size="20"]'))).toEqual(['box']);
    cleanup();

    const alone = mountAbout(undefined, fakeVisuals({ [RESOURCE]: { icon: 'layers' } }));
    expect(glyphsIn(alone.firstElementChild)).toEqual(['scroll-text']);
    expect(glyphsIn(alone.querySelector('[data-ov-size="20"]'))).toEqual(['scroll-text']);
  });
});
