// @vitest-environment jsdom
import { Button } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ProblemPanel } from './ProblemPanel';

afterEach(cleanup);

const FACTS = [
  { label: 'Reported as', value: 'Access denied' },
  { label: 'Sign-in', value: 'token '.repeat(80).trim() },
];

describe('ProblemPanel', () => {
  it('says the problem in a title of one line and a sentence, beside what to do', () => {
    const change = vi.fn();
    render(
      <ProblemPanel
        title="Main refused the sign-in"
        actions={<Button onClick={change}>Change sign-in</Button>}
      >
        Since 09:12 today.
      </ProblemPanel>,
    );
    expect(screen.getByText('Main refused the sign-in')).toBeTruthy();
    expect(screen.getByText('Since 09:12 today.')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Change sign-in' }));
    expect(change).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('button', { name: 'Details' })).toBeNull();
  });

  it('wraps the title, so that a long name never removes what is wrong, and isolates the name', () => {
    const name = 'المقاييس '.repeat(20).trim();
    const { container } = render(<ProblemPanel name={name} title="refused the sign-in" />);
    const title = container.querySelector('strong')!;
    expect(title.textContent).toBe(`${name} refused the sign-in`);
    expect(title.querySelector('bdi')?.textContent).toBe(name);
    expect(title.hasAttribute('data-ov-clip')).toBe(false);
  });

  it('holds the facts back until Details is pressed, each cut to one line', () => {
    render(<ProblemPanel title="Main refused the sign-in" facts={FACTS} />);
    expect(screen.queryByText('Access denied')).toBeNull();
    const details = screen.getByRole('button', { name: 'Details' });
    // WebKit leaves a button with no tabindex out of the Tab order.
    expect(details.getAttribute('tabindex')).toBe('0');
    fireEvent.click(details);
    expect(details.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByText('Reported as')).toBeTruthy();
    expect(screen.getByText('Access denied')).toBeTruthy();
    expect(screen.getByText(FACTS[1]?.value ?? '').hasAttribute('data-ov-clip')).toBe(true);
  });

  it('is a live region only when asked', () => {
    const { rerender } = render(<ProblemPanel title="Gone" />);
    expect(screen.queryByRole('alert')).toBeNull();
    rerender(<ProblemPanel title="Gone" live="alert" />);
    expect(screen.getByRole('alert').textContent).toBe('Gone');
  });

  it('shows the glyph of its tone, so the tint is never the only cue', () => {
    const { container, rerender } = render(<ProblemPanel title="Gone" />);
    expect(container.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('status-error');
    rerender(<ProblemPanel title="Off" tone="warning" />);
    expect(container.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('status-warning');
  });
});
