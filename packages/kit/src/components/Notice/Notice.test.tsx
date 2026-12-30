import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { Notice, type NoticeProps } from './Notice';
import * as examples from './Notice.examples';

describe('Notice', () => {
  it('is plain content unless it is told to be a live region', () => {
    const { container, rerender } = render(<Notice>Saved.</Notice>);
    const root = container.firstElementChild as HTMLElement;
    expect(root.hasAttribute('role')).toBe(false);
    expect(root.textContent).toBe('Saved.');
    rerender(<Notice live="alert">Saved.</Notice>);
    expect(screen.getByRole('alert').textContent).toBe('Saved.');
    rerender(<Notice live="status">Saved.</Notice>);
    expect(screen.getByRole('status').textContent).toBe('Saved.');
  });

  it('draws the status glyph of its tone, info by default, hidden from assistive technology', () => {
    const { container, rerender } = render(<Notice>Saved.</Notice>);
    expect(container.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('status-info');
    for (const tone of ['success', 'warning', 'error'] as const) {
      rerender(<Notice tone={tone}>Saved.</Notice>);
      const glyph = container.querySelector('svg')!;
      expect(glyph.getAttribute('data-ov-glyph')).toBe(`status-${tone}`);
      expect(glyph.getAttribute('aria-hidden')).toBe('true');
    }
  });

  it('puts a bold title before the message and draws none without one', () => {
    const { container, rerender } = render(<Notice title="Not saved.">Check the name.</Notice>);
    expect(container.querySelector('strong')?.textContent).toBe('Not saved.');
    expect(container.querySelector('[data-ov-part="message"]')?.textContent).toBe(
      'Not saved. Check the name.',
    );
    rerender(<Notice title="">Check the name.</Notice>);
    expect(container.querySelector('strong')).toBeNull();
    expect(container.querySelector('[data-ov-part="message"]')?.textContent).toBe(
      'Check the name.',
    );
  });

  it('makes its message selectable, and its glyph and actions not', () => {
    const { container } = render(
      <Notice actions={<button type="button">Retry</button>}>Failed.</Notice>,
    );
    expect(
      container.querySelector('[data-ov-part="message"]')?.hasAttribute('data-ov-selectable'),
    ).toBe(true);
    expect(
      container.querySelector('[data-ov-part="actions"]')?.hasAttribute('data-ov-selectable'),
    ).toBe(false);
    expect(container.querySelector('svg')?.closest('[data-ov-selectable]')).toBeNull();
  });

  it('puts its actions after the message, as Tab stops, and draws no group without any', () => {
    const { container, rerender } = render(
      <Notice actions={<button type="button">Retry</button>}>Failed.</Notice>,
    );
    const actions = container.querySelector('[data-ov-part="actions"]')!;
    expect(container.firstElementChild?.lastElementChild).toBe(actions);
    expect(screen.getByRole('button', { name: 'Retry' }).tabIndex).toBe(0);
    rerender(<Notice>Failed.</Notice>);
    expect(container.querySelector('[data-ov-part="actions"]')).toBeNull();
  });

  it('holds back its details until the button before the commands opens them, and says which it is with aria-expanded', () => {
    const { container } = render(
      <Notice
        details={{ label: 'More', text: 'The rest of it.' }}
        actions={<button type="button">Retry</button>}
      >
        The start of it.
      </Notice>,
    );
    const more = screen.getByRole('button', { name: 'More' });
    expect(more.getAttribute('aria-expanded')).toBe('false');
    expect(more.hasAttribute('aria-controls')).toBe(false);
    expect(container.textContent).not.toContain('The rest of it.');
    // The disclosure comes before the commands the caller gave, and is a Tab stop like them.
    expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual([
      'More',
      'Retry',
    ]);
    expect(more.tabIndex).toBe(0);

    fireEvent.click(more);
    const details = container.querySelector('[data-ov-part="details"]')!;
    expect(details.textContent).toBe('The rest of it.');
    expect(more.getAttribute('aria-expanded')).toBe('true');
    expect(more.getAttribute('aria-controls')).toBe(details.id);
    // It is part of the message, which a screen reader reads from the notice.
    expect(container.querySelector('[data-ov-part="message"]')?.textContent).toBe(
      'The start of it.The rest of it.',
    );

    fireEvent.click(more);
    expect(container.querySelector('[data-ov-part="details"]')).toBeNull();
    expect(more.getAttribute('aria-expanded')).toBe('false');
  });

  it('lets the caller own whether the details are open, and starts open when asked', () => {
    const onOpenChange = vi.fn();
    const { container, rerender } = render(
      <Notice details={{ label: 'More', text: 'The rest of it.', open: false, onOpenChange }}>
        The start of it.
      </Notice>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(onOpenChange).toHaveBeenCalledWith(true);
    // The caller said it stays closed: it does.
    expect(container.querySelector('[data-ov-part="details"]')).toBeNull();
    rerender(
      <Notice details={{ label: 'More', text: 'The rest of it.', open: true, onOpenChange }}>
        The start of it.
      </Notice>,
    );
    expect(container.querySelector('[data-ov-part="details"]')?.textContent).toBe(
      'The rest of it.',
    );
    cleanup();
    const fresh = render(
      <Notice details={{ label: 'More', text: 'The rest of it.', defaultOpen: true }}>
        The start of it.
      </Notice>,
    );
    expect(fresh.container.querySelector('[data-ov-part="details"]')).not.toBeNull();
  });

  it('draws a close button after the commands that asks the caller to stop drawing the notice, and does not go away itself', () => {
    const onDismiss = vi.fn();
    const { container } = render(
      <Notice
        dismiss={{ label: 'Dismiss', onDismiss }}
        actions={<button type="button">Retry</button>}
      >
        Saved.
      </Notice>,
    );
    expect(
      screen
        .getAllByRole('button')
        .map((button) => button.getAttribute('aria-label') ?? button.textContent),
    ).toEqual(['Retry', 'Dismiss']);
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
    expect(container.querySelector('[data-ov-part="notice"]')).not.toBeNull();
  });

  it('draws its group of commands for details or a close button alone, and none for neither', () => {
    const { container, rerender } = render(
      <Notice details={{ label: 'More', text: 'x' }}>Saved.</Notice>,
    );
    expect(container.querySelector('[data-ov-part="actions"]')).not.toBeNull();
    rerender(<Notice dismiss={{ label: 'Dismiss', onDismiss: vi.fn() }}>Saved.</Notice>);
    expect(container.querySelector('[data-ov-part="actions"]')).not.toBeNull();
    rerender(<Notice>Saved.</Notice>);
    expect(container.querySelector('[data-ov-part="actions"]')).toBeNull();
  });

  it('has closed props: a string message, no className, no style', () => {
    // Types only: these are never rendered.
    // @ts-expect-error className is not a prop of a kit part
    const withClass: NoticeProps = { children: 'x', className: 'x' };
    // @ts-expect-error the message is text, not an element
    const element: NoticeProps = { children: <b>x</b> };
    // @ts-expect-error a tone is one of the four
    const tone: NoticeProps = { children: 'x', tone: 'muted' };
    expect([withClass, element, tone]).toHaveLength(3);
  });

  it('renders every example with a message and no title attribute', () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelector('[data-ov-part="message"]')?.textContent, name).not.toBe('');
      expect(container.querySelector('[title]'), name).toBeNull();
      unmount();
    }
  });
});

