import { act, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import * as examples from './GraphCanvas.examples';

// The page of parts in the host draws every example of every part at once, and its tests look things up in all of it, so what one example costs is paid by the whole page. These tests hold the examples of this part to that:
// the large graphs are drawn when asked for, and the rest stay small.

const LARGE = [
  ['Fifty', 50],
  ['ThreeHundred', 300],
  ['Thousand', 1000],
] as const;

const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }));

describe('the examples of the graph canvas', () => {
  it('keeps the panel relationship beside the drawing after inspection in the list', () => {
    render(<examples.DashboardPanel />);
    press('Draw the dashboard panel');
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    fireEvent.click(screen.getByRole('button', { name: /^Runs on /u }));
    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    expect(screen.getByText('checkout-api runs on worker-02')).toBeTruthy();
  });

  it.each(LARGE)(
    '%s draws nothing until its button is pressed, and then draws every node',
    (name, count) => {
      const Example = examples[name];
      const { container } = render(<Example />);
      expect(container.querySelector('svg')).toBeNull();
      fireEvent.click(
        screen.getByRole('button', { name: `Draw ${count.toLocaleString('en-US')} nodes` }),
      );
      expect(container.querySelectorAll('svg g[data-ov-hue]')).toHaveLength(count);
    },
  );

  it('draws the full three-step neighbourhood only when requested', () => {
    const { container } = render(<examples.ThreeSteps />);
    expect(container.querySelector('svg')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Draw three steps' }));
    expect(container.querySelectorAll('svg g[data-ov-hue]')).toHaveLength(10);
    expect(container.querySelector('svg g[data-ov-step="3"] ellipse')).not.toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    expect(screen.getByRole('table').querySelectorAll('li[data-ov-direction="out"]')).toHaveLength(
      17,
    );
  });

  it('holds every example that is drawn at once to a few hundred elements, and all of them together to a few thousand', () => {
    const sizes: Record<string, number> = {};
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      sizes[name] = container.querySelectorAll('*').length;
      unmount();
    }

    expect(Math.max(...Object.values(sizes))).toBeLessThan(400);
    expect(Object.values(sizes).reduce((sum, size) => sum + size, 0)).toBeLessThan(2500);
  });

  it('changes detail on the same release and keeps the original names and selection in the list', () => {
    const { container } = render(<examples.FormsAndZoom />);
    const camera = () => container.querySelector('[data-ov-camera]')!;
    const canary = (id: string) =>
      camera().querySelector(`[data-ov-id="${id}"][data-ov-form="card"]`)!;
    expect(camera().getAttribute('data-ov-zoom')).toBe('full');
    expect(camera().querySelector('[data-ov-form="dot"][data-ov-id="logs"]')).not.toBeNull();
    expect(camera().querySelector('[data-ov-form="pill"][data-ov-id="entry"]')).not.toBeNull();
    expect(
      camera().querySelector('[data-ov-docked="checkout"][data-ov-id="flags"]'),
    ).not.toBeNull();
    expect(camera().querySelector('[data-ov-form="stack"]')).not.toBeNull();
    expect(camera().querySelector('[data-ov-form="summary"]')).not.toBeNull();
    const original = 'checkout-authorisation-canary-7d9f-x2kq';
    expect(canary('canary-a').textContent).toMatch(/….*m8tz/);
    expect(canary('canary-b').textContent).toMatch(/….*x2kq/);
    expect(canary('canary-b').getAttribute('data-ov-tip')).toBe(original);

    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
    expect(camera().getAttribute('data-ov-zoom')).toBe('compact');
    expect(canary('canary-a').textContent).toContain('m8tz');
    expect(camera().querySelector('[data-ov-id="flags"]')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Overview' }));
    expect(camera().getAttribute('data-ov-zoom')).toBe('overview');
    expect(canary('canary-a').textContent).not.toContain('m8tz');
    expect(canary('canary-b').getAttribute('aria-label')).toContain(original);

    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    const table = screen.getByRole('table');
    for (const name of ['flags', 'token', 'checkout-live-12', 'receipt-archive', original]) {
      expect(within(table).getByText(name)).toBeDefined();
    }

    fireEvent.click(within(table).getByText(original));
    expect(screen.getByRole('group', { name: 'Graph inspector' }).textContent).toContain(original);
    fireEvent.click(screen.getByRole('button', { name: 'Full' }));
    expect(camera().getAttribute('data-ov-zoom')).toBe('full');
    expect(canary('canary-b').getAttribute('data-ov-selected')).toBe('true');
  });

  it('centres a zoom preset in the drawing area, also when it is chosen from the list', () => {
    // The stage includes the tools and the reduction counts; the camera only has the drawing area between them.
    const size = (element: Element, stage: number, drawing: number) =>
      element.getAttribute('aria-roledescription') === 'graph' ? drawing : stage;
    const width = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (
      this: Element,
    ) {
      return size(this, 1000, 600);
    });
    const height = vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (
      this: Element,
    ) {
      return size(this, 900, 400);
    });
    try {
      const { container } = render(<examples.FormsAndZoom />);
      fireEvent.click(screen.getByRole('radio', { name: 'List' }));
      fireEvent.click(screen.getByRole('button', { name: /^Full/ }));
      expect(screen.getByRole('radio', { name: 'Graph', checked: true })).toBeDefined();
      expect(container.querySelector<HTMLElement>('[data-ov-camera]')!.style.transform).toBe(
        'matrix(1, 0, 0, 1, 0, -36)',
      );
    } finally {
      width.mockRestore();
      height.mockRestore();
    }
  });

  it('keeps the scenario, direction, fit and list available in a narrow pane without a second set of tools', () => {
    const width = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(360);
    const height = vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(440);
    try {
      render(<examples.SmartGraph />);
      const scenario = screen.getByRole('combobox', { name: 'Graph scenario' });
      expect(
        within(scenario)
          .getAllByRole('option')
          .map((item) => item.textContent),
      ).toEqual([
        'Dependency cycle',
        'Release tree',
        'Network path',
        'Grouping',
        'Cluster · 60',
        'Cluster · 250',
        'Release · 4,096',
      ]);
      expect(screen.queryByRole('button', { name: 'Zoom in' })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Zoom out' })).toBeNull();
      fireEvent.click(screen.getByRole('radio', { name: 'Down' }));
      fireEvent.change(scenario, { target: { value: 'release' } });
      expect(screen.getByRole('radio', { name: 'Down', checked: true })).toBeDefined();
      fireEvent.click(screen.getByRole('button', { name: 'Fit' }));
      fireEvent.click(screen.getByRole('radio', { name: 'List' }));
      expect(screen.getByRole('table').textContent).toContain('api-7d9f-x2kq');
      fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
      fireEvent.click(screen.getByRole('radio', { name: 'Right' }));
      expect(screen.getByRole('radio', { name: 'Right', checked: true })).toBeDefined();
    } finally {
      width.mockRestore();
      height.mockRestore();
    }
  });

  it('replaces one instance in its own place and reports its recovery on the selected account', () => {
    vi.useFakeTimers();
    try {
      const { container } = render(<examples.LiveChanges />);
      const camera = () => container.querySelector<HTMLElement>('[data-ov-camera]');
      const card = (id: string) =>
        camera()?.querySelector<HTMLElement>(`[data-ov-form="card"][data-ov-id="${id}"]`);
      const place = (id: string) => {
        const { style } = card(id)!;
        return [style.getPropertyValue('--_x'), style.getPropertyValue('--_y')];
      };

      expect(camera()).toBeNull();
      press('Activate');
      fireEvent.click(screen.getByRole('radio', { name: 'List' }));
      fireEvent.click(within(screen.getByRole('table')).getByText('Live account'));
      fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
      const inspector = screen.getByRole('group', { name: 'Graph inspector' });
      expect(inspector.textContent).toContain('3 of 3 ready');
      const departing = 'api-7d9f-m8tz';
      const survivor = 'api-7d9f-x2kq';
      const replacement = 'api-7d9f-b001';
      const slot = place(departing);
      const neighbour = place(survivor);
      expect(slot).not.toEqual(neighbour);
      const pose = camera()!.style.transform;

      press('Instance turns unready');
      expect(card(departing)?.getAttribute('data-ov-activity')).toBe('error');
      expect(inspector.textContent).toContain('2 of 3 ready');
      press('Replace instance');
      expect(card(departing)).toBeNull();
      expect(place(replacement)).toEqual(slot);
      expect(card(replacement)?.getAttribute('data-ov-activity')).toBe('progress');
      act(() => {
        vi.advanceTimersByTime(1500);
      });
      expect(card(replacement)?.getAttribute('data-ov-activity')).toBe('healthy');
      expect(place(survivor)).toEqual(neighbour);
      expect(camera()!.style.transform).toBe(pose);
      expect(card('live')?.getAttribute('data-ov-selected')).toBe('true');
      expect(inspector.textContent).toContain('3 of 3 ready');

      press('Reset');
      expect(card(replacement)).toBeNull();
      expect(place(departing)).toEqual(slot);
      expect(card('live')?.hasAttribute('data-ov-selected')).toBe(false);
      press('Replace instance');
      expect(place(replacement)).toEqual(slot);
    } finally {
      vi.useRealTimers();
    }
  });

  it('lists every blocked arrival, keeps Fit separate from Tidy and preserves the selection on Re-arrange', () => {
    const { container } = render(<examples.LiveChanges />);
    const waiting = () => screen.queryByRole('button', { name: /^\+2 waiting/ });
    const ids = () =>
      Array.from(container.querySelectorAll('[data-ov-camera] [data-ov-form="card"]'), (card) =>
        card.getAttribute('data-ov-id'),
      ).sort();
    press('Activate');
    const initial = ids();
    press('Scale up');
    expect(ids()).toEqual([...initial, 'api-7d9f-b001'].sort());
    expect(waiting()).not.toBeNull();
    press('Fit');
    expect(waiting()).not.toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    const table = screen.getByRole('table');
    const all = [...initial, 'api-7d9f-b001', 'api-7d9f-b002', 'api-7d9f-b003'].sort();
    expect(
      Array.from(table.querySelectorAll('tbody tr'), (row) =>
        row.getAttribute('data-ov-id'),
      ).sort(),
    ).toEqual(all);
    for (const name of ['api-7d9f-b002', 'api-7d9f-b003']) {
      expect(within(table).getByText(name).closest('tr')?.textContent).toContain(
        'Waiting for space',
      );
    }

    fireEvent.click(within(table).getByText('api-7d9f-b003'));
    const inspector = screen.getByRole('group', { name: 'Graph inspector' });
    expect(inspector.textContent).toContain('api-7d9f-b003');
    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    press('Tidy');
    expect(waiting()).toBeNull();
    expect(ids()).toEqual(all);
    press('Re-arrange');
    expect(ids()).toEqual(all);
    expect(
      container
        .querySelector('[data-ov-form="card"][data-ov-selected]')
        ?.getAttribute('data-ov-id'),
    ).toBe('api-7d9f-b003');
    press('Reset');
    expect(ids()).toEqual(initial);
  });

  it('reschedules across hosts without reusing an identity or losing the other account', () => {
    render(<examples.LiveChanges />);
    press('Activate');
    press('Reschedule');
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    const table = screen.getByRole('table');
    expect(within(table).queryByText('api-7d9f-x2kq')).toBeNull();
    expect(within(table).getByText('api-7d9f-b001').closest('tr')?.textContent).toContain('host-c');
    fireEvent.click(within(table).getByText('Live account'));
    press('Remove instance');
    expect(screen.getByRole('group', { name: 'Graph inspector' }).textContent).toContain(
      '1 of 1 ready',
    );
    press('Reschedule');
    expect(within(table).getByText('api-7d9f-b002').closest('tr')?.textContent).toContain('host-b');
    expect(within(table).getByText('Standby account').closest('tr')?.textContent).toContain(
      '1 of 1 ready',
    );
  });

  it.each([375, 960])(
    'keeps both halves of Team Checkout and every closed Shop member reachable at %i px',
    (paneWidth) => {
      const width = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(paneWidth);
      const height = vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(440);
      try {
        render(<examples.SmartGraph />);
        fireEvent.change(screen.getByRole('combobox', { name: 'Graph scenario' }), {
          target: { value: 'grouping' },
        });
        if (paneWidth === 375) {
          fireEvent.click(screen.getByRole('radio', { name: 'Down' }));
        }

        const graph = () => screen.getByRole('group', { name: /^Grouping:/ });
        expect(
          [...graph().querySelectorAll('[data-ov-part="lane"] text')].map(
            (label) => label.textContent,
          ),
        ).toEqual(['Entry', 'Services', 'Stores']);
        for (const kind of ['scope', 'network']) {
          expect(
            graph().querySelector(`[data-ov-part="crossing"][data-ov-kind="${kind}"]`),
          ).not.toBeNull();
        }

        expect(graph().querySelector('[data-ov-form="stack"]')).not.toBeNull();
        expect(within(graph()).getAllByText('Team Checkout · 2 parts')).toHaveLength(2);

        fireEvent.click(screen.getByRole('button', { name: 'Boundaries' }));
        const choices = screen.getByRole('dialog', { name: 'Boundaries' });
        expect(within(choices).getAllByRole('checkbox', { checked: true })).toHaveLength(3);
        expect(
          within(choices).getByRole('checkbox', { name: 'East zone', checked: false }),
        ).toBeDefined();
        expect(
          within(choices).getByRole('checkbox', { name: 'Audit trail', checked: false }),
        ).toBeDefined();
        fireEvent.keyDown(choices, { key: 'Escape' });

        fireEvent.click(screen.getByRole('button', { name: 'Collapse Shop' }));
        expect(graph().querySelector('[data-ov-form="summary"]')?.textContent).toContain('Shop');
        expect(graph().querySelector('[data-ov-form="stack"]')).toBeNull();
        fireEvent.click(screen.getByRole('radio', { name: 'List' }));
        const table = screen.getByRole('table');
        const ids = [...table.querySelectorAll('tbody tr')].map((row) =>
          row.getAttribute('data-ov-id'),
        );
        expect(ids.sort()).toEqual([
          'cart',
          'checkout',
          'ledger-db',
          'orders-db-1',
          'orders-db-2',
          'orders-db-3',
          'orders-db-4',
          'payments',
        ]);
        const store = within(table).getByText('orders-db-4').closest('tr')!;
        for (const name of ['Shop', 'Stores', 'Store access', 'East zone']) {
          expect(store.textContent).toContain(name);
        }

        fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
        fireEvent.click(screen.getByRole('button', { name: 'Expand Shop' }));
        expect(graph().querySelector('[data-ov-form="stack"]')).not.toBeNull();
        expect(within(graph()).getAllByText('Team Checkout · 2 parts')).toHaveLength(2);
      } finally {
        width.mockRestore();
        height.mockRestore();
      }
    },
  );

  it.each(['Right', 'Down'])(
    'draws the grouping example with and without its boundaries on the same places, flowing %s',
    (direction) => {
      const width = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(960);
      const height = vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(440);
      try {
        render(<examples.SmartGraph />);
        fireEvent.change(screen.getByRole('combobox', { name: 'Graph scenario' }), {
          target: { value: 'grouping' },
        });
        fireEvent.click(screen.getByRole('radio', { name: direction }));
        const graph = screen.getByRole('group', { name: /^Grouping:/ });
        // Every card and every frame: where it is and how big it is.
        const places = () => [
          ...[...graph.querySelectorAll<HTMLElement>('[data-ov-form]')].map((card) => [
            card.dataset.ovId,
            card.style.getPropertyValue('--_x'),
            card.style.getPropertyValue('--_y'),
            card.style.getPropertyValue('--_width'),
          ]),
          ...[...graph.querySelectorAll('[data-ov-part="group"] rect')].map((rect) => [
            rect.getAttribute('x'),
            rect.getAttribute('y'),
            rect.getAttribute('width'),
            rect.getAttribute('height'),
          ]),
          ...[...graph.querySelectorAll('[data-ov-part="lane"] rect')].map((rect) => [
            rect.getAttribute('x'),
            rect.getAttribute('y'),
            rect.getAttribute('width'),
            rect.getAttribute('height'),
          ]),
        ];
        const outlines = () => graph.querySelectorAll('[data-ov-part="boundary"]').length;
        const with3 = places();
        expect(with3.length).toBeGreaterThan(8);
        expect(outlines()).toBeGreaterThan(0);

        fireEvent.click(screen.getByRole('button', { name: 'Boundaries' }));
        const choices = screen.getByRole('dialog', { name: 'Boundaries' });
        for (const checkbox of within(choices).getAllByRole('checkbox', { checked: true })) {
          fireEvent.click(checkbox);
        }

        expect(outlines()).toBe(0);
        expect(places()).toEqual(with3);
      } finally {
        width.mockRestore();
        height.mockRestore();
      }
    },
  );

  it('the host engine draws rounded branches, a curve and straight lines from the same connections', () => {
    const { container } = render(<examples.HostEngine />);
    fireEvent.click(screen.getByRole('button', { name: 'Draw the host engine' }));
    const surface = container.querySelector('[data-ov-engine="host-svg"]')!;
    expect(surface.querySelector('[data-ov-path="elbow"][d*="Q"]')).not.toBeNull();
    expect(surface.querySelector('[data-ov-path="curve"]')?.getAttribute('d')).toMatch(/^M.*C/);
    expect(surface.querySelector('[data-ov-id="runs"] polygon')).toBeNull();
    expect(
      surface.querySelector('[data-ov-id="sends"] polygon')?.getAttribute('points')?.split(' '),
    ).toHaveLength(3);
    expect(
      surface.querySelector('[data-ov-id="checks"][data-ov-strength="weak"] polygon'),
    ).not.toBeNull();
    expect(surface.querySelector('text[data-ov-id="checks"]')?.textContent).toBe('checks');
    expect(surface.textContent).not.toContain('sends');
    expect(surface.textContent).toContain('checkout');

    const app = surface.querySelector('[data-ov-id="app"] rect[data-ov-body]')!;
    const east = surface.querySelector('[data-ov-id="east"] rect[data-ov-body]')!;
    const sourceFace = Number(app.getAttribute('x')) + Number(app.getAttribute('width'));
    expect(
      surface.querySelector('[data-ov-id="sends"] path')?.getAttribute('d')?.split(',')[0],
    ).toBe(`M${sourceFace}`);
    expect(
      surface.querySelector('[data-ov-id="sends"] polygon')?.getAttribute('points')?.split(',')[0],
    ).toBe(east.getAttribute('x'));

    fireEvent.click(screen.getByRole('radio', { name: 'Rings' }));
    expect(container.querySelector('[data-ov-engine="host-svg"] ellipse')).not.toBeNull();
    expect(
      container.querySelector(
        '[data-ov-engine="host-svg"] [data-ov-id="app"] circle[data-ov-body]',
      ),
    ).not.toBeNull();
    expect(container.querySelector('[data-ov-engine="host-svg"] rect[data-ov-body]')).toBeNull();
    const lines = container.querySelectorAll('[data-ov-engine="host-svg"] [data-ov-path]');
    expect(lines).toHaveLength(4);
    for (const line of lines) {
      expect(line.getAttribute('data-ov-path')).toBe('straight');
      expect(line.getAttribute('d')).toMatch(/^M[^CQ]+L[^CQ]+$/);
    }
  });

  it('the host drawing follows the camera, keyboard focus and selection across a round trip through the list', () => {
    const { container, unmount } = render(<examples.HostEngine />);
    fireEvent.click(screen.getByRole('button', { name: 'Draw the host engine' }));
    const graph = screen.getByRole('group', { name: 'Checkout connections' });
    const svg = graph.querySelector('[data-ov-engine="host-svg"] svg')!;
    const camera = svg.querySelector('g')!;
    const before = camera.getAttribute('transform');
    fireEvent.keyDown(graph, { key: '+', ctrlKey: true });
    expect(camera.getAttribute('transform')).not.toBe(before);

    fireEvent.keyDown(graph, { key: 'Home' });
    expect(graph.querySelector('[data-ov-id="app"][data-ov-focused]')).not.toBeNull();
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(graph.querySelector('[data-ov-id="app"][data-ov-selected]')).not.toBeNull();
    fireEvent.keyDown(graph, { key: 'c' });
    const focused = graph.querySelector('[data-ov-focused] [data-ov-path]')?.parentElement;
    expect(focused).toBeDefined();
    expect(svg.querySelector('path:not([data-ov-path])')?.getAttribute('d')).toBe(
      focused?.querySelector('[data-ov-path]')?.getAttribute('d'),
    );
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(focused?.getAttribute('data-ov-picked')).toBe('true');

    fireEvent.keyDown(graph, { key: 'l' });
    const table = screen.getByRole('table');
    expect(table.textContent).toContain('checks');
    expect(table.querySelectorAll('li button[aria-pressed="true"]')).toHaveLength(2);
    expect(container.querySelector('[data-ov-engine]')).toBeNull();
    expect(svg.parentNode).toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    expect(
      container.querySelector('[data-ov-engine] g[data-ov-picked]')?.getAttribute('data-ov-id'),
    ).toBe(focused?.getAttribute('data-ov-id'));
    const restored = container.querySelector('[data-ov-engine="host-svg"] svg')!;
    unmount();
    expect(restored.parentNode).toBeNull();
  });

  it('Activity keeps the key still and shows the recorded state when looking back after an update', () => {
    const { container } = render(<examples.Activity />);
    fireEvent.click(screen.getByRole('button', { name: 'Draw node activity' }));
    fireEvent.click(screen.getByRole('button', { name: 'Key' }));
    expect(container.querySelector('[data-ov-part="activity-arc"][data-ov-spin]')).not.toBeNull();
    const key = screen.getByRole('group', { name: 'Key' });
    expect(key.querySelector('[data-ov-part="activity-arc"]')?.hasAttribute('data-ov-spin')).toBe(
      false,
    );
    expect(key.querySelectorAll('[data-ov-part="activity-badge"]')).toHaveLength(3);
    fireEvent.click(screen.getByRole('button', { name: 'Finish update' }));
    expect(screen.getByText('Up to date')).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: 'Show snapshot' }));
    expect(screen.getByText('Updating')).toBeDefined();
    expect(container.querySelector('[data-ov-part="activity-arc"][data-ov-spin]')).toBeNull();
    expect(container.querySelector('[data-ov-part="activity-change"]')).toBeNull();
  });

  describe('LiveStatus', () => {
    const draw = () => {
      const view = render(<examples.LiveStatus />);
      fireEvent.click(screen.getByRole('button', { name: 'Draw the live status gallery' }));
      return view;
    };

    const roster = () => within(screen.getByRole('group', { name: 'Status roles' }));
    const inspector = () => screen.getByRole('group', { name: 'Graph inspector' });
    const places = (container: HTMLElement) =>
      Object.fromEntries(
        [...container.querySelectorAll('svg g[data-ov-hue]')].map((shape) => [
          shape.getAttribute('data-ov-id') ?? '',
          shape.getAttribute('transform'),
        ]),
      );

    it('starts with live status off: all seven roles are named, and the graph draws no status and no count', () => {
      const { container } = draw();
      expect(screen.getByRole('switch', { name: 'Live status' }).getAttribute('aria-checked')).toBe(
        'false',
      );
      expect(
        screen.getByText('Live status is off. The graph draws only what was recorded.'),
      ).toBeDefined();
      expect(
        [
          'Healthy',
          'Running',
          'In progress',
          'Needs attention',
          'Error',
          'Stopped',
          'Information',
        ].map((word) => roster().getByText(word).textContent),
      ).toHaveLength(7);
      expect(container.querySelector('[data-ov-part="status"][data-ov-role]')).toBeNull();
      expect(container.querySelector('[data-ov-part="status-rollup"]')).toBeNull();
      expect(
        screen.getByRole('button', { name: 'Update status' }).getAttribute('aria-disabled'),
      ).toBe('true');
    });

    it('draws every role, a word with no role and the roll-up of the stack, and nothing for what was not read nor for a folded group with members of no known role', () => {
      const { container } = draw();
      fireEvent.click(screen.getByRole('switch', { name: 'Live status' }));
      const camera = container.querySelector('[data-ov-camera]')!;
      const named = (name: RegExp) => within(camera as HTMLElement).getByRole('img', { name });
      expect(named(/HTTPS.*Listening \(Running\)/)).toBeDefined();
      expect(named(/checkout-api.*Degraded \(Needs attention\)/)).toBeDefined();
      expect(named(/Cannot start \(Error\)/)).toBeDefined();
      expect(named(/Ready \(Healthy\)/)).toBeDefined();
      expect(named(/order-cache.*Scaled to zero \(Stopped\)/)).toBeDefined();
      expect(named(/order-queue.*Reconciling/).getAttribute('aria-label')).not.toContain(
        'Reconciling (',
      );
      expect(
        camera.querySelector(
          '[data-ov-docked][data-ov-id="flags"] [data-ov-part="status"][data-ov-role="info"]',
        ),
      ).not.toBeNull();
      expect(
        camera.querySelector('[data-ov-docked][data-ov-id="token"] [data-ov-part="status"]'),
      ).toBeNull();
      expect(
        camera.querySelector('[data-ov-form="stack"] [data-ov-part="status-word"]')?.textContent,
      ).toMatch(/^In progress, \d+ of \d+$/);
      expect(
        camera.querySelector('[data-ov-form="summary"] [data-ov-part="status-rollup"]'),
      ).toBeNull();
      expect(roster().getByText('Healthy 12')).toBeDefined();
      expect(roster().getByText('Information 1')).toBeDefined();
      expect(container.querySelector('[data-ov-spin]')).toBeNull();
    });

    it('updates only the status: nothing moves, the recorded words stay and the live word changes', () => {
      const { container } = draw();
      fireEvent.click(screen.getByRole('switch', { name: 'Live status' }));
      const before = places(container);
      const camera = container.querySelector('[data-ov-camera]')!;
      const zoom = camera.getAttribute('data-ov-zoom');
      fireEvent.click(screen.getByRole('radio', { name: 'List' }));
      fireEvent.click(
        within(screen.getByRole('table')).getByText('checkout-authorisation-canary-7d9f-x2kq'),
      );
      expect(inspector().textContent).toContain(
        'Recorded · Instance · Canary · West · Failed to start',
      );
      expect(inspector().textContent).toContain('Cannot start');

      fireEvent.click(screen.getByRole('button', { name: 'Update status' }));
      expect(screen.getByText('Read at 14:04. The recorded facts did not change.')).toBeDefined();
      expect(inspector().textContent).toContain(
        'Recorded · Instance · Canary · West · Failed to start',
      );
      expect(inspector().textContent).toContain('Restarting');
      expect(inspector().textContent).not.toContain('Cannot start');

      fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
      expect(places(container)).toEqual(before);
      expect(container.querySelector('[data-ov-camera]')?.getAttribute('data-ov-zoom')).toBe(zoom);
    });

    it('says a resource that was not read is not read, and turns the live words off with the switch', () => {
      draw();
      fireEvent.click(screen.getByRole('switch', { name: 'Live status' }));
      fireEvent.click(screen.getByRole('radio', { name: 'List' }));
      fireEvent.click(within(screen.getByRole('table')).getByText('token'));
      expect(inspector().textContent).toContain('Live · not read');
      fireEvent.click(screen.getByRole('switch', { name: 'Live status' }));
      expect(inspector().textContent).toContain('Live · off');
      expect(roster().getByText('Error')).toBeDefined();
    });

    it('changes the zoom without motion and keeps the recorded and the live word of a resource in the list', () => {
      const { container } = draw();
      fireEvent.click(screen.getByRole('switch', { name: 'Live status' }));
      const camera = () => container.querySelector('[data-ov-camera]')!;
      for (const [name, zoom] of [
        ['Compact', 'compact'],
        ['Overview', 'overview'],
        ['Full', 'full'],
      ] as const) {
        fireEvent.click(screen.getByRole('button', { name }));
        expect(camera().getAttribute('data-ov-zoom')).toBe(zoom);
        expect(container.querySelector('[data-ov-spin]')).toBeNull();
      }

      fireEvent.click(screen.getByRole('radio', { name: 'List' }));
      expect(
        within(screen.getByRole('table')).getByRole('cell', {
          name: 'Failed to start · Cannot start (Error)',
        }),
      ).toBeDefined();
    });
  });

  it('GrowsInPlace adds and removes instances, and the ones that stay do not move', () => {
    const { container } = render(<examples.GrowsInPlace />);
    const places = (): Record<string, string | null> =>
      Object.fromEntries(
        [...container.querySelectorAll('svg g[data-ov-hue]')].map((shape) => [
          shape.getAttribute('data-ov-id') ?? '',
          shape.getAttribute('transform'),
        ]),
      );
    const before = places();
    expect(before).not.toHaveProperty('i6');

    fireEvent.click(screen.getByRole('button', { name: 'Add an instance' }));
    const added = places();
    expect(added).toHaveProperty('i6');
    for (const [id, place] of Object.entries(before)) {
      expect(added[id], id).toBe(place);
    }

    fireEvent.click(screen.getByRole('button', { name: 'Remove an instance' }));
    const removed = places();
    expect(removed).not.toHaveProperty('i0');
    for (const [id, place] of Object.entries(removed)) {
      expect(added[id], id).toBe(place);
    }
  });
});
