import { closeAfterBlur, TextInput } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useRef, useState, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { boot, cloudPage, makeWorld } from '../core/tabs/testing';
import { manualClock } from '../core/fields/testing';
import { createSettingsSession, type SettingsSession } from '../settings/model/session';
import { fakeHost } from '../settings/model/testing';
import { SettingRow } from '../settings/view/SettingRow';
import { Shell } from '../Shell';
import { useReportSettled } from './settle';

// A field may save what was typed when it is left. A click on the arrow leaves it first; the key, the side button and the swipe come with the cursor still in it, and do the same.

type World = ReturnType<typeof boot>;
let show: (world: World) => ReactNode = () => null;

function Page({ name, world }: { readonly name: string; readonly world: World }) {
  useReportSettled(true);
  return (
    <>
      <p>{`page ${name}`}</p>
      {name.endsWith('beta') ? show(world) : null}
    </>
  );
}

/** The invented plugins, which say what a view of theirs is. */
const viewWorld = () => {
  const world = makeWorld();
  return {
    ...world,
    contributions: { ...world.contributions, describeView: () => ({ title: 'Manager' }) },
  };
};

const VIEW = {
  route: { kind: 'extension-view', plugin: 'cloud', point: 'tools', offer: 'peer/beta' },
} as const;

/** A tab that went from `alpha` to `beta`, a page or a plugin's view, which draws what `show` answers. A view goes at once: the window holds none while the next page loads. */
function mount(field: typeof show, view = false) {
  show = field;
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
  document.elementFromPoint = () => document.body;
  const h = boot({ home: false, world: viewWorld() });
  const [tab] = h.openAll(['alpha', 'other']);
  h.store.goto(1);
  act(() => {
    h.store.navigate(tab, view ? VIEW : cloudPage('beta'));
  });
  render(
    <Shell
      registration={{ plugin: { name: 'Cloud' } }}
      tabs={h.store}
      renderPage={({ location }) => (
        <Page
          name={
            location.route.kind === 'extension-view'
              ? location.route.offer
              : location.route.contribution
          }
          world={h}
        />
      )}
      empty={null}
    />,
  );
  return { h, tab, at: () => h.state().tabs[tab]?.history.index };
}

const KEY = () => {
  fireEvent.keyDown(document.activeElement ?? document, {
    code: 'BracketLeft',
    key: '[',
    metaKey: true,
  });
};
const WAYS: ReadonlyArray<readonly [string, () => void]> = [
  ['the key', KEY],
  [
    'the side button',
    () => {
      const target = document.activeElement ?? document.body;
      fireEvent.pointerDown(target, { button: 3 });
      fireEvent.mouseDown(target, { button: 3 });
      fireEvent.pointerUp(target, { button: 3 });
      fireEvent.mouseUp(target, { button: 3 });
    },
  ],
  [
    'the swipe',
    () => {
      for (const [phase, dx] of [
        ['begin', 6],
        ['move', 200],
        ['end', 200],
      ]) {
        act(() => {
          window.dispatchEvent(
            new CustomEvent('omniview:swipe', { detail: { phase, dx, x: 0.5, y: 0.5 } }),
          );
        });
      }
    },
  ],
];

/** One task later: what a field sets off when it is left has run. */
const later = async () =>
  act(async () => {
    await new Promise((resolve) => {
      setTimeout(resolve, 20);
    });
  });

type OwnerProps = { readonly onLeave: (value: string) => void; readonly late?: boolean };
/** The kit's field, saving when it is left; `late`: one task after, as a part that closes on it does (`closeAfterBlur`). */
function Owner({ onLeave, late = false }: OwnerProps) {
  const [value, setValue] = useState('');
  const open = useRef(true);
  return (
    <TextInput
      label="Owner"
      value={value}
      onValueChange={setValue}
      onBlur={() => {
        if (late) {
          closeAfterBlur({
            holdsFocus: () => false,
            isOpen: () => open.current,
            close: () => {
              open.current = false;
              onLeave(value);
            },
          });
        } else {
          onLeave(value);
        }
      }}
    />
  );
}

const type = () => {
  const field = screen.getByRole('textbox', { name: 'Owner' });
  act(() => {
    field.focus();
  });
  fireEvent.change(field, { target: { value: 'platform' } });
};

beforeEach(() => {
  show = () => null;
});

