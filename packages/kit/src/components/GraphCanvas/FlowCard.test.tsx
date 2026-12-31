import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules } from '../../../scripts/cssRules.ts';
import { contrastRatio } from '../../../tokens/contrast.ts';
import { THEME_DEFINITIONS } from '../../../tokens/themes.ts';
import type { GraphSceneNode } from './engine';
import { groundProperties } from '../../theme/grounds';
import { FlowCard } from './FlowCard';
import { GraphChips } from './GraphChips';
import { flowDockBoxes, truncateMiddle } from './geometry';
import type { CanvasNode } from './types';

const name = 'checkout-reconciler-preview-4x7b2';
const box = { x0: -132, y0: 30, x1: 52, y1: 74 };
const icon = { glyph: 'box', src: undefined, mode: undefined, tone: undefined } as const;
const card: GraphSceneNode = {
  id: 'owner',
  form: 'card',
  box,
  x: -40,
  y: 52,
  radius: 15,
  centre: false,
  label: truncateMiddle(name, 18),
  fullLabel: name,
  sublabel: undefined,
  labelSide: 'right',
  labelled: true,
  kindLabel: 'Worker',
  scope: 'East',
  hue: 'purple',
  state: 'present',
  mark: undefined,
  dimmed: false,
  hiddenConnections: 0,
  icon,
};
const member = (index: number, activity?: CanvasNode['activity']): CanvasNode => ({
  id: `child-${String(index)}`,
  label: `Preview worker ${String(index)}`,
  kind: 'worker',
  step: 1,
  state: 'present',
  activity,
});

function folded(form: 'stack' | 'summary', members: readonly CanvasNode[]): GraphSceneNode {
  const label = form === 'stack' ? `${String(members.length)} members` : 'Regional pool';
  return {
    ...card,
    form,
    members,
    box: { ...box, y1: 94 },
    y: 62,
    label,
    fullLabel: label,
    state: 'group',
  };
}

