import { renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { useReturnOnceDeleted, type DeletedPage } from './detailResource';

const list = (type: string, connection = 'north') => ({
  plugin: 'acme',
  contribution: 'omniview.schema',
  params: { connection, type },
});
const route = {
  plugin: 'acme',
  contribution: 'omniview.schema-object',
  params: { connection: 'north', type: 'gadgets', id: 'g' },
};

/** A tab on the object's page that came there from `from`. */
function left(from: ReturnType<typeof list>, unsaved = false) {
  const back = vi.fn();
  const navigate = vi.fn();
  const tabs = {
    getSnapshot: () => ({
      active: 't',
      tabs: {
        t: {
          location: { route },
          flags: { unsaved },
          history: { entries: [from, route], index: 1 },
        },
      },
    }),
    back,
    navigate,
  } as unknown as DeletedPage['tabs'];
  const page = { tabs, tabId: 't' as DeletedPage['tabId'], route, list: list('gadgets') };
  const { rerender } = renderHook(
    ({ requested, gone }) => {
      useReturnOnceDeleted(requested, gone, page);
    },
    { initialProps: { requested: false, gone: false } },
  );
  rerender({ requested: true, gone: false });
  rerender({ requested: true, gone: true });
  return { back, navigate };
}

describe('the page of an object that was deleted', () => {
  it('goes back where it came from the list of its type', () => {
    const { back, navigate } = left(list('gadgets'));
    expect(back).toHaveBeenCalledOnce();
    expect(navigate).not.toHaveBeenCalled();
  });

  // Every type of a plugin without a page of its own is listed by one page of the host: the parameters say which type and where.
  it.each([
    ['of another type', list('widgets')],
    ['of another connection', list('gadgets', 'south')],
  ])('goes to the list of its type, not back to a list %s', (_name, from) => {
    const { back, navigate } = left(from);
    expect(back).not.toHaveBeenCalled();
    expect(navigate).toHaveBeenCalledExactlyOnceWith(
      't',
      { route: list('gadgets') },
      { history: 'replace', source: 'page' },
    );
  });

  it('stays while there is unsaved text, and asks nothing', () => {
    const { back, navigate } = left(list('gadgets'), true);
    expect(back).not.toHaveBeenCalled();
    expect(navigate).not.toHaveBeenCalled();
  });
});