afterEach(() => {
  cleanup();
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

it.each(WAYS)('a row of Settings holds what was typed before %s goes', async (_name, go) => {
  const host = fakeHost();
  const session: SettingsSession = createSettingsSession({
    client: host.client,
    scheduler: manualClock().scheduler,
  });
  session.load();
  await waitFor(() => {
    expect(session.getState().phase).toBe('ready');
  });
  const state = session.getState();
  if (state.phase !== 'ready') {
    throw new Error('the settings are not there');
  }

  const { at } = mount(() => (
    <SettingRow id="developer.gopath" form={state.form} session={session} />
  ));
  const field = screen.getByRole('textbox');
  act(() => {
    field.focus();
  });
  fireEvent.change(field, { target: { value: '/opt/tool' } });
  go();
  await later();

  expect(at()).toBe(0);
  expect(host.calls.commit).toEqual([{ 'developer.gopath': '/opt/tool' }]);
  session.dispose();
});

it.each(
  WAYS.flatMap(([name, go]) =>
    [
      ['a page', false, false],
      ['a page, a task later', false, true],
      ["a plugin's view", true, false],
      ["a plugin's view, a task later", true, true],
    ].map(([where, view, late]) => [name, where, view, late, go] as const),
  ),
)(
  'a field is left once, and what that sets off runs in its place, before %s goes: %s',
  async (_name, _where, view, late, go) => {
    const left: unknown[] = [];
    const world = mount(
      () => (
        <Owner
          late={late === true}
          onLeave={(value) => {
            left.push([value, world.at()]);
          }}
        />
      ),
      view === true,
    );
    expect(world.at()).toBe(1);
    type();
    go();
    await later();

    expect(left).toEqual([['platform', 1]]);
    expect(world.at()).toBe(0);
  },
);

it.each(WAYS)(
  'a tab that is edited once its field is left keeps its page with %s: the earlier one opens beside it',
  async (_name, go) => {
    const world = mount(({ store }) => (
      <Owner
        onLeave={() => {
          store.setUnsaved(world.tab, true);
        }}
      />
    ));
    type();
    go();
    await later();

    expect(world.at()).toBe(1);
    expect(world.h.active()).not.toBe(world.tab);
  },
);

it.each(WAYS)(
  'a question that leaving the field opens is answered first: %s',
  async (_name, go) => {
    const Asks = () => {
      const [asked, setAsked] = useState(false);
      return (
        <>
          <Owner
            onLeave={() => {
              setAsked(true);
            }}
          />
          {asked ? <dialog open aria-label="Keep it?" /> : null}
        </>
      );
    };

    const { at } = mount(() => <Asks />);
    type();
    go();
    await later();

    expect(screen.getByRole('dialog', { name: 'Keep it?' })).toBeInTheDocument();
    expect(at()).toBe(1);
  },
);

it('a question that leaving the field opens is answered first also where a popover was open before', async () => {
  const Asks = () => {
    const [asked, setAsked] = useState(false);
    return (
      <>
        <div popover="manual" />
        <Owner
          onLeave={() => {
            setAsked(true);
          }}
        />
        {asked ? <dialog open aria-label="Keep it?" /> : null}
      </>
    );
  };

  const { at } = mount(() => <Asks />);
  type();
  KEY();
  await later();
  expect(at()).toBe(1);
});

it('a popover that was open before the field is left keeps no page', async () => {
  const { at } = mount(() => (
    <>
      <div popover="manual" />
      <Owner onLeave={() => undefined} />
    </>
  ));
  type();
  KEY();
  await later();
  expect(at()).toBe(0);
});

it('a field is not left by a way that goes nowhere', async () => {
  const left = vi.fn();
  const { h, tab } = mount(() => <Owner onLeave={left} />);
  act(() => {
    h.store.back(tab);
    h.store.navigate(tab, cloudPage('beta'), { history: 'replace' });
  });
  for (const [, go] of WAYS) {
    type();
    go();
    await later();
    expect(screen.getByRole('textbox', { name: 'Owner' })).toHaveFocus();
  }

  expect(left).not.toHaveBeenCalled();
});

describe('what the person does before the page has gone', () => {
  /** `alpha`, `gamma`, `beta` in the first tab, and two pages in the second. */
  const walked = () => {
    const world = mount(() => <Owner onLeave={() => undefined} />);
    const { h, tab } = world;
    const [, other] = h.ids();
    act(() => {
      h.store.back(tab);
      h.store.navigate(tab, cloudPage('gamma'));
      h.store.navigate(tab, cloudPage('beta'));
      h.store.navigate(other, cloudPage('delta'));
      h.store.activate(tab);
    });
    expect(world.at()).toBe(2);
    expect(h.active()).toBe(tab);
    return { ...world, other, otherAt: () => h.state().tabs[other]?.history.index };
  };

  it.each(WAYS)(
    'another tab is shown: the one they left goes, with %s, and no other',
    async (_name, go) => {
      const { h, other, at, otherAt } = walked();
      type();
      go();
      act(() => {
        h.store.activate(other);
      });
      await later();

      expect(at()).toBe(1);
      expect(otherAt()).toBe(1);
      expect(h.active()).toBe(other);
    },
  );

  it.each(WAYS)('the tab is closed: none goes, with %s', async (_name, go) => {
    const { h, tab, other, otherAt } = walked();
    type();
    go();
    act(() => {
      h.store.close(tab);
    });
    await later();

    expect(h.ids()).toEqual([other]);
    expect(otherAt()).toBe(1);
  });

  it.each(WAYS)('the tab goes somewhere else: it stays there, with %s', async (_name, go) => {
    const { h, tab, at } = walked();
    type();
    go();
    act(() => {
      h.store.navigate(tab, cloudPage('epsilon'));
    });
    await later();

    expect(at()).toBe(3);
  });

  it.each(WAYS)('they go back again: two pages for two, with %s', async (_name, go) => {
    const { at } = walked();
    type();
    go();
    go();
    expect(at()).toBe(2);
    await later();

    expect(at()).toBe(0);
  });

  it('they go back in the tab that they went to: each goes one page', async () => {
    const { h, other, at, otherAt } = walked();
    type();
    KEY();
    act(() => {
      h.store.activate(other);
    });
    KEY();
    await later();

    expect(at()).toBe(1);
    expect(otherAt()).toBe(0);
  });
});
