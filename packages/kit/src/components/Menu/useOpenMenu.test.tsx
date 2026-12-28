// A menu opened from code at an element that is no trigger of its own (`useOpenMenu`).
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MenuHost, useOpenMenu } from '.';

afterEach(cleanup);

describe('useOpenMenu', () => {
  it('opens a menu at the element that was given, for the key, and Escape returns the focus to it', async () => {
    const asked: Array<string | undefined> = [];
    function Opens() {
      const open = useOpenMenu();
      return (
        <button
          type="button"
          onClick={(event) => {
            open(event.currentTarget, 'why', 'alpha');
          }}
        >
          Press
        </button>
      );
    }

    render(
      <MenuHost
        menus={{
          why: (key) => {
            asked.push(key);
            return [
              {
                kind: 'action',
                id: 'shell',
                label: 'Shell',
                disabled: 'Nothing is running',
                onSelect: () => undefined,
              },
            ];
          },
        }}
      >
        <Opens />
      </MenuHost>,
    );
    const press = screen.getByRole('button', { name: 'Press' });
    await userEvent.click(press);

    expect(screen.getByRole('menuitem', { name: /Shell/ }).getAttribute('aria-disabled')).toBe(
      'true',
    );
    expect(asked).toEqual(['alpha']);
    await userEvent.keyboard('{Escape}');
    expect([screen.queryByRole('menu'), document.activeElement]).toEqual([null, press]);
  });

  it('takes down nothing when the page of the element goes in the same moment', () => {
    // As an engine does: an element that is in no document cannot be shown.
    const real = HTMLElement.prototype.showPopover;
    HTMLElement.prototype.showPopover = function show(this: HTMLElement) {
      if (!this.isConnected) {
        throw new DOMException('Not connected.', 'InvalidStateError');
      }
    };

    let leave: () => void = vi.fn();
    function Page() {
      const open = useOpenMenu();
      const [here, setHere] = useState(true);
      leave = () => {
        fireEvent.click(screen.getByRole('button', { name: 'Press' }));
        setHere(false);
      };

      return here ? (
        <div data-ov-menu-scope="">
          <button
            type="button"
            onClick={(event) => {
              open(event.currentTarget, 'why');
            }}
          >
            Press
          </button>
        </div>
      ) : null;
    }

    try {
      render(
        <MenuHost
          menus={{
            why: () => [{ kind: 'action', id: 'shell', label: 'Shell', onSelect: () => undefined }],
          }}
        >
          <Page />
        </MenuHost>,
      );

      expect(() => {
        act(() => {
          leave();
        });
      }).not.toThrow();
    } finally {
      HTMLElement.prototype.showPopover = real;
    }
  });
});
