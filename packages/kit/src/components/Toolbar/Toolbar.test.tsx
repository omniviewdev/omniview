import { fireEvent, render, screen } from '@testing-library/react';
import type { ComponentType } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { Toolbar, ToolbarSeparator, ToolbarToggle } from './Toolbar';
import * as examples from './Toolbar.examples';

const noop = () => undefined;

function Lane() {
  return (
    <Toolbar
      label="Tools"
      start={
        <>
          <button type="button">One</button>
          <ToolbarSeparator />
          <ToolbarToggle label="Two" icon="search" pressed={false} onPressedChange={noop} />
        </>
      }
      end={<button type="button">Three</button>}
    />
  );
}

describe('Toolbar', () => {
  it('is a named horizontal toolbar with its end group after the start group', () => {
    render(<Lane />);
    const bar = screen.getByRole('toolbar', { name: 'Tools' });
    expect(bar.getAttribute('aria-orientation')).toBe('horizontal');
    expect(
      screen
        .getAllByRole('button')
        .map((button) => button.textContent || button.getAttribute('aria-label')),
    ).toEqual(['One', 'Two', 'Three']);
    expect(bar.querySelector('[data-ov-part="end"]')?.textContent).toBe('Three');
  });

  it('keeps every button a Tab stop', () => {
    render(<Lane />);
    expect(screen.getAllByRole('button').every((button) => button.tabIndex === 0)).toBe(true);
  });

  it('moves focus with the arrows, Home and End, wrapping at the ends', () => {
    render(<Lane />);
    const [one, two, three] = screen.getAllByRole('button') as [
      HTMLElement,
      HTMLElement,
      HTMLElement,
    ];
    one.focus();
    fireEvent.keyDown(one, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(two);
    fireEvent.keyDown(two, { key: 'End' });
    expect(document.activeElement).toBe(three);
    fireEvent.keyDown(three, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(one);
    fireEvent.keyDown(one, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(three);
    fireEvent.keyDown(three, { key: 'Home' });
    expect(document.activeElement).toBe(one);
  });

  it('leaves the arrows of a field inside it alone', () => {
    render(
      <Toolbar
        label="Tools"
        start={
          <>
            <button type="button">One</button>
            <input aria-label="Find" />
          </>
        }
      />,
    );
    const input = screen.getByRole('textbox');
    input.focus();
    expect(fireEvent.keyDown(input, { key: 'ArrowLeft' })).toBe(true);
    expect(document.activeElement).toBe(input);
  });

  it('draws the end group only when it has something in it', () => {
    const { container } = render(
      <Toolbar label="Tools" start={<button type="button">One</button>} />,
    );
    expect(container.querySelector('[data-ov-part="end"]')).toBeNull();
  });

  it('draws a vertical separator', () => {
    render(<Lane />);
    expect(screen.getByRole('separator').getAttribute('aria-orientation')).toBe('vertical');
  });

  it('passes data attributes through and takes no style', () => {
    const { container } = render(<Toolbar label="Tools" data-testid="bar" />);
    expect(screen.getByTestId('bar')).toBe(container.firstElementChild);
    expect(container.querySelector('[style], [title]')).toBeNull();
  });
});

describe('ToolbarToggle', () => {
  it('is a button with aria-pressed that asks for the opposite value on a press', () => {
    const onPressedChange = vi.fn();
    const { rerender } = render(
      <ToolbarToggle
        label="Show modified"
        icon="pencil"
        pressed={false}
        onPressedChange={onPressedChange}
      />,
    );
    const button = screen.getByRole('button', { name: 'Show modified' });
    expect(button.getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(button);
    expect(onPressedChange).toHaveBeenLastCalledWith(true);
    rerender(
      <ToolbarToggle
        label="Show modified"
        icon="pencil"
        pressed
        onPressedChange={onPressedChange}
      />,
    );
    expect(button.getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(button);
    expect(onPressedChange).toHaveBeenLastCalledWith(false);
  });

  it('keeps one fixed name and describes a count badge', () => {
    render(
      <ToolbarToggle
        label="Show conflicts"
        icon="triangle-alert"
        pressed={false}
        onPressedChange={noop}
        badge={1200}
      />,
    );
    const button = screen.getByRole('button', { name: 'Show conflicts' });
    expect(button.textContent).toContain('1,200');
    expect(button.getAttribute('aria-describedby')).toBeTruthy();
    expect(document.getElementById(button.getAttribute('aria-describedby')!)?.textContent).toBe(
      '1,200',
    );
  });

  it('draws a badge of zero as nothing, and a dot as a described mark', () => {
    const { container, rerender } = render(
      <ToolbarToggle label="Find" icon="search" pressed={false} onPressedChange={noop} badge={0} />,
    );
    expect(container.querySelector('[data-ov-part]')).toBeNull();
    expect(screen.getByRole('button').hasAttribute('aria-describedby')).toBe(false);
    rerender(
      <ToolbarToggle
        label="Find"
        icon="search"
        pressed={false}
        onPressedChange={noop}
        badge="dot"
      />,
    );
    expect(container.querySelector('[data-ov-part="dot"]')).not.toBeNull();
    const button = screen.getByRole('button');
    expect(document.getElementById(button.getAttribute('aria-describedby')!)?.textContent).toBe(
      'Active',
    );
  });

  it('takes the row target inside a compact toolbar and the control height inside a standard one', () => {
    render(
      <>
        <Toolbar
          label="Compact"
          size="compact"
          start={<ToolbarToggle label="A" icon="search" pressed={false} onPressedChange={noop} />}
        />
        <Toolbar
          label="Standard"
          start={<ToolbarToggle label="B" icon="search" pressed={false} onPressedChange={noop} />}
        />
      </>,
    );
    expect(screen.getByRole('button', { name: 'A' }).getAttribute('data-ov-size')).toBe('row');
    expect(screen.getByRole('button', { name: 'B' }).getAttribute('data-ov-size')).toBe('standard');
  });
});

describe('the examples of Toolbar', () => {
  const entries = Object.entries(examples) as Array<[string, ComponentType]>;

  it('has the standard and compact lanes and the pressed, count and dot states', () => {
    expect(entries.map(([name]) => name).sort()).toEqual(
      ['Compact', 'Default', 'TogglePressed', 'WithActiveDot', 'WithCountBadge'].sort(),
    );
  });

  for (const [name, Example] of entries) {
    it(`${name} renders its toolbar`, () => {
      render(<Example />);
      expect(screen.getByRole('toolbar', { name: 'Keymap actions' })).toBeDefined();
    });
  }
});
