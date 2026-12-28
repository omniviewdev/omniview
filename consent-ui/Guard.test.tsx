import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, it, vi } from 'vitest';
import { ActionConfirm } from '../ui-next/consent/ActionConfirm';
import { ConsentPage } from './ConsentPage';

HTMLDialogElement.prototype.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

// What was on its way when the window came up, or came to the front again, answers nothing: yes and no are both dead until the window was seen, with the focus, for this long.
const GUARD_MS = 700;
const answerURL = '/__omniview_consent/answer';
const request = {
  id: 'question',
  sessionID: 'human-window',
  kind: 'window',
  stage: 'exact',
  effect: 'write',
  providerDeclared: true,
  incarnation: '',
  title: 'Restart Deployment grafana?',
  message: 'Its pods restart one by one.',
  label: 'Restart',
  credentialID: '',
  mcpName: 'restart_object',
  pluginName: 'Sample plugin',
  connectionName: 'Sample connection',
  argumentsJSON: '{}',
  target: {
    Provider: 'sample-plugin',
    Connection: 'connection-42',
    ResourceType: 'objects/v1',
    Object: 'grafana',
    Action: 'restart',
    Scope: null,
  },
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function show(
  isFocused: boolean,
  { asked = request }: { readonly asked?: Readonly<Record<string, unknown>> } = {},
) {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
  vi.stubGlobal('jest', { advanceTimersByTime: vi.advanceTimersByTime.bind(vi) });
  const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(isFocused);
  const fetch = vi
    .fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ challenge: 'secret', request: asked }))
    .mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetch);
  render(<ConsentPage Confirm={ActionConfirm} />);
  const prompt = within(await screen.findByRole('alertdialog'));
  return {
    prompt,
    focus,
    fetch,
    pass: async (ms: number) =>
      act(async () => {
        vi.advanceTimersByTime(ms);
      }),
    turn: async (has: boolean) =>
      act(async () => {
        focus.mockReturnValue(has);
        window.dispatchEvent(new Event(has ? 'focus' : 'blur'));
      }),
    answers: () =>
      fetch.mock.calls
        .filter(([url]) => url === answerURL)
        .map(([, init]) => (JSON.parse(init?.body as string) as { approved: boolean }).approved),
  };
}

type Shown = Awaited<ReturnType<typeof show>>;
const ways: ReadonlyArray<readonly [string, (shown: Shown) => void, boolean]> = [
  [
    'the command',
    ({ prompt }) => fireEvent.click(prompt.getByRole('button', { name: 'Restart' })),
    true,
  ],
  [
    'Cancel',
    ({ prompt }) => fireEvent.click(prompt.getByRole('button', { name: 'Cancel' })),
    false,
  ],
  [
    'Escape',
    () => fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' }),
    false,
  ],
];

it.each(ways)(
  'takes no answer by %s until the window was in front for the guard',
  async (_, press, answer) => {
    const shown = await show(true);
    await shown.pass(GUARD_MS - 1);
    press(shown);
    await shown.pass(0);
    expect(shown.answers()).toEqual([]);
    await shown.pass(1);
    press(shown);
    await shown.pass(0);
    expect(shown.answers()).toEqual([answer]);
  },
);

it.each(ways)(
  'takes no answer by %s from the press that brings the window to the front, however long it stood behind',
  async (_, press, answer) => {
    const shown = await show(false);
    await shown.pass(60_000);
    await shown.turn(true);
    press(shown);
    await shown.pass(GUARD_MS - 1);
    press(shown);
    await shown.pass(0);
    expect(shown.answers()).toEqual([]);
    await shown.pass(1);
    press(shown);
    await shown.pass(0);
    expect(shown.answers()).toEqual([answer]);
  },
);

// A window that was not made key, or a press by an assistive technology, which makes it key for nobody: the page never has the focus, and the guard never ends.
it.each(ways.slice(1))('takes a no by %s on a page that never got the focus', async (_, press) => {
  const shown = await show(false);
  await shown.pass(60_000);
  press(shown);
  await shown.pass(0);
  expect(shown.answers()).toEqual([false]);
});

