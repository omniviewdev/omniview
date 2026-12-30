import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { useSyncExternalStore } from 'react';
import { farNode, neighbourhood, node, stubNode } from '../../../graph/testing';
import { ConnectionNames } from '../../../shell/connections/connectionName';
import { link } from '../relationships/testing';
import { ActionDialog } from './ActionDialog';
import type { ActionDialog as Dialog } from './run';
import type { ActionItemV1 } from './types';

// The reads of the graph that the dialog makes: each is of one target, and answers when the test says.
const graph = vi.hoisted(() => ({
  answers: new Map<string, unknown>(),
  states: new Map<string, { readonly phase: string; readonly freshness: string }>(),
  heard: new Set<() => void>(),
}));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useGraphBinding: (
    binding:
      | {
          readonly request: {
            readonly target: { readonly reference: { readonly address: { readonly id: string } } };
          };
        }
      | undefined,
  ) => {
    const data = useSyncExternalStore(
      (heard) => {
        graph.heard.add(heard);
        return () => {
          graph.heard.delete(heard);
        };
      },
      () => graph.answers.get(binding?.request.target.reference.address.id ?? ''),
    );
    const said = graph.states.get(binding?.request.target.reference.address.id ?? '');
    return {
      data: data ?? undefined,
      state: said ?? {
        phase: data === undefined ? 'loading' : data === null ? 'failed' : 'ready',
        freshness: 'live',
      },
    };
  },
}));

const prototype = HTMLDialogElement.prototype as unknown as {
  showModal?: () => void;
  close?: () => void;
};

beforeAll(() => {
  prototype.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  prototype.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  graph.answers.clear();
  graph.states.clear();
});

const item = (id: string, zone = 'payments'): ActionItemV1 => ({
  descriptor: {
    id: 'delete',
    label: 'Delete',
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'destructive',
  },
  ref: {
    action: 'delete',
    target: {
      pluginID: 'acme',
      route: { connection: 'north-1f2e' },
      reference: {
        address: {
          provider: 'acme',
          authority: 'a',
          type: 'gadgets',
          scope: [{ dimension: 'zone', value: zone }],
          id,
        },
        incarnation: '1',
      },
    },
  },
});

function show(
  over: Partial<Extract<Dialog, { readonly kind: 'question' }>> = {},
  items: readonly ActionItemV1[] = [item('web')],
  client = new QueryClient(),
  many?: string,
) {
  const names = new ConnectionNames();
  names.learn('acme', 'north-1f2e', 'North lab');
  const answer = vi.fn();
  const dismiss = vi.fn();
  const dialog: Dialog = {
    id: 1,
    kind: 'question',
    about: {
      items,
      subject: undefined,
      many,
      deletes: over.mount === undefined ? undefined : true,
    },
    blocked: undefined,
    answer,
    dismiss,
    question: { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true },
    ...over,
  };
  render(
    <QueryClientProvider client={client}>
      <ActionDialog dialog={dialog} names={names} />
    </QueryClientProvider>,
  );
  return { answer, dismiss, verb: screen.getByRole('button', { name: dialog.question.label }) };
}

const words = () => screen.getByRole('dialog').textContent ?? '';

it('asks in one small dialog: the title, what goes with it, where it is, Cancel and the verb', () => {
  const { answer, dismiss, verb } = show({
    question: {
      id: 'q-1',
      title: 'Delete web?',
      label: 'Delete',
      destructive: true,
      dependents: '3 gadgets depend on it',
    },
  });
  expect(
    screen.getByRole('dialog', { name: 'Delete web?', description: /3 gadgets depend on it$/ }),
  ).toBeDefined();
  expect(words()).toContain('North lab');
  expect(words()).toContain('payments');
  expect(screen.queryByRole('textbox')).toBeNull();
  // Data is lost: the focus starts where Enter does no harm.
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }));
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, undefined);
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(dismiss).toHaveBeenCalledOnce();
});

it('starts on the verb where nothing is lost', () => {
  const { verb } = show({ question: { id: 'q-1', title: 'Restart web?', label: 'Restart' } });
  expect(document.activeElement).toBe(verb);
});

it('asks once for a batch: the first names, the rest counted', () => {
  show(
    { question: { id: 'q-1', title: 'Delete 30 gadgets?', label: 'Delete', destructive: true } },
    Array.from({ length: 30 }, (_, at) => item(`gadget-${String(at)}`)),
  );
  expect(screen.getAllByRole('listitem').map((row) => row.textContent)).toEqual([
    'gadget-0',
    'gadget-1',
    'gadget-2',
    'gadget-3',
    'gadget-4',
  ]);
  expect(words()).toContain('and 25 more');
  expect(words()).not.toContain('gadget-5');
});

