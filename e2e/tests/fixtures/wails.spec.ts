import { createServer } from 'node:http';
import type { IncomingHttpHeaders } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, test } from '@playwright/test';
import type { Page } from '@playwright/test';
import { bindWindowContext, methodId, Service } from './wails';

// Harness test, not application acceptance: what a page that stands in for a native window (`bindWindowContext`) sends the host. The host answers
// the calls of the data service only for the document that made them, by the events socket the document registered, and refuses a call that names
// a window: in server mode any browser could name `main`. The harness's other calls must name the window, or the host resolves them to the page.

type Call = { methodName?: string; methodID?: number };

const viewData = 'github.com/omniviewdev/omniview/backend/pkg/viewdata.Service';
const resource = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';
const viewDataMethods = ['Open', 'Sync', 'Refresh', 'Close', 'Visible', 'Pull'] as const;

/** Makes these calls from a page that stands in for the window `main`, one after the other, and answers the headers each of them reaches the host with. */
async function received(page: Page, calls: readonly Call[]): Promise<IncomingHttpHeaders[]> {
  const headers: IncomingHttpHeaders[] = [];
  const host = createServer((request, response) => {
    request.resume();
    if (request.url === '/wails/runtime') {
      headers.push(request.headers);
      response.setHeader('content-type', 'application/json');
      response.end('null');
      return;
    }

    response.setHeader('content-type', 'text/html');
    response.end('<!doctype html><title>host</title>');
  });
  const listening = Promise.withResolvers<void>();
  host.listen(0, '127.0.0.1', () => {
    listening.resolve();
  });
  await listening.promise;
  try {
    await bindWindowContext(page, 'main');
    await page.goto(`http://127.0.0.1:${(host.address() as AddressInfo).port}/`);
    await page.evaluate(async made => {
      for (const args of made) {
        await fetch('/wails/runtime', {
          method: 'POST',
          headers: { 'content-type': 'application/json', 'x-wails-client-id': 'the-page' },
          body: JSON.stringify({ object: 0, method: 0, args }),
        });
      }
    }, calls);
  } finally {
    const closed = Promise.withResolvers<void>();
    host.close(() => {
      closed.resolve();
    });
    host.closeAllConnections();
    await closed.promise;
  }

  return headers;
}

test('the calls of the data service go out as the page\'s own, by name and by ID: its client ID, and no window name', async ({ page }) => {
  const calls: Call[] = [
    ...viewDataMethods.map(method => ({ methodName: `${viewData}.${method}` })),
    ...viewDataMethods.map(method => ({ methodID: methodId(Service.viewdata, method) })),
  ];
  const arrived = await received(page, calls);
  expect(arrived).toHaveLength(calls.length);
  for (const [index, headers] of arrived.entries()) {
    expect(headers['x-wails-client-id'], JSON.stringify(calls[index])).toBe('the-page');
    expect(headers['x-wails-window-name'], JSON.stringify(calls[index])).toBeUndefined();
  }
});

test('every other call names the native window the page stands in for, under a client ID that is no page\'s', async ({ page }) => {
  const calls: Call[] = [
    { methodName: `${resource}.Catalog` },
    { methodID: methodId(Service.resource, 'ResolveTarget') },
    { methodName: `${viewData}Lookalike.Open` },
  ];
  const arrived = await received(page, calls);
  expect(arrived).toHaveLength(calls.length);
  for (const [index, headers] of arrived.entries()) {
    expect(headers['x-wails-client-id'], JSON.stringify(calls[index])).toBe('e2e-native-window-context');
    expect(headers['x-wails-window-name'], JSON.stringify(calls[index])).toBe('main');
  }
});