// The page has the focus and was never told so: no event started the guard. A press finds out, and the guard runs from then on.
it.each(ways.slice(1))(
  'takes a no by %s at once on a focused page that no event told of its focus',
  async (_, press) => {
    const shown = await show(false);
    await shown.pass(GUARD_MS);
    shown.focus.mockReturnValue(true);
    await shown.pass(60_000);
    press(shown);
    await shown.pass(0);
    expect(shown.answers()).toEqual([false]);
  },
);

it('starts the guard at a press that finds the page focused, and takes the yes after it', async () => {
  const shown = await show(false);
  await shown.pass(GUARD_MS);
  shown.focus.mockReturnValue(true);
  await shown.pass(60_000);
  const press = () => fireEvent.click(shown.prompt.getByRole('button', { name: 'Restart' }));
  press();
  await shown.pass(GUARD_MS - 1);
  press();
  await shown.pass(0);
  expect(shown.answers()).toEqual([]);
  await shown.pass(1);
  press();
  await shown.pass(0);
  expect(shown.answers()).toEqual([true]);
});

it('says beside Cancel to wait, as it does beside the command, while the guard runs', async () => {
  const shown = await show(true);
  const cancel = shown.prompt.getByRole('button', { name: 'Cancel' });
  expect(cancel).toHaveAttribute('aria-disabled', 'true');
  expect(cancel).toHaveAccessibleDescription('Wait a moment to enable Cancel');
  await shown.pass(GUARD_MS);
  expect(cancel).not.toHaveAttribute('aria-disabled');
});

// The host takes no answer as its window appears. A no it refused says so, as one the page holds back does, and the next press after that counts.
it('says to wait beside Cancel when the host took no answer yet, and takes the press after', async () => {
  const shown = await show(false);
  let early = 1;
  shown.fetch.mockImplementation(
    async (url) => new Response(null, { status: url === answerURL && early-- > 0 ? 425 : 204 }),
  );
  await shown.pass(GUARD_MS);
  const cancel = shown.prompt.getByRole('button', { name: 'Cancel' });
  fireEvent.click(cancel);
  await shown.pass(0);
  expect(cancel).toHaveAttribute('aria-disabled', 'true');
  expect(cancel).toHaveAccessibleDescription('Wait a moment to enable Cancel');
  await shown.pass(GUARD_MS - 1);
  fireEvent.click(cancel);
  await shown.pass(0);
  expect(shown.answers()).toEqual([false]);
  await shown.pass(1);
  expect(cancel).not.toHaveAttribute('aria-disabled');
  fireEvent.click(cancel);
  await shown.pass(0);
  expect(shown.answers()).toEqual([false, false]);
});

// The window takes the height of what the page draws, read after every commit: a wait that lasts a moment must draw nothing.
it('draws nothing for the wait, so that the window does not grow and shrink by it', async () => {
  const shown = await show(true);
  const drawn = () => {
    const page = document.body.cloneNode(true) as HTMLElement;
    for (const unseen of page.querySelectorAll('[hidden]')) {
      unseen.remove();
    }

    return page.textContent;
  };

  const held = drawn();
  expect(shown.prompt.getByRole('button', { name: 'Cancel' })).toHaveAccessibleDescription(
    'Wait a moment to enable Cancel',
  );
  await shown.pass(GUARD_MS);
  expect(shown.prompt.getByRole('button', { name: 'Cancel' })).not.toHaveAttribute('aria-disabled');
  expect(drawn()).toBe(held);
});

// The window is shown before the page is told of its focus: Cancel is grey from the first frame, not from one after it.
it('draws Cancel as waiting from the first frame, and lets it go where no focus comes', async () => {
  const shown = await show(false);
  const cancel = shown.prompt.getByRole('button', { name: 'Cancel' });
  expect(cancel).toHaveAttribute('aria-disabled', 'true');
  await shown.pass(GUARD_MS);
  expect(cancel).not.toHaveAttribute('aria-disabled');
});

it('takes no yes on a page that never got the focus', async () => {
  const shown = await show(false);
  await shown.pass(60_000);
  fireEvent.click(shown.prompt.getByRole('button', { name: 'Restart' }));
  await shown.pass(0);
  expect(shown.answers()).toEqual([]);
});