it('asks for the name only where the host says so', () => {
  const { answer, verb } = show({
    question: {
      id: 'q-1',
      title: 'Delete payments?',
      label: 'Delete',
      destructive: true,
      typedName: 'payments',
    },
  });
  fireEvent.click(verb);
  expect(answer).not.toHaveBeenCalled();
  fireEvent.change(screen.getByRole('textbox', { name: 'Type payments to delete' }), {
    target: { value: 'payments' },
  });
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, 'payments');
});

it('says why it can no longer run, with its button off', () => {
  const { answer, verb } = show({ blocked: 'This page changed.' });
  expect(screen.getByRole('alert').textContent).toBe('This page changed.');
  fireEvent.click(verb);
  expect(answer).not.toHaveBeenCalled();
});

it('has its button off while the window is hidden', () => {
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  const { answer, verb } = show();
  const turn = (state: DocumentVisibilityState) => {
    visibility.mockReturnValue(state);
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
  };

  turn('hidden');
  expect(screen.getByRole('alert').textContent).toBe('This window is hidden.');
  fireEvent.click(verb);
  expect(answer).not.toHaveBeenCalled();
  turn('visible');
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, undefined);
});

it('lists the values the person did not enter, by their name', () => {
  show({
    question: {
      id: 'q-1',
      title: 'Set image?',
      label: 'Set',
      given: [{ name: 'image', value: 'registry/web:2', label: 'Image' }],
    },
  });
  expect(words()).toContain('Image');
  expect(words()).toContain('registry/web:2');
});

const catalog = (deletesContents: boolean) => {
  const client = new QueryClient();
  client.setQueryData(['acme', 'resource-v2', 'catalog', { connection: 'north-1f2e' }, 1], {
    types: [{ type: 'gadgets', displayName: 'Gadget', deletesContents }],
  });
  return client;
};

const reading = {
  reading: true,
  pressed: false,
  question: { id: '', title: '', label: 'Delete', destructive: true },
  mount: 'early',
} as const;

it('says what is deleted before the host has answered, from what the window holds, and keeps a line for what goes with it', () => {
  const { answer, verb } = show(reading, [item('web')], catalog(false));
  expect(
    screen.getByRole('dialog', {
      name: 'Delete Gadget web?',
      description: /This cannot be undone\.$/,
    }),
  ).toBeDefined();
  expect(screen.queryByRole('textbox')).toBeNull();
  expect(document.querySelector('[data-ov-dependents]')?.textContent).toBe(
    'Looking for what uses it…',
  );
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, undefined);
});

it("counts what is deleted with the plugin's own plural, before the host has asked and after", () => {
  const asked = {
    question: { id: 'q-1', title: 'Delete 2 Gadgets?', label: 'Delete', destructive: true },
    mount: 'early',
  } as const;
  for (const over of [reading, asked]) {
    show(over, [item('web'), item('api')], catalog(false), 'Gadgetry');
    expect(screen.getByRole('dialog', { name: 'Delete 2 Gadgetry?' })).toBeDefined();
    cleanup();
  }
});

it("counts what no page names a plural of as the host does, and keeps a title of the host's that says more", () => {
  show(reading, [item('web'), item('api')], catalog(false));
  expect(screen.getByRole('dialog', { name: 'Delete 2 Gadgets?' })).toBeDefined();
  cleanup();
  show(
    {
      question: {
        id: 'q-1',
        title: 'Changed since you were asked',
        label: 'Delete',
        destructive: true,
      },
      mount: 'early',
    },
    [item('web'), item('api')],
    catalog(false),
    'Gadgets',
  );
  expect(screen.getByRole('dialog', { name: 'Changed since you were asked' })).toBeDefined();
});

it('asks for the name at once of a type whose delete takes its contents', () => {
  const { answer, verb } = show(reading, [item('web')], catalog(true));
  fireEvent.change(screen.getByRole('textbox', { name: 'Type web to delete' }), {
    target: { value: 'web' },
  });
  fireEvent.click(verb);
  expect(answer).toHaveBeenCalledExactlyOnceWith(true, 'web');
});

it('shows a yes given early at work on the verb, and lets the person still leave', () => {
  const { dismiss, verb } = show({ ...reading, pressed: true }, [item('web')], catalog(false));
  expect(verb.getAttribute('aria-busy')).toBe('true');
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(dismiss).toHaveBeenCalledOnce();
});

