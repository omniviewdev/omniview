import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { APIRequestContext, Page, Request, Route } from '@playwright/test';
import type { CommitResult, Snapshot } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/settings/models';

// Generated Wails bindings for the app's own Go packages. Each exported function
// calls `$Call.ByID(<methodID>, ...args)`; the ID is a hash that changes whenever
// the Go method moves, so it is read from the generated file instead of being
// hard-coded here.
const BINDINGS_ROOT = resolve(
  dirname(fileURLToPath(import.meta.url)),
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview',
);

/** Wails services the tests talk to, as paths under the bindings root. */
export const Service = {
  exec: 'backend/pkg/plugin/exec/servicewrapper.ts',
  plugins: 'backend/pkg/plugin/servicewrapper.ts',
  resource: 'backend/pkg/plugin/resource/servicewrapper.ts',
  settings: 'backend/pkg/settings/binding.ts',
  viewdata: 'backend/pkg/viewdata/service.ts',
  windows: 'backend/window/service.ts',
} as const;

type ServiceFile = (typeof Service)[keyof typeof Service];

const idCache = new Map<string, number>();

export function methodId(service: ServiceFile, method: string): number {
  const key = `${service}#${method}`;
  const cached = idCache.get(key);
  if (cached !== undefined) {
    return cached;
  }

  const source = readFileSync(resolve(BINDINGS_ROOT, service), 'utf8');
  const match = new RegExp(`export function ${method}\\([\\s\\S]*?\\$Call\\.ByID\\((\\d+)`).exec(source);
  if (!match) {
    throw new Error(`no binding ${method} in ${service}`);
  }

  const id = Number(match[1]);
  idCache.set(key, id);
  return id;
}

type RuntimeCall = {
  object: number;
  method: number;
  args?: { methodID?: number; methodName?: string; args?: unknown[] };
};

/** The call a page's runtime request carries, or nothing for a body that is not one: chunked or non-JSON bodies are never ours. */
function runtimeCallOf(request: Request): RuntimeCall | undefined {
  try {
    return request.postDataJSON() as RuntimeCall;
  } catch {
    return undefined;
  }
}

/** The methods of the host's one service for the data of a window's panels, and the name its Go type gives them. */
const VIEW_DATA_METHODS = ['Open', 'Sync', 'Refresh', 'Close', 'Visible', 'Pull'] as const;
const VIEW_DATA_SERVICE = 'github.com/omniviewdev/omniview/backend/pkg/viewdata.Service';
let viewDataIds: ReadonlySet<number> | undefined;

/** Whether a call is one of the data service's, by the name the runtime's own client calls it by, or by the ID of its generated binding. */
function isViewDataCall({ methodID, methodName }: NonNullable<RuntimeCall['args']> = {}): boolean {
  if (methodName !== undefined) {
    return VIEW_DATA_METHODS.some(method => methodName === `${VIEW_DATA_SERVICE}.${method}`);
  }

  viewDataIds ??= new Set(VIEW_DATA_METHODS.map(method => methodId(Service.viewdata, method)));
  return methodID !== undefined && viewDataIds.has(methodID);
}

/**
 * Calls a Go binding over the server-mode runtime endpoint, the same way the
 * frontend does. Used to set up and tear down backend state around a test.
 */
export async function callBinding<T = unknown>(
  request: APIRequestContext,
  service: ServiceFile,
  method: string,
  ...args: unknown[]
): Promise<T> {
  const response = await request.post('/wails/runtime', {
    headers: { 'x-wails-client-id': 'e2e' },
    data: { object: 0, method: 0, args: { 'call-id': `e2e-${Date.now()}`, methodID: methodId(service, method), args } },
  });
  if (!response.ok()) {
    throw new Error(`${method} failed: ${response.status()} ${await response.text()}`);
  }

  // Strings come back as plain text, everything else as JSON.
  const text = await response.text();
  const isJson = response.headers()['content-type']?.includes('application/json');
  return (isJson && text ? JSON.parse(text) : text || undefined) as T;
}

/**
 * Select a real registered native window through the server runtime transport.
 * Browser event sockets otherwise take precedence over the window-name header.
 * Keep their event connection, but use an unmapped HTTP client marker.
 *
 * The calls of the data service are the exception: the host answers them only for the document that made them, by the events socket the document
 * registered, and refuses a call that names a window (in server mode any browser could name `main`). They go out as the page's own, with its
 * client ID and no window name, so the views a table opens are the page's and its events are the page's.
 */
export async function bindWindowContext(page: Page, name: string): Promise<void> {
  await page.route('**/wails/runtime', async route => {
    if (isViewDataCall(runtimeCallOf(route.request())?.args)) {
      await route.fallback();
      return;
    }

    const headers = route.request().headers();
    await route.fallback({ headers: {
      ...headers,
      'x-wails-window-name': headers['x-wails-window-name'] || name,
      'x-wails-client-id': 'e2e-native-window-context',
    } });
  });
}


export async function getHostSettingsSnapshot(request: APIRequestContext): Promise<Snapshot> {
  return callBinding<Snapshot>(request, Service.settings, 'GetSnapshot', { kind: 'host' });
}

export async function hostSettingsValues(request: APIRequestContext): Promise<Record<string, unknown>> {
  const snapshot = await getHostSettingsSnapshot(request);
  const values: Record<string, unknown> = {};
  for (const [categoryID, category] of Object.entries(snapshot.categories)) {
    for (const [rawID, setting] of Object.entries(category?.settings ?? {})) {
      if (setting && !setting.sensitive) {
        values[`${categoryID}.${rawID}`] = setting.value;
      }
    }
  }

  return values;
}

export async function commitHostSettings(
  request: APIRequestContext,
  values: Record<string, unknown>,
): Promise<CommitResult> {
  const result = await callBinding<CommitResult>(request, Service.settings, 'Commit', { kind: 'host' }, values);
  if (!result.applied || result.uncertain) {
    throw new Error(`Host settings commit failed${result.uncertain ? ' (uncertain)' : ''}: ${result.message}`);
  }

  return result;
}

/** Return this from a mocked binding to make the call fail in the page. */
export class BindingError {
  readonly message: string;

  constructor(message: string) {
    this.message = message;
  }
}

/**
 * Answers the given binding calls from the page with canned results instead of
 * the backend. Every other runtime call goes through untouched.
 */
export async function mockBindings(
  page: Page,
  service: ServiceFile,
  results: Record<string, unknown | ((args: unknown[]) => unknown)>,
): Promise<void> {
  const byId = new Map(Object.entries(results).map(([method, result]) => [methodId(service, method), result]));

  await page.route('**/wails/runtime', async (route: Route) => {
    const call = runtimeCallOf(route.request());
    const id = call?.args?.methodID;
    if (id === undefined || !byId.has(id)) {
      await route.fallback();
      return;
    }

    const result = byId.get(id);
    const body = typeof result === 'function' ? result(call?.args?.args ?? []) : result;
    if (body instanceof BindingError) {
      await route.fulfill({
        status: 500,
        contentType: 'application/json',
        body: JSON.stringify({ kind: 'RuntimeError', message: body.message }),
      });
      return;
    }

    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body ?? null) });
  });
}