describe('flow cards', () => {
  it('keeps the distinguishing suffix and the full spoken name when zoom drops detail', () => {
    const props = { node: { ...card, activity: 'attention' as const }, onImageError: vi.fn() };
    const { rerender } = render(<FlowCard {...props} zoom="full" />);
    const drawn = screen.getByRole('img', {
      name: /checkout-reconciler-preview-4x7b2.*Needs attention/,
    });
    const spoken = drawn.getAttribute('aria-label');
    const placement = drawn.getAttribute('style');
    expect(drawn.getAttribute('data-ov-tip')).toBe(name);
    expect(drawn.textContent).toMatch(/checkout.*….*4x7b2.*Worker.*East/u);
    rerender(<FlowCard {...props} zoom="compact" />);
    expect(drawn.textContent).toMatch(/….*4x7b2$/u);
    expect(drawn.querySelector('[data-ov-glyph="status-warning"]')).not.toBeNull();
    rerender(<FlowCard {...props} zoom="overview" />);
    // The block keeps only the glyph of its verdict.
    expect(drawn.textContent).toBe('');
    expect(drawn.querySelector('[data-ov-glyph="status-warning"]')).not.toBeNull();
    expect(drawn.getAttribute('aria-label')).toBe(spoken);
    expect(drawn.getAttribute('style')).toBe(placement);
  });

  it('counts the failures below a card up to 99 and says 99+ beyond, so that the pip stays narrow, with the whole number in its tip', () => {
    const failing = (count: number) => (
      <FlowCard
        node={{ ...card, failures: { role: 'error', count } }}
        zoom="full"
        onImageError={vi.fn()}
      />
    );
    const { container, rerender } = render(failing(99));
    const pip = () => container.querySelector('[data-ov-part="status-failures"]');
    expect(pip()?.textContent).toBe('99');
    rerender(failing(1234));
    expect(pip()?.textContent).toBe('99+');
    expect(pip()?.getAttribute('data-ov-tip')).toBe('1234 failures below (Error)');
  });

  it('keeps the comparison sign on a standalone pill even where the shared gap hides the clock', () => {
    const node: GraphSceneNode = {
      ...card,
      form: 'pill',
      box: { ...box, x1: -12, y1: 52 },
      x: -72,
      y: 41,
      label: truncateMiddle(name, 13),
      state: 'last-seen',
      mark: 'changed',
      activity: 'progress',
    };
    render(<FlowCard node={node} zoom="compact" inGap onImageError={vi.fn()} />);
    const pill = screen.getByRole('img', { name: /Last seen.*In progress.*Changed/ });
    expect(pill.textContent).toContain('≠');
    expect(pill.textContent).toContain('…x7b2');
    expect(pill.querySelector('[data-ov-glyph="clock"], [data-ov-icon-motion="spin"]')).toBeNull();
  });

  it('gives the squares two rows beside a status word, and shows the worst members first when not all fit', () => {
    const states = (count: number) =>
      Array.from({ length: count }, (_, index): CanvasNode => ({
        ...member(index),
        status:
          index >= count - 2
            ? { role: 'error', label: 'Error' }
            : { role: 'healthy', label: 'Healthy' },
      }));
    const squares = (members: readonly CanvasNode[]) => {
      const { container, unmount } = render(
        <FlowCard
          node={{
            ...folded('stack', members),
            rollup: { role: 'error', affected: 2, observed: members.length, total: members.length },
          }}
          zoom="full"
          onImageError={vi.fn()}
        />,
      );
      const ids = [...container.querySelectorAll('[data-ov-member]')].map((each) =>
        each.getAttribute('data-ov-member'),
      );
      const text = container.textContent;
      unmount();
      return { ids, text };
    };

    const child = (index: number) => `child-${String(index)}`;
    const all = squares(states(16));
    expect(all.ids).toEqual(Array.from({ length: 16 }, (_, index) => child(index)));
    const cut = squares(states(27));
    expect(cut.ids).toEqual([
      child(25),
      child(26),
      ...Array.from({ length: 14 }, (_, index) => child(index)),
    ]);
    expect(cut.text).toContain('+11');
    // An error is not hidden behind the members that only need a look.
    const mixed = squares(
      states(20).map((each, index) =>
        index < 18 ? { ...each, status: { role: 'attention', label: 'Degraded' } } : each,
      ),
    );
    expect(mixed.ids.slice(0, 3)).toEqual([child(18), child(19), child(0)]);
  });

  it('keeps the first 24 members in order, without treating an unreported state as healthy', () => {
    const members = Array.from({ length: 27 }, (_, i) =>
      member(i, i === 1 ? undefined : 'healthy'),
    );
    const { container } = render(
      <FlowCard node={folded('stack', members)} zoom="full" onImageError={vi.fn()} />,
    );
    const squares = [...container.querySelectorAll('[data-ov-member]')];
    expect(squares.map((each) => each.getAttribute('data-ov-member'))).toEqual(
      members.slice(0, 24).map((each) => each.id),
    );
    expect(squares.at(1)?.hasAttribute('data-ov-activity')).toBe(false);
    expect(screen.getByText('+3')).toBeTruthy();
    expect(screen.getByRole('img', { name: /Worker.*27 members/ })).toBeTruthy();
  });

  it('still names a stack and its verdict when the supplied kind and state are blank', () => {
    const node = {
      ...folded('stack', [member(0, 'progress'), member(1, 'healthy')]),
      kindLabel: '',
      stateLabel: ' ',
    };
    render(<FlowCard node={node} zoom="compact" onImageError={vi.fn()} />);
    const stack = screen.getByRole('img', { name: /2 members.*In progress/ });
    expect(stack.textContent).toContain('2 members');
  });

  it('rolls up the entire summary, separating failures from warnings and not inventing a verdict for missing data', () => {
    const members = Array.from({ length: 40 }, (_, i) => member(i));
    const { rerender } = render(
      <FlowCard node={folded('summary', members)} zoom="full" onImageError={vi.fn()} />,
    );
    const summary = screen.getByRole('img', { name: /Regional pool.*40 members/ });
    expect(summary.querySelector('[data-ov-status-glyph]')).toBeNull();
    expect(summary.textContent).not.toMatch(/healthy|failed/iu);
    const changed = [
      ...members.slice(0, 37),
      member(37, 'attention'),
      member(38, 'error'),
      member(39, 'error'),
    ];
    rerender(<FlowCard node={folded('summary', changed)} zoom="full" onImageError={vi.fn()} />);
    expect(summary.textContent).toContain('2 failed');
    expect(summary.getAttribute('aria-label')).toContain('3 of 40 not healthy');
    expect(summary.querySelector('[data-ov-glyph="status-error"]')).not.toBeNull();
  });

  it('keeps leaf targets separate from both the dock overflow and the owner’s hidden connections', () => {
    const docked = Array.from({ length: 5 }, (_, i) => member(i));
    const node = {
      ...card,
      hiddenConnections: 7,
      docked,
      dockedBoxes: flowDockBoxes(box, docked.length),
      dockedVisuals: docked
        .slice(0, 3)
        .map(() => ({ icon, hue: 'cyan' as const, kindLabel: 'Worker' })),
    };
    const { container, rerender } = render(
      <FlowCard node={node} zoom="full" onImageError={vi.fn()} />,
    );
    const leaves = [...container.querySelectorAll('[data-ov-docked]')];
    expect(leaves.map((leaf) => leaf.getAttribute('data-ov-id'))).toEqual([
      'child-0',
      'child-1',
      'child-2',
    ]);
    expect(leaves.at(2)?.getAttribute('data-ov-tip')).toBe('Preview worker 2');
    expect(screen.getByText('+2').getAttribute('data-ov-dock-more')).toBe('owner');
    expect(screen.getByText('+7').getAttribute('data-ov-expand')).toBe('owner');
    rerender(<FlowCard node={node} zoom="compact" onImageError={vi.fn()} />);
    expect(
      container.querySelector('[data-ov-form="pill"], [data-ov-dock-more], [data-ov-expand]'),
    ).toBeNull();
  });

  it('falls back from a failed mask, and removes the clock but not the last-seen state in a gap', () => {
    const node = {
      ...card,
      state: 'last-seen' as const,
      icon: { ...icon, src: '/art.svg', mode: 'mask' as const },
    };
    const onImageError = vi.fn();
    const { rerender } = render(<FlowCard node={node} zoom="full" onImageError={onImageError} />);
    const drawn = screen.getByRole('img', { name: /Last seen/ });
    expect(drawn.querySelector('[data-ov-glyph="clock"]')).not.toBeNull();
    fireEvent.error(drawn.querySelector('img')!);
    expect(onImageError).toHaveBeenCalledExactlyOnceWith('/art.svg');
    expect(drawn.querySelector('[data-ov-glyph="box"]')).not.toBeNull();
    rerender(<FlowCard node={node} zoom="full" inGap onImageError={onImageError} />);
    expect(drawn.querySelector('[data-ov-glyph="clock"]')).toBeNull();
    expect(drawn.getAttribute('aria-label')).toContain('Last seen');
  });
});

