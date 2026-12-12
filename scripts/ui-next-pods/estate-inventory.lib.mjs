import assert from 'node:assert/strict';
import { execFile, spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { createReadStream } from 'node:fs';
import { copyFile, lstat, mkdir, open, realpath, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { Agent, request } from 'node:https';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { promisify } from 'node:util';

const exec = promisify(execFile);
export const PRIMARY = 'kind-kind';
export const PEER = 'inventory-peer';
export const WAIT = 15_000;
const CHANNEL = 'feature-ui-next';
const DISCOVERY_ROOTS = new Set(['/version', '/api', '/apis', '/openapi/v2', '/openapi/v3']);
const API_PATH = /^(\/api\/v1|\/apis\/[a-z0-9]+(?:[.-][a-z0-9]+)*\/v\d+(?:(?:alpha|beta)\d+)?)(?:\/(?:namespaces\/([a-z0-9][a-z0-9-]*)\/)?([a-z]+)(?:\/([a-z0-9][a-z0-9.:-]*))?)?$/;
const READ_COLLECTIONS = new Map([
  // Overview sources, discovery monitors, and the reviewed inventory kinds.
  ['/api/v1/namespaces', 'cluster'],
  ['/api/v1/nodes', 'cluster'],
  ['/api/v1/pods', 'both'],
  ['/api/v1/services', 'both'],
  ['/api/v1/persistentvolumeclaims', 'both'],
  ['/api/v1/serviceaccounts', 'namespace'],
  ['/apis/apps/v1/deployments', 'both'],
  ['/apis/apps/v1/statefulsets', 'both'],
  ['/apis/apps/v1/daemonsets', 'both'],
  ['/apis/batch/v1/jobs', 'both'],
  ['/apis/batch/v1/cronjobs', 'both'],
  ['/apis/apiextensions.k8s.io/v1/customresourcedefinitions', 'cluster'],
  ['/apis/apiregistration.k8s.io/v1/apiservices', 'cluster'],
  ['/apis/rbac.authorization.k8s.io/v1/clusterroles', 'cluster'],
]);
const EXACT_GETS = new Set(['/api/v1/serviceaccounts', '/apis/rbac.authorization.k8s.io/v1/clusterroles']);
const READ_KINDS = new Set(Array.from(READ_COLLECTIONS.keys(), (route) => route.slice(route.lastIndexOf('/') + 1)));
const MAX_REPORTED_READS = 8;

export async function command(file, args, env, input) {
  const result = exec(file, args, { encoding: 'buffer', timeout: WAIT, maxBuffer: 32 << 20, env });
  if (input !== undefined) {
    result.child.stdin.on('error', () => {}); // exec reports an early child exit.
    result.child.stdin.end(input);
  }
  try {
    return (await result).stdout;
  } catch (error) {
    // Never surface stderr or stdin: kind and kubectl handle private credentials.
    throw new Error(`${file} ${args[0]} failed (${error.code ?? error.signal})`);
  }
}

export function privateEnv(home) {
  return {
    PATH: process.env.PATH, LANG: 'en_US.UTF-8', SHELL: '/bin/zsh', ZDOTDIR: home,
    HOME: home, USERPROFILE: home, TMPDIR: home,
    XDG_CONFIG_HOME: path.join(home, 'config'), XDG_CACHE_HOME: path.join(home, 'cache'),
    XDG_DATA_HOME: path.join(home, 'data'), AWS_EC2_METADATA_DISABLED: 'true',
    GOWORK: 'off', GOTOOLCHAIN: 'local', GOENV: 'off', PPROF_TMPDIR: home,
  };
}

export async function until(read, label, ms = WAIT, cancel) {
  const deadline = AbortSignal.timeout(ms);
  const signal = cancel ? AbortSignal.any([deadline, cancel]) : deadline;
  try {
    for (;;) {
      signal.throwIfAborted();
      const value = await read(signal);
      signal.throwIfAborted();
      if (value) return value;
      await delay(50, undefined, { signal });
    }
  } catch (error) {
    if (deadline.aborted && !cancel?.aborted) throw new Error(`Timed out: ${label}`, { cause: error });
    throw error;
  }
}

// The loopback gate forwards with kind credentials. Allow only discovery,
// reviewed List/Watch collections, and the proof's two kinds of exact Gets.
export function readPath(method, raw) {
  if (method !== 'GET' || typeof raw !== 'string') return null;
  const pathname = raw.split('?', 1)[0].replace(/%3a/gi, ':');
  if (DISCOVERY_ROOTS.has(pathname)) return pathname;
  const schema = pathname.startsWith('/openapi/v3/');
  const route = API_PATH.exec(schema ? pathname.slice('/openapi/v3'.length) : pathname);
  if (!route) return null;
  const [, version, namespace, kind, name] = route;
  if (!kind) return pathname;
  if (schema) return null;
  const collection = `${version}/${kind}`;
  const scope = READ_COLLECTIONS.get(collection);
  if (scope !== 'both' && scope !== (namespace ? 'namespace' : 'cluster')) return null;
  return !name || EXACT_GETS.has(collection) ? pathname : null;
}

function classifyRead({ pathname, watch, limit, continuation, hasResourceVersion, bare }) {
  const [, root, ...route] = pathname.replace(/\/$/, '').split('/');
  if (root === 'version') return bare ? 'bare version probe' : 'version probe';
  if (root === 'openapi') return 'API discovery';
  if (root !== 'api' && root !== 'apis') return 'health probe';
  const target = route.slice(root === 'api' ? 1 : 2);
  if (!target.length) return 'API discovery';
  const namespaced = target[0] === 'namespaces' && target.length > 2;
  const [resource, object] = namespaced ? target.slice(2) : target;
  const kind = READ_KINDS.has(resource) ? resource : 'other';
  const operation = watch ? 'Watch' : object ? 'Get' : continuation ? 'Continuation' : limit > 0 ? 'Paged List' : 'List';
  return `${operation} ${kind} (${namespaced ? 'namespace' : 'cluster'}${hasResourceVersion ? ', rv set' : ''})`;
}

const requestEnd = ({ done, closed }) => done ?? closed ?? Infinity;

export function summarizeGateReads(gates, began, ended, { allowSourceHealth = false } = {}) {
  const samples = [];
  let count = 0;
  let sourceProbes = 0;
  for (const [index, { requests }] of gates.entries()) {
    let sourceProbeSeen = false;
    for (const event of requests) {
      if (event.at > ended || (event.at < began && (event.watch || requestEnd(event) <= began))) continue;
      // The plugin's following-source monitor issues a bare /version GET every
      // 8–12 s. Client-go REST reads send Accept. Only excuse one such probe
      // from a route that already had a live watch before this 5 s window.
      if (allowSourceHealth && !sourceProbeSeen && event.pathname === '/version' && event.bare && event.status === 200 &&
          requests.some((prior) => prior.watch && prior.status === 200 && prior.at < began &&
            prior.at <= event.at && requestEnd(prior) > event.at)) {
        sourceProbeSeen = true;
        sourceProbes += 1;
        continue;
      }
      count += 1;
      if (samples.length < MAX_REPORTED_READS) {
        const timing = event.at < began ? 'in flight at start' : `+${Math.round(event.at - began)}ms`;
        samples.push(`route ${index + 1} ${timing} ${classifyRead(event)} HTTP ${event.status ?? 'pending'}`);
      }
    }
  }
  const unexpected = count ? `${count} request(s): ${samples.join('; ')}${count > samples.length ? '; …' : ''}` : '';
  return { unexpected, sourceProbes };
}

async function listen(server) {
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  return server.address().port;
}

async function close(server) {
  const closed = once(server, 'close');
  server.close();
  server.closeAllConnections();
  await closed;
}

// Read only the actual kind cluster's own kubeconfig via Docker. Keep its TLS
// credentials in this process; the IDE and plugin receive credentialless URLs.
export async function openKind(home) {
  const env = privateEnv(home);
  const raw = await command('kind', ['get', 'kubeconfig', '--name', 'kind'], {
    ...env, KIND_EXPERIMENTAL_PROVIDER: 'docker', DOCKER_HOST: 'unix:///var/run/docker.sock',
  });
  let config;
  try {
    const localConfig = await command('kubectl', ['--kubeconfig=/dev/stdin', 'config', 'view', '--raw', '--minify', '-o', 'json'], env, raw);
    try {
      config = JSON.parse(localConfig);
    } catch {
      throw new Error('Could not decode kind’s local kubeconfig');
    } finally {
      localConfig.fill(0);
    }
  } finally {
    raw.fill(0);
  }
  const context = config.contexts?.[0];
  assert(context?.name === PRIMARY && config['current-context'] === PRIMARY, 'Expected kind-kind from kind');
  const cluster = config.clusters.find((entry) => entry.name === context.context.cluster)?.cluster;
  const user = config.users.find((entry) => entry.name === context.context.user)?.user;
  assert(/^https:\/\/127\.0\.0\.1:[1-9][0-9]*$/.test(cluster?.server ?? ''), 'Expected numeric loopback HTTPS kind endpoint');
  const credential = [cluster['certificate-authority-data'], user?.['client-certificate-data'], user?.['client-key-data']];
  assert(credential.every((part) => typeof part === 'string' && part.length > 0), 'Expected kind TLS credentials');
  const [ca, cert, key] = credential.map((part) => Buffer.from(part, 'base64'));
  const agent = new Agent({ ca, cert, key });
  const upstream = (uri, headers, callback) => request(new URL(uri, cluster.server), { agent, headers }, callback);
  const gates = [];

  return {
    async read(uri) {
      assert(readPath('GET', uri), 'Oracle must use a Kubernetes read path');
      const response = await new Promise((resolve, reject) => {
        const req = upstream(uri, { accept: 'application/json' }, resolve);
        req.on('error', reject);
        req.setTimeout(WAIT, () => req.destroy(new Error('Kind oracle timed out')));
        req.end();
      });
      assert(response.statusCode === 200, `Kind oracle returned HTTP ${response.statusCode} for ${uri}`);
      return new Response(response).json();
    },
    async gate(connection) {
      const requests = [];
      const server = createServer((incoming, outgoing) => {
        const pathname = readPath(incoming.method, incoming.url);
        if (pathname === null || incoming.headers.upgrade !== undefined) {
          outgoing.writeHead(403).end();
          return;
        }
        const { searchParams } = new URL(incoming.url, 'http://127.0.0.1');
        const event = {
          pathname, at: performance.now(), limit: Number(searchParams.get('limit')),
          watch: searchParams.get('watch') === 'true', continuation: searchParams.has('continue'),
          hasResourceVersion: searchParams.has('resourceVersion'),
          bare: incoming.url === pathname && incoming.headers.accept === undefined,
        };
        requests.push(event);
        const headers = {};
        for (const name of ['accept', 'accept-encoding', 'user-agent']) {
          if (incoming.headers[name] !== undefined) headers[name] = incoming.headers[name];
        }
        const req = upstream(incoming.url, headers, (response) => {
          event.status = response.statusCode;
          if (response.statusCode >= 300 && response.statusCode < 400) {
            response.resume();
            outgoing.writeHead(502).end();
            return;
          }
          outgoing.writeHead(response.statusCode, response.headers);
          response.pipe(outgoing);
          response.on('error', () => outgoing.destroy());
        });
        outgoing.on('finish', () => { event.done = performance.now(); });
        outgoing.on('close', () => {
          event.closed = performance.now();
          req.destroy();
        });
        req.on('error', () => {
          if (!outgoing.headersSent) outgoing.writeHead(502).end();
          else outgoing.destroy();
        });
        req.end();
      });
      const port = await listen(server);
      const gate = { connection, url: `http://127.0.0.1:${port}`, requests, close: () => close(server) };
      gates.push(gate);
      return gate;
    },
    async close() {
      await Promise.all(gates.map((gate) => gate.close()));
      agent.destroy();
    },
  };
}

export async function prepareHome(home, gates, archive) {
  const state = path.join(home, `.omniview-${CHANNEL}`);
  await mkdir(state, { recursive: true, mode: 0o700 });
  if (gates.length > 0) {
    const kube = path.join(home, '.kube');
    await mkdir(kube, { mode: 0o700 });
    await writeFile(path.join(kube, 'config'), JSON.stringify({
      apiVersion: 'v1', kind: 'Config', 'current-context': PRIMARY,
      clusters: gates.map(({ connection, url }) => ({ name: connection, cluster: { server: url } })),
      contexts: gates.map(({ connection }) => ({ name: connection, context: { cluster: connection, user: 'test' } })),
      users: [{ name: 'test', user: {} }],
    }), { mode: 0o600 });
  }
  if (archive) {
    const install = path.join(state, 'plugins/kubernetes');
    await mkdir(install, { recursive: true });
    await command('tar', ['-xzf', archive, '-C', install], privateEnv(home));
  }
  return state;
}

export async function inventoryDisk(state) {
  const directory = path.join(state, 'resource-inventory.session');
  const dir = await lstat(directory).catch((error) => {
    if (error.code !== 'ENOENT') throw error;
    return null;
  });
  if (!dir) return null;
  const uid = process.getuid();
  assert(dir.isDirectory() && dir.uid === uid && (dir.mode & 0o7777) === 0o700, 'Inventory directory is not private (0700)');
  const file = path.join(directory, 'index.db');
  const stat = await lstat(file);
  assert(stat.isFile() && stat.uid === uid && stat.nlink === 1 && (stat.mode & 0o7777) === 0o600, 'Inventory database is not private (0600)');
  return { file: await realpath(file), directory, bytes: stat.size, allocated: stat.blocks * 512 };
}

export async function inventoryFileContents(file, terms) {
  const needles = terms.map((term) => Buffer.from(term));
  const carry = Math.max(...needles.map(({ length }) => length)) - 1;
  const found = needles.map(() => false);
  let suffix = Buffer.alloc(0);
  for await (const chunk of createReadStream(file)) {
    const joint = Buffer.concat([suffix, chunk.subarray(0, carry)]);
    needles.forEach((needle, i) => { found[i] ||= chunk.includes(needle) || joint.includes(needle); });
    if (found.every(Boolean)) break;
    suffix = (chunk.length >= carry ? chunk : joint).subarray(-carry);
  }
  return found;
}

const BINDINGS = {
  settings: 'backend/pkg/settings.Binding.Commit',
  hostStatus: 'internal/profiling.ServiceWrapper.GetStatus',
  pluginStatus: 'backend/pkg/plugin.ServiceWrapper.GetPluginProfilingStatuses',
};

export async function startHost(binary, home, { disabled, profile } = {}) {
  const probe = createServer();
  const port = await listen(probe);
  await close(probe);
  const base = `http://127.0.0.1:${port}`;
  const env = {
    ...privateEnv(home), OMNIVIEW_CHANNEL: CHANNEL, WAILS_SERVER_HOST: '127.0.0.1', WAILS_SERVER_PORT: String(port),
    ...(disabled ? { OMNIVIEW_DISABLE_ESTATE_INVENTORY: '1' } : {}),
    ...(profile ? { OMNIVIEW_PPROF_PORT: '0' } : {}),
  };
  const log = await open(path.join(home, 'host.log'), 'a', 0o600);
  const child = spawn(binary, [], { cwd: home, env, detached: true, stdio: ['ignore', log.fd, log.fd] });
  const exited = once(child, 'exit').catch(() => []);
  await log.close();
  function signal(name) {
    if (child.pid === undefined) return;
    try {
      process.kill(-child.pid, name);
    } catch (error) {
      if (error.code !== 'ESRCH') throw error;
    }
  }
  const stop = async () => {
    signal('SIGTERM');
    const timer = new AbortController();
    const timedOut = await Promise.race([exited.then(() => false), delay(4000, true, { signal: timer.signal })]);
    timer.abort();
    if (timedOut) {
      signal('SIGKILL');
      await exited;
    }
    return !timedOut && child.exitCode === 0;
  };
  try {
    await until(async (signal) => {
      if (child.exitCode !== null || child.signalCode !== null || child.pid === undefined) throw new Error('Isolated host exited before startup');
      const response = await fetch(base, { redirect: 'error', signal: AbortSignal.any([signal, AbortSignal.timeout(700)]) }).catch(() => null);
      await response?.body?.cancel();
      return response?.ok;
    }, 'isolated host listening');
    await checkListener(child.pid, port, env);
  } catch (error) {
    await stop();
    throw error;
  }
  return {
    base, pid: child.pid, env, stop,
    async call(binding, ...args) {
      const response = await fetch(`${base}/wails/runtime`, {
        method: 'POST', redirect: 'error', signal: AbortSignal.timeout(WAIT),
        headers: { 'content-type': 'application/json', 'x-wails-client-id': 'estate-profiler' },
        body: JSON.stringify({ object: 0, method: 0, args: {
          'call-id': randomUUID(), methodName: `github.com/omniviewdev/omniview/${BINDINGS[binding]}`, args,
        } }),
      });
      assert(response.ok, `${binding} HTTP ${response.status}`);
      return response.json();
    },
  };
}

export async function checkListener(pid, port, env) {
  const listeners = await command('lsof', ['-a', '-p', String(pid), '-iTCP', '-sTCP:LISTEN', '-Fn', '-n', '-P'], env);
  assert(String(listeners).split('\n').includes(`n127.0.0.1:${port}`), 'Listener is not owned by the expected process');
}

export async function copyProfilingSettings(binary, home) {
  const state = await prepareHome(home, [], undefined);
  const seed = await startHost(binary, home, { disabled: true });
  try {
    const result = await seed.call('settings', { kind: 'host' }, {
      'developer.plugin_pprof_enabled': true, 'telemetry.enabled': false, 'telemetry.profiling': false,
    });
    assert(result.applied && !result.uncertain, 'Isolated profiling settings were not saved');
  } finally {
    await seed.stop();
  }
  return (otherState) => copyFile(path.join(state, 'settings.db'), path.join(otherState, 'settings.db'));
}
