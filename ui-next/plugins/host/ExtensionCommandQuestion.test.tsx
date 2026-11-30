import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../shell/palette/testing';
import { ExtensionAuthority } from './extensionAuthority';
import { commandsOf, type CommandQuestion } from './extensionCommand';
import { ExtensionCommandQuestion } from './ExtensionCommandQuestion';

// The dialog of the question a command asks before it runs: the kit's own confirmation, drawn by the host with the words the offer declared, and the answer goes back to the record that asked. jsdom has no modal dialog (a stand-in opens the element) and lays nothing out (a stand-in gives a
// box to what a style sheet would draw, so that the dialog finds its first stop); what a modal does in a real engine, and where the focus starts there, is the kit's and the seam's (`extensions`, the destructive command).

const words: CommandQuestion = { title: 'Wipe the cache', message: 'Everything it holds is lost.', verb: 'Wipe', destructive: false, subject: { name: 'Wipe it', kind: 'From Peer plugin', meta: 'compile' } };

beforeAll(installDialog);
beforeEach(() => {
  vi.spyOn(Element.prototype, 'getClientRects').mockImplementation(function stub(this: Element) {
    return (this.closest('[hidden]') === null ? [{ width: 1, height: 1 }] : []) as unknown as DOMRectList;
  });
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** The dialog host over a window's record, and the answer of each question asked of it. */
function mounted() {
  const authority = new ExtensionAuthority();
  render(<ExtensionCommandQuestion authority={authority} />);
  const { ask } = commandsOf(authority);
  const lives = new AbortController();
  const answers: boolean[] = [];
  const open = (question: CommandQuestion = words) => {
    act(() => {
      void ask(question, lives.signal).then(answer => answers.push(answer));
    });
  };

  return { open, answers, lives, record: commandsOf(authority) };
}

const dialog = () => screen.getByRole('dialog');
const settled = async () => act(async () => Promise.resolve());

describe('the dialog of a command\'s question', () => {
  it('is named by the declared title and described by the declared words, names the item, who it is from and what it was chosen for, and answers yes to the verb', async () => {
    const w = mounted();
    w.open();
    const root = screen.getByRole('dialog', { name: 'Wipe the cache', description: 'Everything it holds is lost.' });
    expect(within(root).getByText('Wipe it').tagName).toBe('STRONG');
    expect(within(root).getByText('From Peer plugin · compile')).toBeVisible();
    fireEvent.click(within(root).getByRole('button', { name: 'Wipe' }));
    await settled();
    expect(w.answers).toEqual([true]);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  // The kit's own ConfirmDialog tests hold that Cancel, Close and Escape each ask to leave and that a danger tone starts the focus on Cancel: what is the host's is that a leave answers no, and the tone it draws the verb in.
  it('answers no, and goes away, when the person leaves', async () => {
    const w = mounted();
    w.open();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await settled();
    expect(w.answers).toEqual([false]);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it.each([[true, 'danger'], [false, 'neutral']] as const)('draws the verb of a question that is destructive: %s in the %s tone', (destructive, tone) => {
    mounted().open({ ...words, destructive });
    expect(screen.getByRole('button', { name: 'Wipe' })).toHaveAttribute('data-ov-tone', tone);
  });

  it('is a new dialog for a new question, even when one takes the place of another in the same moment, so that nothing of the first stays in it', () => {
    const w = mounted();
    w.open();
    const first = dialog();
    act(() => {
      w.record.question.cancel();
      void w.record.ask({ ...words, title: 'Wipe the logs' }, w.lives.signal);
    });
    expect(screen.getByRole('dialog', { name: 'Wipe the logs' })).not.toBe(first);
  });
});