describe('what a card says at a glance', () => {
  const overview = (node: GraphSceneNode) =>
    render(<FlowCard node={node} zoom="overview" onImageError={vi.fn()} />).container.querySelector(
      '[data-ov-id]',
    )!;

  it('fills a block of the overview only by a verdict, and marks a failing or attention one with its glyph', () => {
    for (const [change, tone, glyph] of [
      [{}, null, null],
      [{ activity: 'healthy' }, 'healthy', null],
      [{ status: { role: 'running', label: 'Running' } }, null, null],
      [{ activity: 'attention' }, 'attention', 'status-warning'],
      [
        { activity: 'healthy', status: { role: 'error', label: 'Crashed' } },
        'error',
        'status-error',
      ],
    ] as const) {
      const block = overview({ ...card, ...change });
      expect(block.getAttribute('data-ov-tone')).toBe(tone);
      expect(
        block
          .querySelector('[data-ov-part="alarm"] [data-ov-glyph]')
          ?.getAttribute('data-ov-glyph') ?? null,
      ).toBe(glyph);
    }
  });

  it('puts the reason first on the second line and leaves the sublabel last', () => {
    const { container } = render(
      <FlowCard
        node={{
          ...card,
          reason: 'Restarting · 14 restarts',
          sublabel: 'shop',
          fullSublabel: 'shop',
        }}
        zoom="full"
        onImageError={vi.fn()}
      />,
    );
    expect(container.textContent).toContain('Restarting · 14 restarts · Worker · East · shop');
    expect(
      screen.getByRole('img', { name: /Restarting · 14 restarts · Worker · East · shop/ }),
    ).toBeTruthy();
  });

  it('says a reason once where the card already says it, on the line and aloud', () => {
    const { container } = render(
      <FlowCard
        node={{ ...card, reason: 'Last known · 3/3 ready', stateLabel: 'Last known · 3/3 ready' }}
        zoom="full"
        onImageError={vi.fn()}
      />,
    );
    expect(
      screen.getByRole('img').getAttribute('aria-label')!.split('Last known · 3/3 ready'),
    ).toHaveLength(2);
    expect(container.textContent).toContain('Last known · 3/3 ready');
  });

  it('keeps the name of a drawn frame aloud and leaves it off the line', () => {
    const { container } = render(
      <FlowCard node={card} framed zoom="full" onImageError={vi.fn()} />,
    );
    expect(container.textContent).not.toContain('East');
    expect(screen.getByRole('img', { name: /East/ })).toBeTruthy();
  });

  it('says how many of the affected are of how many, and how many were observed when not all were', () => {
    const node = (affected: number, observed: number) => ({
      ...folded('stack', [member(0), member(1)]),
      rollup: {
        role: affected === 0 ? ('healthy' as const) : ('error' as const),
        affected,
        observed,
        total: 12,
      },
    });
    const { container, rerender } = render(
      <FlowCard node={node(3, 12)} zoom="full" onImageError={vi.fn()} />,
    );
    const count = () => container.querySelector('[data-ov-part="status-rollup"]')!;
    expect(count().textContent).toBe('3 of 12');
    expect(count().querySelector('[data-ov-glyph="eye-off"]')).toBeNull();
    rerender(<FlowCard node={node(0, 3)} zoom="full" onImageError={vi.fn()} />);
    // The total and a mark that not all were seen: the words would cut the stack's name and status.
    expect(count().textContent).toBe('12');
    expect(count().querySelector('[data-ov-glyph="eye-off"]')).not.toBeNull();
    expect(count().getAttribute('data-ov-tip')).toBe('0 of 12 not healthy, 3 of 12 observed');
    expect(screen.getByRole('img', { name: /3 of 12 observed/ })).toBeTruthy();
  });

  it('claims no health for a stack whose members do not all have that verdict', () => {
    render(
      <FlowCard
        node={{
          ...folded('stack', [member(0), member(1)]),
          rollup: { affected: 0, observed: 3, total: 5 },
        }}
        zoom="full"
        onImageError={vi.fn()}
      />,
    );
    const stack = screen.getByRole('img', { name: /3 of 5 observed/ });
    expect(stack.getAttribute('aria-label')).not.toMatch(/healthy|problem/i);
    expect(stack.querySelector('[data-ov-part="status-rollup"]')!.textContent).toBe('5');
    expect(stack.querySelector('[data-ov-glyph="status-success"]')).toBeNull();
  });

  it('says a member’s reason in the tip of its square', () => {
    const { container } = render(
      <FlowCard
        node={folded('stack', [{ ...member(0, 'error'), reason: 'Cannot reach replica' }])}
        zoom="full"
        onImageError={vi.fn()}
      />,
    );
    expect(container.querySelector('[data-ov-member]')!.getAttribute('data-ov-tip')).toContain(
      'Cannot reach replica',
    );
  });

  it('counts a stack with nothing affected plainly, and otherwise names the number affected beside the glyph', () => {
    const node = (affected: number) => ({
      ...folded('stack', [member(0), member(1)]),
      rollup: {
        role: affected === 0 ? ('healthy' as const) : ('error' as const),
        affected,
        observed: 12,
        total: 12,
      },
    });
    const { container, rerender } = render(
      <FlowCard node={node(0)} zoom="full" onImageError={vi.fn()} />,
    );
    const count = () => container.querySelector('[data-ov-part="status-rollup"]')!;
    expect(count().textContent).toBe('12');
    expect(count().querySelector('[data-ov-glyph]')).toBeNull();
    expect(screen.getByRole('img', { name: /0 of 12 not healthy/ })).toBeTruthy();
    rerender(<FlowCard node={node(3)} zoom="full" onImageError={vi.fn()} />);
    expect(count().textContent).toBe('3 of 12');
    expect(count().querySelector('[data-ov-glyph="status-error"]')).not.toBeNull();
    expect(screen.getByRole('img', { name: /3 of 12 not healthy/ })).toBeTruthy();
  });

  it('says how many members of a stack are in progress, not only how many it holds', () => {
    const node = (observed: number) => ({
      ...folded('stack', [member(0), member(1)]),
      rollup: { role: 'progress' as const, affected: 0, moving: 1, observed, total: 13 },
    });
    const { container, rerender } = render(
      <FlowCard node={node(13)} zoom="full" onImageError={vi.fn()} />,
    );
    const count = () => container.querySelector('[data-ov-part="status-rollup"]')!;
    // Nothing beside the words: a count there cuts them, and the total alone reads as all of them.
    expect(container.textContent).toBe('WorkerIn progress, 1 of 13');
    expect(count()).toBeNull();
    expect(
      screen.getByRole('img', { name: /1 of 13 in progress/ }).getAttribute('aria-label'),
    ).not.toContain('not healthy');

    rerender(<FlowCard node={node(12)} zoom="full" onImageError={vi.fn()} />);
    expect(count().querySelector('[data-ov-glyph="eye-off"]')).not.toBeNull();
    expect(count().textContent).toBe('');

    rerender(<FlowCard node={node(12)} zoom="compact" onImageError={vi.fn()} />);
    expect(count().textContent).toBe('1 of 13');
    expect(count().getAttribute('data-ov-tip')).toBe('1 of 13 in progress, 12 of 13 observed');
  });

  it('says the kind and the place beside a status word only where they fit whole, and a reason also where it is cut', () => {
    const line = (label: string, more: Partial<GraphSceneNode> = {}) => {
      const { container, unmount } = render(
        <FlowCard
          node={{ ...card, reason: undefined, status: { role: 'attention', label }, ...more }}
          zoom="full"
          onImageError={vi.fn()}
        />,
      );
      const text = container.querySelector('[data-ov-line="true"]')?.textContent;
      unmount();
      return text;
    };

    expect(line('Paused')).toBe('Worker · East');
    expect(line('Restarting')).toBe('Worker');
    expect(line('Needs attention')).toBeUndefined();
    expect(line('Needs attention', { reason: 'Store unreachable' })).toBe(
      'Store unreachable · Worker · East',
    );
  });

  it('leaves the second line without a tip of its own when the card has a hover card', () => {
    const node: GraphSceneNode = {
      ...card,
      reason: 'Store unreachable',
      status: { role: 'error', label: 'Failed' },
    };
    const { container, rerender } = render(
      <FlowCard node={node} zoom="full" onImageError={vi.fn()} />,
    );
    const tips = () =>
      [
        ...container.querySelectorAll('[data-ov-part="status"], [data-ov-part="status"] ~ span'),
      ].map((each) => each.getAttribute('data-ov-tip'));
    expect(tips()).toEqual(['Failed', 'Store unreachable · Worker · East']);
    rerender(<FlowCard node={node} zoom="full" hover onImageError={vi.fn()} />);
    expect(tips()).toEqual([null, null]);
  });
});