it('says that something was not known at the press, and puts the focus back on Cancel', () => {
  show({
    notice: 'This was not known when you pressed Delete.',
    question: {
      id: 'q-1',
      title: 'Delete web?',
      label: 'Delete',
      destructive: true,
      dependents: '3 gadgets depend on it',
    },
    mount: 'early',
  });
  expect(screen.getAllByRole('status').map((said) => said.textContent)).toContain(
    'This was not known when you pressed Delete.',
  );
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }));
});

it("draws a warning of the host's as one", () => {
  show({
    question: {
      id: 'q-1',
      title: 'Delete web?',
      label: 'Delete',
      destructive: true,
      warning: 'A finalizer keeps it.',
    },
  });
  expect(screen.getByRole('alert').textContent).toBe('A finalizer keeps it.');
});

describe('who uses what a delete is of', () => {
  const catalog = () => {
    const client = new QueryClient();
    client.setQueryData(['acme', 'resource-v2', 'catalog', { connection: 'north-1f2e' }, 1], {
      types: [
        { type: 'gadgets', displayName: 'Gadget' },
        { type: 'widgets', displayName: 'Widget' },
      ],
    });
    return client;
  };

  /** The graph's answer about `id`: what uses it, by name. */
  const usedBy = (id: string, ...users: readonly string[]) =>
    neighbourhood(
      [node('gadgets', id, 0), ...users.map((name) => node('widgets', name, 1))],
      users.map((_, at) => link(at + 1, 0, 'uses')),
    );
  const say = (id: string, answer: unknown) => {
    act(() => {
      graph.answers.set(id, answer);
      for (const heard of graph.heard) {
        heard();
      }
    });
  };

  const early = {
    mount: 'early',
    reading: true,
    question: { id: '', title: '', label: 'Delete', destructive: true },
  } as const;
  const line = () => document.querySelector('[data-ov-dependents]')?.textContent;
  const used = () => screen.getByRole('button', { name: /^Used by/ });

  it('is looked for from the moment the dialog opens, and said when the read ends, a second later, on the same line', async () => {
    vi.useFakeTimers();
    setTimeout(() => {
      say('web', usedBy('web', 'api-2', 'api-1'));
    }, 1000);
    const { verb } = show(early, [item('web')], catalog());
    const held = document.querySelector('[data-ov-dependents]');
    expect(line()).toBe('Looking for what uses it…');
    await act(async () => vi.advanceTimersByTimeAsync(999));
    expect(line()).toBe('Looking for what uses it…');
    await act(async () => vi.advanceTimersByTimeAsync(1));
    expect(line()).toBe('Used by 2');
    expect(used().getAttribute('aria-label')).toBe('Used by 2: Widget api-1, Widget api-2');
    expect(used().getAttribute('data-ov-tip-side')).toBe('top');
    // The answer changes the line and nothing else: the same line, the same verb, as it was.
    expect(document.querySelector('[data-ov-dependents]')).toBe(held);
    expect(screen.getByRole('button', { name: 'Delete' })).toBe(verb);
  });

  it('is said at once where the window already holds the answer, beside what the host says goes with it', () => {
    graph.answers.set('web', usedBy('web', 'api-1'));
    show(
      {
        mount: 'early',
        question: {
          id: 'q-1',
          title: 'Delete web?',
          label: 'Delete',
          destructive: true,
          message: 'This is final.',
          dependents: '2 gadgets depend on it',
        },
      },
      [item('web')],
      catalog(),
    );
    expect(line()).toBe('2 gadgets depend on itUsed by 1');
  });

  // Beside a count of users, that the dependents are not known would read as a denial of it.
  it('stands alone where the host does not know the dependents, and leaves that said where no user is counted', () => {
    const question = {
      id: 'q-1',
      title: 'Delete web?',
      label: 'Delete',
      destructive: true,
      message: 'This is final.',
      dependents: 'Dependents not known.',
    };
    graph.answers.set('web', usedBy('web', 'api-1'));
    show({ mount: 'early', question }, [item('web')], catalog());
    expect(line()).toBe('Used by 1');
    cleanup();
    graph.answers.set('web', usedBy('web'));
    show({ mount: 'early', question }, [item('web')], catalog());
    expect(line()).toBe('Dependents not known.');
  });

  it('counts each user of a batch once', () => {
    graph.answers.set('web', usedBy('web', 'api-1', 'api-2'));
    graph.answers.set('api', usedBy('api', 'api-1'));
    show(early, [item('web'), item('api')], catalog());
    expect(used().textContent).toBe('Used by 2');
  });

  it('is at least what was read where a read ends short, and more is read than it names', () => {
    const users = Array.from({ length: 12 }, (_, i) => `api-${String(i).padStart(2, '0')}`);
    graph.answers.set('web', usedBy('web', ...users));
    graph.answers.set('api', null);
    show(early, [item('web'), item('api')], catalog());
    expect(used().textContent).toBe('Used by at least 12');
    expect(used().getAttribute('data-ov-tip')?.split('\n')).toEqual([
      ...users.slice(0, 10).map((name) => `Widget ${name}`),
      'and 2 more',
    ]);
  });

  it('is a whole count where a polled type was listed lately: its keys are known as of then', () => {
    graph.answers.set(
      'web',
      neighbourhood(
        [node('gadgets', 'web', 0), node('widgets', 'api-1', 1)],
        [link(1, 0, 'uses')],
        {
          indexing: [
            {
              plugin: 'acme',
              connection: 'north',
              type: 'sprockets',
              state: 'indexed',
              polled: true,
            },
          ],
        },
      ),
    );
    show(early, [item('web')], catalog());
    expect(used().textContent).toBe('Used by 1');
  });

  it('says nothing where nothing uses it, and that it is not known only where it is not', async () => {
    graph.answers.set('web', usedBy('web'));
    show(early, [item('web')], catalog());
    // The line keeps its place.
    expect(line()).toBe('\u00a0');
    cleanup();
    for (const short of [
      neighbourhood([node('gadgets', 'web', 0)], [], { partial: true }),
      neighbourhood(
        [node('gadgets', 'web', 0), stubNode('other', 'widgets', 1)],
        [link(1, 0, 'uses')],
      ),
      null,
    ]) {
      graph.answers.set('web', short);
      show(early, [item('web')], catalog());
      expect(line()).toBe('What uses it is not known.');
      cleanup();
    }

    vi.useFakeTimers();
    graph.answers.clear();
    show(early, [item('web')], catalog());
    await act(async () => vi.advanceTimersByTimeAsync(4999));
    expect(line()).toBe('Looking for what uses it…');
    await act(async () => vi.advanceTimersByTimeAsync(1));
    expect(line()).toBe('What uses it is not known.');
    // An answer that comes after all is still said.
    say('web', usedBy('web', 'api-1'));
    expect(line()).toBe('Used by 1');
  });

  it('says where users are that would read alike, keeps each name in the tip to one line, and draws no raw text', () => {
    const long = 'a-very-long-workload-name-of-a-team-3-7c9f4d6b8-2kq8d';
    graph.answers.set(
      'web',
      neighbourhood(
        [
          node('gadgets', 'web', 0),
          node('widgets', 'db', 1, 'live', [['zone', 'shop']]),
          node('widgets', 'db', 1, 'live', [['zone', 'test']]),
          node('widgets', long, 1),
          farNode('other', 'south', 'sprockets', 'x\u202egnp', 1),
        ],
        [link(1, 0, 'uses'), link(2, 0, 'uses'), link(3, 0, 'uses'), link(4, 0, 'uses')],
      ),
    );
    show(early, [item('web')], catalog());
    expect(used().getAttribute('aria-label')).toBe(
      `Used by 4: Widget ${long}, Widget db (shop), Widget db (test), x⟦U+202E⟧gnp`,
    );
    expect(used().getAttribute('data-ov-tip')?.split('\n')[0]).toBe(
      'Widget a-very-long-w…7c9f4d6b8-2kq8d',
    );
  });

  it.each([
    ['the read failed after its first answer', { phase: 'failed', freshness: 'stale' }],
    ['nothing keeps the answer current', { phase: 'ready', freshness: 'stale' }],
  ])('is at least what was read where %s', (_name, state) => {
    graph.answers.set('web', usedBy('web', 'api-1'));
    graph.states.set('web', state);
    show(early, [item('web')], catalog());
    expect(used().textContent).toBe('Used by at least 1');
  });

  it('is told to who listens as it changes', () => {
    show(early, [item('web')], catalog());
    expect(document.querySelector('[data-ov-dependents]')?.getAttribute('role')).toBe('status');
  });

  it('is said of the question that is asked again, as of the first', () => {
    graph.answers.set('web', usedBy('web', 'api-1'));
    show(
      {
        about: { items: [item('web')], subject: undefined, deletes: true },
        notice: 'This changed since you were asked.',
      },
      [item('web')],
      catalog(),
    );
    expect(used().textContent).toBe('Used by 1');
  });
});
