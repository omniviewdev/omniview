import { describe, expect, it, vi } from 'vitest';
import { watchSourceChanges } from './sourceChangedNotice';

describe('a data source that this window saved', () => {
  it('is told in the window’s list, by where it sends, or by its name where it names no address', () => {
    let heard: (data: unknown) => void = () => undefined;
    const notify = vi.fn();
    watchSourceChanges(
      (listener) => {
        heard = listener;
        return () => undefined;
      },
      { notify },
    );

    heard({ added: true, name: 'Prometheus', address: 'prometheus.acme.example' });
    heard({ added: false, name: 'Main', address: '' });

    expect(notify.mock.calls.map(([notice]) => [notice.title, notice.detail])).toEqual([
      ['Source added', 'prometheus.acme.example'],
      ['Address changed', 'Main'],
    ]);
  });
});
