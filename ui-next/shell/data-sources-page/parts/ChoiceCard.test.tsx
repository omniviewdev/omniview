// @vitest-environment jsdom
import { RovingGroup } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ChoiceCard, type ChoiceCardProps } from './ChoiceCard';

afterEach(cleanup);

const card = (props: Partial<ChoiceCardProps> = {}): ChoiceCardProps => ({
  title: 'Prometheus',
  note: 'Grafana plugin',
  description: 'A metrics server you run.',
  icon: 'SiPrometheus',
  gives: [{ icon: 'chart-column', label: 'Metrics' }],
  onSelect: () => undefined,
  ...props,
});

const described = (element: HTMLElement) =>
  (element.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .map((id) => document.getElementById(id)?.textContent);

describe('ChoiceCard', () => {
  it('is a button named by its title, and described by whose it is, what it is and what it gives', () => {
    const select = vi.fn();
    render(<ChoiceCard {...card({ onSelect: select })} />);
    const button = screen.getByRole('button', { name: 'Prometheus' });
    expect(described(button)).toEqual(['Grafana plugin', 'A metrics server you run.', 'Metrics']);
    expect(button.hasAttribute('aria-pressed')).toBe(false);
    fireEvent.click(button);
    expect(select).toHaveBeenCalledTimes(1);
  });

  it('says it is chosen and draws a check, so that the choice is never a colour alone', () => {
    const { rerender } = render(<ChoiceCard {...card({ chosen: false })} />);
    const button = screen.getByRole('button');
    expect(button.getAttribute('aria-pressed')).toBe('false');
    expect(button.querySelector('[data-ov-glyph="check"]')).toBeNull();
    rerender(<ChoiceCard {...card({ chosen: true })} />);
    expect(button.getAttribute('aria-pressed')).toBe('true');
    expect(button.querySelector('[data-ov-glyph="check"]')).not.toBeNull();
  });

  it('says why it cannot be chosen in place of its description, and does nothing', () => {
    const select = vi.fn();
    render(<ChoiceCard {...card({ disabledReason: 'The plugin is off.', onSelect: select })} />);
    const button = screen.getByRole('button');
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(described(button)).toEqual(['Grafana plugin', 'The plugin is off.', 'Metrics']);
    fireEvent.click(button);
    expect(select).not.toHaveBeenCalled();
  });

  // The product's name is a claim: however long it is, whose claim it is keeps its own line.
  it("keeps the plugin's own name on a line that the product's name does not share", () => {
    render(<ChoiceCard {...card({ title: 'Grafana Cloud official source '.repeat(8) })} />);
    const note = screen.getByText('Grafana plugin');
    // A row of the card's column, as the description is, and not a neighbour of the title in one row.
    expect(note.parentElement).toBe(screen.getByText('A metrics server you run.').parentElement);
  });

  it('cuts the long text of a plugin with a tip, and keeps it whole for a screen reader', () => {
    const long = 'x'.repeat(400);
    render(<ChoiceCard {...card({ title: long, note: long, description: long })} />);
    expect(
      [...screen.getByRole('button').querySelectorAll('[data-ov-clip]')].filter(
        (element) => element.textContent === long,
      ),
    ).toHaveLength(3);
  });

  // WebKit leaves a button with no tabindex out of the Tab order.
  it('is a Tab stop of its own where it stands alone', () => {
    render(<ChoiceCard {...card()} />);
    expect(screen.getByRole('button').getAttribute('tabindex')).toBe('0');
  });

  it('shares one Tab stop with its neighbours in a group, at the chosen one', () => {
    render(
      <RovingGroup label="Type">
        <ChoiceCard {...card({ title: 'One', chosen: false })} />
        <ChoiceCard {...card({ title: 'Two', chosen: true })} />
      </RovingGroup>,
    );
    const [one, two] = screen.getAllByRole('button') as [HTMLElement, HTMLElement];
    expect([one.tabIndex, two.tabIndex]).toEqual([-1, 0]);
    two.focus();
    fireEvent.keyDown(two, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(one);
  });
});
