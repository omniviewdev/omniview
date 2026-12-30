import { afterEach, describe, expect, it, vi } from 'vitest';
import { isAway, putAway, type Mark } from './putAway';

const always = () => true;

afterEach(() => {
  window.localStorage.clear();
  putAway.dropHere(always);
});

const mark = (of: string, as = 'r1', here?: true): Mark => ({ of, as, here });

describe('what a person put away', () => {
  it('is heard from another window, and not what else that window keeps', () => {
    const heard = vi.fn();
    const stop = putAway.subscribe(heard);
    window.localStorage.setItem('ov.home.away', '[["one","r1"]]');
    window.dispatchEvent(new StorageEvent('storage', { key: 'other' }));
    expect(heard).not.toHaveBeenCalled();
    window.dispatchEvent(new StorageEvent('storage', { key: 'ov.home.away' }));
    expect(heard).toHaveBeenCalledOnce();
    expect(isAway(putAway.getSnapshot(), mark('one'))).toBe(true);
    expect(isAway(putAway.getSnapshot(), mark('one', 'r2'))).toBe(false);
    stop();
  });

  it('is nothing where what is kept cannot be read, and can be kept again', () => {
    for (const kept of ['{', '{}', '["one"]', '[[1,2]]']) {
      window.localStorage.setItem('ov.home.away', kept);
      expect(putAway.getSnapshot().size).toBe(0);
    }

    putAway.add([mark('two')], always);
    expect([...putAway.getSnapshot()]).toEqual([['two', 'r1']]);
  });

  it('is all that was pressed, however much that is, and one mark for each thing that is there', () => {
    const many = Array.from({ length: 1200 }, (_, at) => mark(`c${String(at)}`));
    putAway.add([mark('gone')], always);
    putAway.add(many, (of) => of !== 'gone');
    putAway.add([mark('c0', 'r2')], always);
    const now = putAway.getSnapshot();
    expect(now.size).toBe(1200);
    expect(many.slice(1).every((one) => isAway(now, one))).toBe(true);
    expect(now.get('c0')).toBe('r2');
  });

  it('stays away in this window where the storage is full, whatever it held before', () => {
    putAway.add([mark('one')], always);
    const full = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('full');
    });
    putAway.add([mark('one', 'r2'), mark('two')], always);
    expect([...putAway.getSnapshot()]).toEqual([
      ['one', 'r2'],
      ['two', 'r1'],
    ]);
    full.mockRestore();
    putAway.add([mark('one', 'r3')], always);
    expect(putAway.getSnapshot().get('one')).toBe('r3');
    expect(window.localStorage.getItem('ov.home.away')).toBe('[["one","r3"]]');
  });

  it('is of this window alone where only this window knows it', () => {
    putAway.add([mark('load:beta', '', true)], always);
    expect(window.localStorage.getItem('ov.home.away')).toBeNull();
    expect(isAway(putAway.getSnapshot(), mark('load:beta', ''))).toBe(true);
    putAway.dropHere((of) => of === 'load:beta');
    expect(putAway.getSnapshot().size).toBe(0);
  });
});
