import { describe, expect, it } from 'vitest';
import { createPanelStore } from './index';

describe('the sessions of a connection that moved', () => {
  it('keep why they are over, and no session of another connection', () => {
    let made = 0;
    const store = createPanelStore({ now: () => 1, newId: () => `s${String(++made)}` });
    store.registerTool({ id: 'shell', label: 'Shell', icon: 'terminal', order: 10 });
    store.syncPlugins([{ id: 'acme', tools: [] }]);
    const open = (connection: string) =>
      store.openSession({
        tool: 'shell',
        plugin: 'acme',
        title: connection,
        context: {
          plugin: { id: 'acme', name: 'Acme' },
          connection: { id: connection, name: connection },
        },
      });
    open('north');
    open('south');

    store.sayMoved('acme', 'north', 'North now points at another cluster.');

    expect(
      Object.values(store.getSnapshot().sessions).map((session) => [session.title, session.moved]),
    ).toEqual([
      ['north', 'North now points at another cluster.'],
      ['south', undefined],
    ]);
  });
});