it.each(ways)(
  'takes no answer by %s again until the guard is over when the window left the front and came back',
  async (_, press) => {
    const shown = await show(true);
    await shown.pass(5000);
    await shown.turn(false);
    await shown.turn(true);
    press(shown);
    await shown.pass(GUARD_MS - 1);
    expect(shown.answers()).toEqual([]);
  },
);

it('keeps the question, and what changed of it, when the host takes no answer yet', async () => {
  const operation = (title: string) => ({ title, state: 'Running', plugin: 'Tools', where: '' });
  const end = {
    ...request,
    stage: 'end-operations',
    effect: 'destructive',
    providerDeclared: false,
    title: 'Quit and stop 2 running activities?',
    message: '',
    label: 'Stop and quit',
    operations: [operation('Upgrade web'), operation('Upgrade db')],
    alsoEnds: '',
    stopping: undefined,
  };
  const alive: Array<(response: Response) => void> = [],
    taken: Array<(response: Response) => void> = [];
  const waits = async (to: typeof alive) =>
    new Promise<Response>((resolve) => {
      to.push(resolve);
    });
  vi.stubGlobal(
    'fetch',
    vi.fn<typeof globalThis.fetch>(async (url) => {
      const path = url as string;
      return path.endsWith('/request')
        ? Response.json({ challenge: 'secret', request: end })
        : path.endsWith('/alive')
          ? waits(alive)
          : path === answerURL
            ? waits(taken)
            : new Response(null, { status: 204 });
    }),
  );
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
  render(<ConsentPage Confirm={ActionConfirm} />);
  const stop = await screen.findByRole('button', { name: 'Stop and quit' });
  await waitFor(
    () => {
      expect(stop).not.toHaveAttribute('aria-disabled');
      expect(alive).toHaveLength(1);
    },
    { timeout: 3000 },
  );
  fireEvent.click(stop);
  await waitFor(() => {
    expect(taken).toHaveLength(1);
  });
  fireEvent.click(stop);
  expect(taken, 'one answer at a time').toHaveLength(1);
  await act(async () => {
    alive[0](
      Response.json({
        title: 'Quit and stop 3 running activities?',
        operations: [operation('Upgrade web'), operation('Upgrade db'), operation('Drain node')],
      }),
    );
  });
  await act(async () => {
    taken[0](new Response(null, { status: 425 }));
  });
  expect(
    screen.getByRole('heading', { name: 'Quit and stop 3 running activities?' }),
  ).toBeVisible();
  expect(screen.getByText('Drain node')).toBeVisible();
  expect(stop, 'one more: the wait begins anew').toHaveAttribute('aria-disabled', 'true');
  await waitFor(
    () => {
      expect(stop).not.toHaveAttribute('aria-disabled');
    },
    { timeout: 3000 },
  );
  fireEvent.click(stop);
  await waitFor(() => {
    expect(taken).toHaveLength(2);
  });
});

const homes: ReadonlyArray<readonly [string, Parameters<typeof show>[1], string, string, string]> =
  [
    ['the question', {}, 'Restart', 'button', 'Cancel'],
    [
      'a question with a name to type',
      { asked: { ...request, effect: 'destructive', typedName: 'grafana' } },
      'Restart',
      'textbox',
      'Type grafana to confirm',
    ],
  ];

// The app can bring the window to the front again while the person types in the app: the Space or the Enter of a word must not press the command that they had tabbed to before.
it.each(homes)(
  'goes back to the safe answer of %s when the window loses the focus',
  async (_, options, command, role, name) => {
    const shown = await show(true, options);
    const home = shown.prompt.getByRole(role, { name });
    if (role === 'textbox') {
      fireEvent.change(home, { target: { value: 'grafana' } });
    }

    await shown.pass(GUARD_MS);
    shown.prompt.getByRole('button', { name: command }).focus();
    await shown.turn(false);
    await shown.turn(true);
    await shown.pass(GUARD_MS);
    expect(home).toHaveFocus();
    await userEvent
      .setup({
        advanceTimers: (ms) => {
          vi.advanceTimersByTime(ms);
        },
      })
      .keyboard('{Enter}');
    await shown.pass(0);
    // A name that is typed whole is no yes, and a word that goes on is no no.
    expect(shown.answers()).toEqual(role === 'textbox' ? [] : [false]);
  },
);
