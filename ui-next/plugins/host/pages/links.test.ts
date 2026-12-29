import { describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell';
import { createLinkHandler } from './links';
import { routeKeyOf } from './prefetch';

// A link reports the person's intent (the pointer rests on it, the keyboard focuses it) as the route it opens, so a host can warm the page. The route is the one `onOpen` opens: the page, the connection of the page
// the link is in, and the parameters, the target's own connection first when it names one. The pointer and the focus are two intents, each with a key of its own, and the focus is the one that waits longer.

const tabs = { open: vi.fn() } as unknown as TabsStore;

describe('createLinkHandler: intent', () => {
  it('reports the route the link opens, on and off, as a link for the pointer and as a link focus for the focus', () => {
    const intent = vi.fn();
    const handler = createLinkHandler({
      tabs,
      platform: 'other',
      plugin: 'acme',
      connection: 'north',
      intent,
    });

    handler.onIntent?.({ page: 'widget', params: { name: 'a' } }, 'on', 'pointer');
    handler.onIntent?.({ page: 'widget', params: { name: 'a' } }, 'off', 'pointer');
    handler.onIntent?.({ page: 'widget', params: { name: 'a' } }, 'on', 'focus');
    handler.onIntent?.({ page: 'widget', params: { name: 'a' } }, 'off', 'focus');

    const route = {
      plugin: 'acme',
      contribution: 'widget',
      params: { connection: 'north', name: 'a' },
    };
    const pointer = `link:${routeKeyOf(route)}:pointer`;
    const focus = `link:${routeKeyOf(route)}:focus`;
    expect(pointer).not.toBe(focus);
    expect(intent).toHaveBeenNthCalledWith(1, pointer, route, 'link', 'on');
    expect(intent).toHaveBeenNthCalledWith(2, pointer, route, 'link', 'off');
    expect(intent).toHaveBeenNthCalledWith(3, focus, route, 'link-focus', 'on');
    expect(intent).toHaveBeenNthCalledWith(4, focus, route, 'link-focus', 'off');
  });

  it('lets the target name another connection, as opening it does, and keeps one key for one route however the parameters are written', () => {
    const intent = vi.fn();
    const handler = createLinkHandler({
      tabs,
      platform: 'other',
      plugin: 'acme',
      connection: 'north',
      intent,
    });

    handler.onIntent?.(
      { page: 'widget', params: { connection: 'south', name: 'a', space: 'b' } },
      'on',
      'pointer',
    );
    handler.onIntent?.(
      { page: 'widget', params: { space: 'b', name: 'a', connection: 'south' } },
      'on',
      'pointer',
    );

    expect(intent.mock.calls[0]?.[1]).toEqual({
      plugin: 'acme',
      contribution: 'widget',
      params: { connection: 'south', name: 'a', space: 'b' },
    });
    expect(intent.mock.calls[0]?.[0]).toBe(intent.mock.calls[1]?.[0]);
  });

  it('has no intent to report when the host warms nothing, and a page with no connection opens with none', () => {
    expect(
      createLinkHandler({ tabs, platform: 'other', plugin: 'acme', connection: undefined })
        .onIntent,
    ).toBeUndefined();

    const intent = vi.fn();
    createLinkHandler({
      tabs,
      platform: 'other',
      plugin: 'acme',
      connection: undefined,
      intent,
    }).onIntent?.({ page: 'widgets' }, 'on', 'pointer');

    expect(intent.mock.calls[0]?.[1]).toEqual({
      plugin: 'acme',
      contribution: 'widgets',
      params: {},
    });
  });
});
