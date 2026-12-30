import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ActionConfirm } from '../ui-next/consent/ActionConfirm';
import { ConsentPage } from './ConsentPage';

HTMLDialogElement.prototype.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

const question = {
  id: 'r',
  title: 'Quit and stop 2 running operations?',
  label: 'Stop and quit',
  message: '',
  effect: 'write',
  sessionID: 'r',
  credentialID: '',
  mcpName: '',
  pluginName: '',
  connectionName: '',
  argumentsJSON: '',
  incarnation: '',
  kind: 'window',
  providerDeclared: false,
  stage: 'end-operations',
  target: {
    Provider: '',
    Connection: '',
    ResourceType: '',
    Object: '',
    Action: 'end',
    Scope: null,
  },
  operations: [
    {
      title: 'Upgrade web',
      state: 'Running',
      plugin: 'Charts',
      where: 'orders',
      tile: { letters: 'OR', tone: 'teal' },
    },
    { title: 'Drain \u202enode-1', state: 'Starting', plugin: 'Charts' },
  ],
};

const answers: boolean[] = [];
const changes: Array<Record<string, unknown>> = [];
function ask(request: Record<string, unknown>) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      if (path.endsWith('/answer')) {
        answers.push((JSON.parse(init!.body as string) as { approved: boolean }).approved);
      }

      if (path.endsWith('/alive')) {
        const change = changes.shift();
        if (change !== undefined) {
          return Response.json(change);
        }

        // The host holds the answer back; the end of the page ends the call.
        return new Promise<Response>((_, reject) => {
          init?.signal?.addEventListener('abort', () => {
            reject(new Error('aborted'));
          });
        });
      }

      return path.endsWith('/request')
        ? Response.json({ request, challenge: 'c' })
        : new Response(null, { status: 204 });
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
}

// The question takes no answer until the window was in front for this long, and a little more.
const guarded = async () =>
  act(async () => {
    await new Promise((resolve) => {
      setTimeout(resolve, 800);
    });
  });

afterEach(() => {
  cleanup();
  answers.length = 0;
  changes.length = 0;
  vi.unstubAllGlobals();
});

