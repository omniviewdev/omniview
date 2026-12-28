import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { GraphHistoryGuide } from './GraphHistoryGuide';

// The page keeps its sentences off the page; the guide is where they are, for the person who asks: what recording is, how far a connection's access reaches, and what each mark of the older details means.

afterEach(cleanup);

describe('GraphHistoryGuide', () => {
  it('is an info mark and nothing else on the page: the sentences are drawn only once it is opened', () => {
    const { container } = render(<GraphHistoryGuide />);

    expect(screen.getByRole('button', { name: 'About resource history' })).toBeInTheDocument();
    expect(container.textContent).toBe('');
    expectNoProse(container);
  });

  it('says what recording is, that a connection is recorded and read only as far as its own access reaches, and what each mark of the older details means', () => {
    render(<GraphHistoryGuide />);

    fireEvent.click(screen.getByRole('button', { name: 'About resource history' }));

    const panel = document.querySelector<HTMLElement>('[data-ov-part="guide"]');
    expect(panel).not.toBeNull();
    const said = within(panel!);
    expect(
      said.getByText(
        /The host records how the resources of a connection and their relationships change while it is connected/,
      ),
    ).toBeInTheDocument();
    expect(
      said.getByText('In Chosen, nothing is recorded until you turn a connection on.'),
    ).toBeInTheDocument();
    // The two modes and every mark of the size limit: what the page draws as a name or a number is said here, with the thresholds it uses.
    expect(
      said.getByText(/^All: every connection is recorded while it is connected/),
    ).toBeInTheDocument();
    expect(said.getByText(/^Chosen: only the connections you turn on/)).toBeInTheDocument();
    for (const mark of ['Near limit:', 'At limit:', 'Over limit:', 'Resources:', 'Since:']) {
      expect(said.getByText(new RegExp(`^${mark}`)), mark).toBeInTheDocument();
    }

    expect(
      said.getByText(/^Connections that read the same cluster or account share one history/),
    ).toBeInTheDocument();
    expect(
      said.getByText(
        /recorded, and read, only as far as its own access reaches: a kind of resource it cannot read is left out\./,
      ),
    ).toBeInTheDocument();
    expect(
      said.getByText(
        /including what other connections to the same system recorded and what was recorded before its own access began\./,
      ),
    ).toBeInTheDocument();
    for (const state of [
      'Awaiting choice:',
      'Removing:',
      'Waiting:',
      'Paused:',
      'Removed:',
      'Removed, not compacted:',
      'Kept:',
      'Not known:',
      'Same history:',
      'Sensitive:',
      'No access:',
      'Can’t record:',
      'Removed connection:',
      // The clearing of a history: what is deleted while it goes on, what stopped it, what is left in the files, whom a choice is for, where the choice is made, and what a lost record may have lost.
      'Clearing:',
      'Clearing paused:',
      'Partly cleared:',
      'Cleared:',
      'Cleared, not compacted:',
      'Also clears for:',
      'More:',
      'Record lost:',
    ]) {
      expect(said.getByText(new RegExp(`^${state}`))).toBeInTheDocument();
    }

    expect(said.getByText(/Compacting gives it back to the disk\./)).toBeInTheDocument();
  });
});
