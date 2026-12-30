import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { ConnectionQuestion } from './ConnectionQuestion';
import { createQuestions } from './questions';
import { type Question } from '../../../shell/connections/contracts';

// The dialog of a question a verb on a connection asks (questions.ts): the kit's confirm dialog, and for a removal that may clear the history of the connection, the option as a checkbox that is unchecked until the person checks it, with
// what it deletes and that it cannot be undone under it. What the person chose goes back to the verb with the yes.

beforeAll(installDialog);
afterEach(cleanup);

const question: Question = {
  title: 'Remove connection',
  icon: 'trash',
  tone: 'danger',
  of: { plugin: 'acme', key: 'c', name: 'c' },
  subject: { name: 'north', kind: 'Connection' },
  message: 'Nothing it points to is changed.',
  confirmLabel: 'Remove',
  option: { label: 'Also clear its recorded history', detail: 'Deletes everything recorded in its history. This cannot be undone.' },
};

describe('ConnectionQuestion', () => {
  it('draws the option as an unchecked checkbox with its two lines, and the verb is told what the person left it at', async () => {
    const questions = createQuestions();
    render(<ConnectionQuestion questions={questions} />);
    const run = vi.fn(async (_checked: boolean) => ({ ok: true as const }));
    let answered: Promise<unknown> | undefined;
    act(() => {
      answered = questions.ask(question, run);
    });

    const dialog = await screen.findByRole('dialog', { name: 'Remove connection' });
    const box = within(dialog).getByRole('checkbox', { name: 'Also clear its recorded history' });
    expect(box).not.toBeChecked();
    expect(within(dialog).getByText('Deletes everything recorded in its history. This cannot be undone.')).toBeInTheDocument();

    fireEvent.click(box);
    expect(within(screen.getByRole('dialog')).getByRole('checkbox', { name: 'Also clear its recorded history' })).toBeChecked();
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Remove' }));

    await answered;
    expect(run).toHaveBeenCalledExactlyOnceWith(true);
  });

  it('draws the question as it always was when it has no option, and tells the verb nothing was checked off', async () => {
    const questions = createQuestions();
    render(<ConnectionQuestion questions={questions} />);
    const run = vi.fn(async (_checked: boolean) => ({ ok: true as const }));
    let answered: Promise<unknown> | undefined;
    act(() => {
      answered = questions.ask({ ...question, option: undefined }, run);
    });

    const dialog = await screen.findByRole('dialog', { name: 'Remove connection' });
    expect(within(dialog).queryByRole('checkbox')).toBeNull();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Remove' }));

    await answered;
    expect(run).toHaveBeenCalledTimes(1);
  });
});