describe('the question before an end', () => {
  it('goes back to the safe answer when the window loses the focus, and to nothing where there is none', async () => {
    ask(question);
    const stop = await screen.findByRole('button', { name: 'Stop and quit' });
    const keep = screen.getByRole('button', { name: 'Keep running' });
    await guarded();
    stop.focus();
    expect(stop).toHaveFocus();
    act(() => {
      window.dispatchEvent(new Event('blur'));
    });
    expect(keep).toHaveFocus();

    cleanup();
    ask({ ...question, stopping: true });
    const last = await screen.findByRole('button', { name: 'Stop and quit' });
    await guarded();
    last.focus();
    expect(last).toHaveFocus();
    act(() => {
      window.dispatchEvent(new Event('blur'));
    });
    expect(last).not.toHaveFocus();
  });

  it('asks about unsaved changes alone, and keeps editing by default', async () => {
    const { operations: _, ...rest } = question;
    ask({ ...rest, title: 'Discard the changes in web?', label: 'Discard', unsaved: true });
    expect(
      await screen.findByRole('heading', { name: 'Discard the changes in web?' }),
    ).toBeVisible();
    expect(screen.getByRole('button', { name: 'Keep editing' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Keep running' })).toBeNull();
    expect(screen.getByRole('button', { name: /Discard/ })).toBeVisible();
  });

  it('lists the tabs whose changes would be lost, each on a line of its own', async () => {
    ask({
      ...question,
      title: 'Quit, stop 2 running operations and discard the changes in 2 places?',
      unsaved: true,
      discards: ['web', 'ap\u202ei'],
    });
    expect(
      await screen.findByRole('heading', {
        name: 'Quit, stop 2 running operations and discard the changes in 2 places?',
      }),
    ).toBeVisible();
    expect(screen.getByText('web')).toBeVisible();
    expect(screen.getByText('ap⟦U+202E⟧i')).toBeVisible();
  });

  it('keeps asking about the unsaved changes once the operations ended', async () => {
    changes.push({ title: 'Quit and discard the changes in web?', operations: [] });
    ask({
      ...question,
      title: 'Quit, stop 2 running operations and discard the changes in web?',
      unsaved: true,
    });
    expect(
      await screen.findByRole('heading', { name: 'Quit and discard the changes in web?' }),
    ).toBeVisible();
    expect(screen.queryByText('Upgrade web')).toBeNull();
  });

  it('names the operations and starts on Keep running', async () => {
    ask(question);
    expect(await screen.findByRole('heading', { name: question.title })).toBeVisible();
    expect(screen.getByText('Upgrade web')).toBeVisible();
    // A sign that would turn the text of the row is shown as what it is.
    expect(screen.getByText('Drain ⟦U+202E⟧node-1')).toBeVisible();
    const keep = screen.getByRole('button', { name: 'Keep running' });
    await waitFor(() => {
      expect(keep).toHaveFocus();
    });
    await guarded();
    fireEvent.click(keep);
    await screen.findByText('Decision sent.');
    expect(answers).toEqual([false]);
  });

  it('says what else ends', async () => {
    ask({ ...question, alsoEnds: '2 terminals, 1 port forward' });
    expect(await screen.findByText('Also ends: 2 terminals, 1 port forward')).toBeVisible();
    cleanup();
    ask({
      ...question,
      title: 'Sign in again?',
      label: 'End and sign in',
      operations: [],
      alsoEnds: '2 terminals',
    });
    expect(await screen.findByText('Ends: 2 terminals')).toBeVisible();
  });

  it('says whose each operation is, on the name that the host has for the plugin', async () => {
    ask({
      ...question,
      title: 'Disable plugin “Tools\u202e” and stop 1 running operation?',
      operations: [
        {
          title: 'Omniview update, do not quit',
          state: 'Running',
          plugin: 'Tools',
          where: 'north',
        },
      ],
    });
    expect(await screen.findByText('Tools · north')).toBeVisible();
    expect(
      screen.getByRole('heading', {
        name: 'Disable plugin “Tools⟦U+202E⟧” and stop 1 running operation?',
      }),
    ).toBeVisible();
  });

  it('says that the connection which ends is production, and each connection that something runs on', async () => {
    const production = { word: 'Production', production: true };
    ask({
      ...question,
      connectionEnvironment: production,
      operations: [
        { ...question.operations[0], environment: production },
        {
          title: 'Copy',
          state: 'Running',
          plugin: 'Charts',
          where: 'gone',
          environment: production,
        },
        question.operations[1],
      ],
    });
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveAccessibleDescription('Production');
    expect(dialog.querySelectorAll('[data-shell-part="plate"]')).toHaveLength(3);
  });

  it('names the connection that ends beside its tile and its environment, and says that it is production once', async () => {
    const production = { word: 'Production', production: true };
    ask({
      ...question,
      connectionName: 'orders',
      connectionTile: { letters: 'OR', tone: 'teal' },
      connectionEnvironment: production,
      operations: [{ ...question.operations[0], environment: production }],
    });
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveAccessibleDescription('orders Production');
    expect(dialog.querySelectorAll('[data-shell-part="plate"]')).toHaveLength(1);
  });

  it.each([
    [
      'of another connection',
      { where: 'prod-cluster', environment: { word: 'Production', production: true } },
      undefined,
    ],
    [
      'of another connection that is production too',
      { where: 'prod-cluster', environment: { word: 'Production', production: true } },
      { word: 'Production', production: true },
    ],
    [
      'marked after the question opened',
      { where: 'orders', environment: { word: 'Production', production: true } },
      undefined,
    ],
    [
      'with a doubt that came later',
      { where: 'orders', environment: { word: 'Production', production: true, doubt: 'unread' } },
      { word: 'Production', production: true },
    ],
    [
      'of which the word is another after the cut',
      { where: 'orders', environment: { word: 'cluster…', whole: 'cluster-production' } },
      { word: 'cluster…', whole: 'cluster-sandbox' },
    ],
  ])('says the environment of an operation %s', async (_name, operation, environment) => {
    ask({
      ...question,
      connectionName: 'orders',
      connectionEnvironment: environment,
      operations: [{ ...question.operations[0], ...operation }],
    });
    const list = within(await screen.findByRole('alertdialog')).getByRole('list');
    expect(list.querySelectorAll('[data-shell-part="plate"]')).toHaveLength(1);
  });

  it('keeps an operation on its line: why its mark may not hold is in the tip', async () => {
    const doubted = { word: 'Production', production: true, doubt: 'unread' };
    ask({ ...question, operations: [{ ...question.operations[0], environment: doubted }] });
    const plate = (await screen.findByRole('alertdialog')).querySelector(
      '[data-shell-part="plate"]',
    );
    expect(plate).toHaveTextContent('Production?');
    expect(screen.queryByText('Cannot be read now')).toBeNull();
  });

  it('says a long word whole on the line of an operation too, for two that begin alike look the same where it is cut', async () => {
    const [cluster, sandbox] = [
      'customer-facing-cluster-production',
      'customer-facing-cluster-sandbox',
    ];
    ask({
      ...question,
      operations: [cluster, sandbox].map((whole) => ({
        ...question.operations[0],
        environment: { word: 'customer-facing-cluster…', whole },
      })),
    });
    const list = within(await screen.findByRole('alertdialog')).getByRole('list');
    const plates = [...list.querySelectorAll('[data-shell-part="plate"]')];
    expect(plates.map((plate) => plate.textContent)).toEqual([cluster, sandbox]);
    expect(plates.every((plate) => plate.hasAttribute('data-whole'))).toBe(true);
  });

  it('says in words why the mark of the connection which ends may not hold', async () => {
    ask({
      ...question,
      connectionEnvironment: { word: 'Production', production: true, doubt: 'unread' },
    });
    expect(await screen.findByRole('alertdialog')).toHaveAccessibleDescription(
      'Production? Cannot be read now',
    );
  });

  it('stops only by its command', async () => {
    ask(question);
    fireEvent.click(await screen.findByRole('button', { name: 'Stop and quit' }));
    expect(answers, 'the click of the press before').toEqual([]);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Stop and quit' })).toBeEnabled();
    });
    await guarded();
    fireEvent.click(screen.getByRole('button', { name: 'Stop and quit' }));
    await screen.findByText('Decision sent.');
    expect(answers).toEqual([true]);
  });

  it('follows the operations, and names a connection where the host does', async () => {
    changes.push({
      raise: true,
      title: 'Quit and stop 1 running operation?',
      operations: [{ title: 'Upgrade db', state: 'Running', plugin: 'Charts', where: 'north' }],
    });
    ask(question);
    expect(
      await screen.findByRole('heading', { name: 'Quit and stop 1 running operation?' }),
    ).toBeVisible();
    expect(screen.getByText('Upgrade db')).toBeVisible();
    expect(screen.getByText('Charts · north')).toBeVisible();
    expect(screen.queryByText('Upgrade web')).toBeNull();
  });

  it('offers no way back while the operations stop', async () => {
    ask({ ...question, title: 'Stopping 2 operations', label: 'Quit now', stopping: true });
    await screen.findByRole('button', { name: 'Quit now' });
    expect(screen.queryByRole('button', { name: 'Keep running' })).toBeNull();
  });

  it.each([
    [],
    undefined,
    [{ title: 'x', plugin: 'p' }],
    [{ title: 'x', state: 'Running' }],
    [{ title: 'x', state: 'Running', plugin: 'p', more: 1 }],
  ])('shows no question whose operations it cannot read: %j', async (operations) => {
    ask({ ...question, operations });
    expect(await screen.findByRole('alert')).toBeVisible();
  });
});

it('keeps everything running on Escape, and does nothing on it while the operations stop', async () => {
  ask({ ...question, stopping: true, label: 'Quit now' });
  await screen.findByRole('button', { name: 'Quit now' });
  fireEvent.keyDown(window, { key: 'Escape' });
  expect(answers).toEqual([]);
  cleanup();
  ask(question);
  // The page listens for Escape from an effect, which may not have run when the button is found: the focus comes from the same effects.
  const keep = await screen.findByRole('button', { name: 'Keep running' });
  await waitFor(() => {
    expect(keep).toHaveFocus();
  });
  await guarded();
  fireEvent.keyDown(window, { key: 'Escape' });
  await screen.findByText('Decision sent.');
  expect(answers).toEqual([false]);
});

it('keeps everything running by its button on a page that never got the focus', async () => {
  vi.spyOn(document, 'hasFocus').mockReturnValue(false);
  ask(question);
  const keep = await screen.findByRole('button', { name: 'Keep running' });
  // No focus comes, and the page lets its answer go after the first moment.
  await waitFor(
    () => {
      expect(keep).not.toHaveAttribute('aria-disabled');
    },
    { timeout: 3000 },
  );
  fireEvent.click(keep);
  await screen.findByText('Decision sent.');
  expect(answers).toEqual([false]);
});