describe('a Notice with a description', () => {
  it('draws none of it: a screen reader reads it after the title, and it is not a tip, since a tip is a name', () => {
    const { container } = render(
      <Notice
        title="Dec 7, 20:02"
        description="This is a past state of the graph, not what is there now."
        actions={<button type="button">Back to live</button>}
      />,
    );
    const root = container.firstElementChild as HTMLElement;

    expect(
      root.textContent?.replace('This is a past state of the graph, not what is there now.', ''),
    ).toBe('Dec 7, 20:02Back to live');
    expect(root.hasAttribute('data-ov-tip')).toBe(false);
    const described = root.getAttribute('aria-describedby') ?? '';
    expect(document.getElementById(described)?.hasAttribute('hidden')).toBe(true);
    expect(document.getElementById(described)?.textContent).toBe(
      'This is a past state of the graph, not what is there now.',
    );
  });

  it('adds neither a tip nor a description when there is none', () => {
    const { container } = render(<Notice title="Read failed" />);
    const root = container.firstElementChild as HTMLElement;
    expect(root.hasAttribute('data-ov-tip')).toBe(false);
    expect(root.hasAttribute('aria-describedby')).toBe(false);
  });
});

describe('a Notice with a glyph of its own', () => {
  it('draws that glyph before the title in place of its tone’s, and keeps the tone', () => {
    const { container } = render(<Notice tone="warning" icon="eye-off" title="Dec 7, 20:02" />);
    const root = container.firstElementChild as HTMLElement;

    expect(root.getAttribute('data-ov-tone')).toBe('warning');
    expect(root.querySelector('svg[data-ov-glyph="eye-off"]')).not.toBeNull();
    expect(root.querySelector('svg[data-ov-glyph="status-warning"]')).toBeNull();
  });

  it('draws the tone’s own glyph when it has none of its own', () => {
    const { container } = render(<Notice tone="warning" title="Read failed" />);
    expect(
      (container.firstElementChild as HTMLElement).querySelector(
        'svg[data-ov-glyph="status-warning"]',
      ),
    ).not.toBeNull();
  });
});
