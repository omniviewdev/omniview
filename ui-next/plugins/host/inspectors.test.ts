import { describe, expect, it, vi } from 'vitest';
import type { AdmittedRecord } from './inspectRecord';
import { Inspectors } from './inspectors';

// The quick view each tab's page shows (LH4c): one for a tab, replaced by the next, dropped only by the page that showed it, and closed by the person in one order: dropped first, then the page's `onClose`.

const record = (title: string, onClose?: () => void): AdmittedRecord => ({ title, icon: undefined, meta: undefined, status: undefined, rows: undefined, notice: undefined, primary: undefined, menu: undefined, onClose });

describe('the quick views of the window\'s tabs', () => {
  it('holds one record for a tab and tells the window each time it is replaced or dropped', () => {
    const views = new Inspectors();
    const page = Symbol('page');
    const told = vi.fn();
    views.subscribe(told);

    views.show('a', page, record('first'));
    const first = views.get('a');
    views.show('a', page, record('second'));
    expect([first?.record.title, views.get('a')?.record.title, views.get('b')]).toEqual(['first', 'second', undefined]);
    views.drop('a', page);

    expect(views.get('a')).toBeUndefined();
    expect(told).toHaveBeenCalledTimes(3);
  });

  it('is dropped only by the page that showed it: a page that is gone cannot take another\'s', () => {
    const views = new Inspectors();
    const [page, other] = [Symbol('page'), Symbol('other')];
    views.show('a', page, record('mine'));
    const told = vi.fn();
    views.subscribe(told);

    views.drop('a', other);

    expect(views.get('a')?.record.title).toBe('mine');
    expect(told).not.toHaveBeenCalled();
  });

  it('closes as the person does: it drops first and then calls onClose, once, and a quick view that was replaced or dropped is refused', () => {
    const views = new Inspectors();
    const page = Symbol('page');
    const seen: Array<string | undefined> = [];
    const onClose = vi.fn(() => {
      seen.push(views.get('a')?.record.title);
    });
    views.show('a', page, record('first', onClose));
    const first = views.get('a');
    views.show('a', page, record('second'));
    first?.close();
    expect(onClose).not.toHaveBeenCalled();
    expect(first?.live()).toBe(false);

    views.show('a', page, record('third', onClose));
    const third = views.get('a');
    third?.close();
    third?.close();

    expect(onClose).toHaveBeenCalledOnce();
    expect(seen).toEqual([undefined]);
    expect(third?.live()).toBe(false);
  });
});
