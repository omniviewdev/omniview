import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Workbench, type WorkbenchProps } from './Workbench';

let width = 1200;
let resized: () => void = () => undefined;

beforeEach(() => {
  width = 1200;
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(
    () => ({ width }) as DOMRect,
  );
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: () => void) {
        resized = callback;
      }

      observe() {}
      disconnect() {}
    },
  );
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const onBack = vi.fn();
const bench = (props: Partial<WorkbenchProps> = {}) => (
  <Workbench
    grows="list"
    chosen={false}
    navigation="Shelves"
    list="Items"
    detail={(alone) => (alone ? 'Lamp alone' : 'Lamp')}
    panel="History"
    back={{ label: 'All items', onBack }}
    {...props}
  />
);
const shown = () =>
  ['Shelves', 'Items', 'Lamp', 'Lamp alone', 'History'].filter(
    (text) => screen.queryByText(text) !== null,
  );

describe('Workbench', () => {
  it('shows every region side by side where there is room, and no way back', () => {
    render(bench());
    expect(shown()).toEqual(['Shelves', 'Items', 'Lamp', 'History']);
    expect(screen.queryByRole('button', { name: 'All items' })).toBeNull();
  });

  it('shows the list or what is chosen in turn once it is narrow, with a way back', () => {
    const view = render(bench());
    act(() => {
      width = 900;
      resized();
    });
    expect(shown()).toEqual(['Shelves', 'Items']);
    view.rerender(bench({ chosen: true }));
    expect(shown()).toEqual(['Lamp alone', 'History']);
    fireEvent.click(screen.getByRole('button', { name: 'All items' }));
    expect(onBack).toHaveBeenCalledOnce();
  });

  it('keeps a list of a fixed width beside a page where a table would have no room', () => {
    width = 900;
    render(bench({ grows: 'detail', navigation: undefined, panel: undefined }));
    expect(shown()).toEqual(['Items', 'Lamp']);
  });
});
