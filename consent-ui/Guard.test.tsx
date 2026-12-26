import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ActionConfirm } from '../ui-next/consent/ActionConfirm';
import { ConsentPage } from './ConsentPage';

// What was on its way when the window came up, or came to the front again, answers nothing: yes and no are both dead until the window was seen, with the focus, for this long.
const GUARD_MS = 700;
const answerURL = '/__omniview_consent/answer';
const request = {
  id: 'question', sessionID: 'human-window', kind: 'window', stage: 'exact', effect: 'write', providerDeclared: true, incarnation: '',
  title: 'Restart Deployment grafana?', message: 'Its pods restart one by one.', label: 'Restart', credentialID: '', mcpName: 'restart_object',
  pluginName: 'Sample plugin', connectionName: 'Sample connection', argumentsJSON: '{}',
  target: { Provider: 'sample-plugin', Connection: 'connection-42', ResourceType: 'objects/v1', Object: 'grafana', Action: 'restart', Scope: null },
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function show(isFocused: boolean) {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
  vi.stubGlobal('jest', { advanceTimersByTime: vi.advanceTimersByTime.bind(vi) });
  const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(isFocused);
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(Response.json({ challenge: 'secret', request })).mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetch);
  render(<ConsentPage Confirm={ActionConfirm} />);
  const prompt = within(await screen.findByRole('alertdialog'));
  return {
    prompt,
    pass: async (ms: number) => act(async () => {
      vi.advanceTimersByTime(ms);
    }),
    turn: async (has: boolean) => act(async () => {
      focus.mockReturnValue(has);
      window.dispatchEvent(new Event(has ? 'focus' : 'blur'));
    }),
    answers: () => fetch.mock.calls.filter(([url]) => url === answerURL).map(([, init]) => (JSON.parse(init?.body as string) as { approved: boolean }).approved),
  };
}

type Shown = Awaited<ReturnType<typeof show>>;
const ways: ReadonlyArray<readonly [string, (shown: Shown) => void, boolean]> = [
  ['the command', ({ prompt }) => fireEvent.click(prompt.getByRole('button', { name: 'Restart' })), true],
  ['Cancel', ({ prompt }) => fireEvent.click(prompt.getByRole('button', { name: 'Cancel' })), false],
  ['Escape', () => fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' }), false],
];

it.each(ways)('takes no answer by %s until the window was in front for the guard', async (_, press, answer) => {
  const shown = await show(true);
  await shown.pass(GUARD_MS - 1);
  press(shown);
  await shown.pass(0);
  expect(shown.answers()).toEqual([]);
  await shown.pass(1);
  press(shown);
  await shown.pass(0);
  expect(shown.answers()).toEqual([answer]);
});

it.each(ways)('takes no answer by %s from the press that brings the window to the front, however long it stood behind', async (_, press, answer) => {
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
});

it.each(ways)('takes no answer by %s again until the guard is over when the window left the front and came back', async (_, press) => {
  const shown = await show(true);
  await shown.pass(5000);
  await shown.turn(false);
  await shown.turn(true);
  press(shown);
  await shown.pass(GUARD_MS - 1);
  expect(shown.answers()).toEqual([]);
});