describe('the tint of a state', () => {
  const css = readFileSync(path.join(import.meta.dirname, 'FlowCard.module.css'), 'utf8');
  const chipsCss = readFileSync(path.join(import.meta.dirname, 'GraphChips.module.css'), 'utf8');
  const declared = (sheet: string, wanted: string) =>
    cssRules(sheet).find(({ selector }) => selector === wanted)?.declarations ?? {};
  const states = ['attention', 'error'] as const;
  // What a rule paints with, followed through what the state's own rule says of it.
  const inkOf = (value: string | undefined, state: (typeof states)[number]) => {
    const own = /^var\((--_.*)\)$/.exec(value ?? '')?.[1];
    const paint =
      own === undefined ? value : declared(css, `.item[data-ov-status='${state}']`)[own];
    return paint?.replace(/^var\(--ov-(.*)\)$/, '$1') ?? '';
  };

  it.each(THEME_DEFINITIONS)(
    'has words that can be read in $id: the second line, a chip on its own fill, and the count after the chips',
    (theme) => {
      const high = theme.id.startsWith('high-contrast-');
      const least = high ? 7 : 4.5;
      // The inks and fills that the grounds of the theme decide stand before those of its own colors.
      const colors: Readonly<Record<string, string>> = {
        ...theme.colors,
        ...Object.fromEntries(groundProperties({ ...theme, contrast: high ? 'high' : 'normal' })),
      };
      const row = declared(css, ".item [data-ov-part='chips']").color;
      const ground = declared(css, ".item [data-ov-part='chips'] [data-ov-tone='neutral']")[
        'background-color'
      ];
      const low = states.flatMap((state) => {
        const tint = colors[`status-${state}-tint`] ?? '';
        const line = colors[inkOf('var(--_secondary)', state)] ?? '';
        const chip = colors[inkOf(row ?? 'var(--ov-fg-muted)', state)] ?? '';
        const more = colors[inkOf(declared(chipsCss, '.more').color ?? row, state)] ?? '';
        return Object.entries({
          line: contrastRatio(line, tint),
          chip: contrastRatio(
            chip,
            colors[inkOf(ground ?? 'var(--ov-fill-quiet)', state)] ?? '',
            tint,
          ),
          more: contrastRatio(more, tint),
        })
          .filter(([, ratio]) => ratio < least)
          .map(([part, ratio]) => `${state} ${part}: ${ratio.toFixed(2)}`);
      });
      expect(low).toEqual([]);
    },
  );

  it('gives a chip without a tone the ink of its line', () => {
    const { container } = render(
      <GraphChips
        chips={[
          { id: 'plain', text: 'web' },
          { id: 'toned', text: 'late', tone: 'warning' },
        ]}
        room={400}
      />,
    );
    expect(
      [...container.querySelectorAll('[data-ov-chip]')].map((chip) =>
        chip.getAttribute('data-ov-tone'),
      ),
    ).toEqual(['neutral', 'warning']);
  });
});
