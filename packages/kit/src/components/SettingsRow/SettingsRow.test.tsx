import { fireEvent, render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { createMatcher } from '../Highlight';
import { TextInput } from '../TextInput';
import { SettingsRow } from './SettingsRow';
import * as examples from './SettingsRow.examples';

const control = <TextInput value="a" onValueChange={() => undefined} />;

describe('SettingsRow', () => {
  it('ties the label, the help and the control together through the field it composes', () => {
    render(
      <SettingsRow label="Font size" help="Size of the editor text.">
        {control}
      </SettingsRow>,
    );
    const input = screen.getByLabelText('Font size');
    expect(input.getAttribute('aria-describedby')).toContain(
      screen.getByText('Size of the editor text.').id,
    );
  });

  it('is aligned by default and stacked as a stacked field', () => {
    const { container, rerender } = render(<SettingsRow label="Name">{control}</SettingsRow>);
    const root = container.firstElementChild!;
    expect(root.getAttribute('data-ov-layout')).toBe('aligned');
    expect(
      container.querySelector('[data-ov-layout="aligned"]:not([data-ov-part="settings-row"])'),
    ).not.toBeNull();
    rerender(
      <SettingsRow label="Name" layout="stacked">
        {control}
      </SettingsRow>,
    );
    expect(container.querySelector('[data-ov-layout="stacked"]')).not.toBeNull();
  });

  it('holds the reset slot in every layout, modified or not, and fills it only when modified with a way back', () => {
    for (const layout of ['aligned', 'stacked'] as const) {
      const onReset = vi.fn();
      const { container, rerender, unmount } = render(
        <SettingsRow label="Name" layout={layout} onReset={onReset}>
          {control}
        </SettingsRow>,
      );
      expect(container.querySelectorAll('[data-ov-part="reset-slot"]').length, layout).toBe(1);
      expect(screen.queryByRole('button', { name: 'Reset Name' }), layout).toBeNull();
      rerender(
        <SettingsRow label="Name" layout={layout} modified>
          {control}
        </SettingsRow>,
      );
      expect(screen.queryByRole('button', { name: 'Reset Name' }), layout).toBeNull();
      rerender(
        <SettingsRow label="Name" layout={layout} modified onReset={onReset}>
          {control}
        </SettingsRow>,
      );
      // The glyph alone names nothing on screen: its name is also its tip.
      expect(
        screen.getByRole('button', { name: 'Reset Name' }).getAttribute('data-ov-tip'),
        layout,
      ).toBe('Reset Name');
      fireEvent.click(screen.getByRole('button', { name: 'Reset Name' }));
      expect(onReset, layout).toHaveBeenCalledTimes(1);
      unmount();
    }
  });

  it('reserves no lane or help space: a row with neither has none, a message adds one', () => {
    const { container, rerender } = render(<SettingsRow label="Name">{control}</SettingsRow>);
    expect(container.querySelector('[data-ov-part="lane"]')).toBeNull();
    expect(container.querySelector('[data-ov-part="help"]')).toBeNull();
    rerender(
      <SettingsRow label="Name" message={{ kind: 'error', text: 'Bad. Fix.' }}>
        {control}
      </SettingsRow>,
    );
    expect(container.querySelector('[data-ov-part="lane"]')).not.toBeNull();
  });

  it('marks a modified row for its start bar and an unmodified one not at all', () => {
    const { container, rerender } = render(<SettingsRow label="Name">{control}</SettingsRow>);
    const root = container.firstElementChild!;
    expect(root.hasAttribute('data-ov-modified')).toBe(false);
    rerender(
      <SettingsRow label="Name" modified>
        {control}
      </SettingsRow>,
    );
    expect(root.getAttribute('data-ov-modified')).toBe('true');
  });

  it('says its depth only when nested and draws its divider only when asked', () => {
    const { container, rerender } = render(<SettingsRow label="Name">{control}</SettingsRow>);
    const root = container.firstElementChild!;
    expect(root.hasAttribute('data-ov-depth')).toBe(false);
    expect(container.querySelector('hr')).toBeNull();
    rerender(
      <SettingsRow label="Name" depth={2} divider>
        {control}
      </SettingsRow>,
    );
    expect(root.getAttribute('data-ov-depth')).toBe('2');
    const line = container.querySelector('hr')!;
    expect(line.getAttribute('data-ov-bleed')).toBe('end');
    expect(line.getAttribute('data-ov-inset')).toBe('2');
  });

  it('says a message in the lane, and a restart as an info that a message outranks', () => {
    const { rerender } = render(
      <SettingsRow label="Name" restart="app">
        {control}
      </SettingsRow>,
    );
    expect(screen.getByText('Restart the app to apply.')).toBeDefined();
    rerender(
      <SettingsRow
        label="Name"
        restart="app"
        message={{ kind: 'error', text: 'Too long. Shorten it.' }}
      >
        {control}
      </SettingsRow>,
    );
    expect(screen.getByText('Too long. Shorten it.')).toBeDefined();
    expect(screen.queryByText('Restart the app to apply.')).toBeNull();
    rerender(
      <SettingsRow label="Name" restart="plugin">
        {control}
      </SettingsRow>,
    );
    expect(screen.getByText('Restart the plugin to apply.')).toBeDefined();
  });

  it('keeps the control focusable but inert and says why when it cannot change', () => {
    render(
      <SettingsRow label="Name" disabledReason="Managed by policy.">
        {control}
      </SettingsRow>,
    );
    expect(screen.getByLabelText('Name').getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByText('Managed by policy.')).toBeDefined();
  });

  it('marks the matches of a search in the label and the help', () => {
    const matcher = createMatcher('size');
    const { container } = render(
      <SettingsRow
        label="Font size"
        help="The size of text."
        matcher={'error' in matcher ? undefined : matcher}
      >
        {control}
      </SettingsRow>,
    );
    expect(Array.from(container.querySelectorAll('mark')).map((m) => m.textContent)).toEqual([
      'size',
      'size',
    ]);
    expect(screen.getByLabelText('Font size')).toBeDefined();
  });

  it('flags a row that a link just opened', () => {
    const { container } = render(
      <SettingsRow label="Name" flash>
        {control}
      </SettingsRow>,
    );
    expect(container.firstElementChild!.getAttribute('data-ov-flash')).toBe('true');
  });

  it('keeps props closed: only data-* reaches the root', () => {
    const loose: Record<string, unknown> = {
      className: 'x',
      style: { color: 'red' },
      'data-test': 'a',
    };
    const { container } = render(
      <SettingsRow label="Name" {...loose}>
        {control}
      </SettingsRow>,
    );
    const root = container.firstElementChild!;
    expect(root.className).not.toContain('x');
    expect(root.getAttribute('style')).toBeNull();
    expect(root.getAttribute('data-test')).toBe('a');
  });

  it('renders every example', () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelector('[data-ov-part="settings-row"]'), name).not.toBeNull();
      unmount();
    }
  });
});
