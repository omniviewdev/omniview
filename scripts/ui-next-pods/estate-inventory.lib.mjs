import assert from 'node:assert/strict';
import { execFile, spawn } from 'node:child_process';
import { randomBytes, randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { createReadStream } from 'node:fs';
import { copyFile, lstat, mkdir, open, realpath, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { Agent, request } from 'node:https';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { promisify } from 'node:util';

const exec = promisify(execFile);
export const PRIMARY = 'inventory-primary';
export const PEER = 'inventory-peer';
export const WAIT = 15_000;
const CHANNEL = 'feature-ui-next';
const DISCOVERY_ROOTS = new Set(['/version', '/api', '/apis', '/openapi/v2', '/openapi/v3']);
const KIND_NODE_IMAGE =
  'kindest/node:v1.35.0@sha256:4613778f3cfcd10e615029370f5786704559103cf27bef934597ba562b269661';
const FIXTURE_READER = 'omniview-inventory-proof';
const FIXTURE_GROUP = 'inventory-proof.example.com';
const FIXTURE_NAMESPACE = 'inventory-fixture';
const EXCLUDED_NAMESPACE = 'inventory-excluded';
const LOAD_NAMESPACE = 'default';
const customAPI = `/apis/${FIXTURE_GROUP}/v1`;
const clusterCustomAPI = '/apis/inventory-cluster-proof.example.com/v1';
const WIDGET_KIND = 'InventoryWidget';
const WIDGET_NAME = 'inventory-late-widget';

function fixtureTarget(namespace, api, plural, kind, name) {
  const collection = `${api}/${plural}`;
  const group = api === '/api/v1' ? '' : api.split('/')[2];
  const version = group ? `${group}/v1` : 'v1';
  const type = `k8s:${group}/${plural}`;
  return {
    namespace,
    name,
    kind,
    plural,
    group,
    collection,
    version,
    type,
    list: namespace ? `${api}/namespaces/${namespace}/${plural}` : collection,
  };
}

export const exactPath = ({ list, name }) => `${list}/${name}`;

export const SEARCH_FIXTURE = {
  role: fixtureTarget(
    undefined,
    '/apis/rbac.authorization.k8s.io/v1',
    'clusterroles',
    'ClusterRole',
    'system:controller:certificate-controller',
  ),
  publicAccount: fixtureTarget(
    'kube-public',
    '/api/v1',
    'serviceaccounts',
    'ServiceAccount',
    'default',
  ),
  systemAccount: fixtureTarget(
    'kube-system',
    '/api/v1',
    'serviceaccounts',
    'ServiceAccount',
    'default',
  ),
};

export const CATALOG_FIXTURE = {
  existing: fixtureTarget(
    FIXTURE_NAMESPACE,
    '/api/v1',
    'configmaps',
    'ConfigMap',
    'inventory-present-config',
  ),
  excluded: fixtureTarget(
    EXCLUDED_NAMESPACE,
    '/api/v1',
    'configmaps',
    'ConfigMap',
    'inventory-present-config',
  ),
  added: fixtureTarget(FIXTURE_NAMESPACE, customAPI, 'inventorywidgets', WIDGET_KIND, WIDGET_NAME),
  clusterScoped: fixtureTarget(
    undefined,
    clusterCustomAPI,
    'inventorywidgets',
    WIDGET_KIND,
    WIDGET_NAME,
  ),
  denied: fixtureTarget(
    FIXTURE_NAMESPACE,
    customAPI,
    'inventorydenied',
    'InventoryDenied',
    'inventory-denied-widget',
  ),
};
export const FOREGROUND_POD = {
  ...fixtureTarget(FIXTURE_NAMESPACE, '/api/v1', 'pods', 'Pod', 'inventory-foreground'),
  container: 'inventory-probe-container',
};
export const BODY_MARKER = 'inventory-fixture-body-only-do-not-index';

export function assertObservedResolution(result, { connection, target, uid }) {
  const { reference, route } = result;
  const address = reference?.address;
  assert.deepEqual(
    {
      plugin: result.pluginID,
      hitConnection: result.connectionID,
      routeConnection: route?.connection,
      provider: address?.provider,
      type: address?.type,
      name: address?.id,
      scope: address?.scope,
      uid: reference?.incarnation,
    },
    {
      plugin: 'kubernetes',
      hitConnection: connection,
      routeConnection: connection,
      provider: 'kubernetes',
      type: target.type,
      name: target.name,
      scope:
        target.namespace === undefined ? [] : [{ dimension: 'namespace', value: target.namespace }],
      uid,
    },
    `Exact ${target.kind} resolution did not match the started route and the Kind identity`,
  );
}

export function assertClusterHeaderFacts(facts, kind) {
  // The loaded generic detail has a kind and a compact age. Any namespace
  // would be an additional fact, regardless of its value.
  assert(
    facts.length === 2 && facts[0] === kind && /^(?:in )?\d+[smhd]$/.test(facts[1]),
    `${kind} cluster-scoped detail must show only kind and age, with no namespace fact`,
  );
}

export function completedFirstPage(event, began, status = 200) {
  return (
    event.at >= began &&
    !event.watch &&
    !event.continuation &&
    event.limit > 0 &&
    event.done !== undefined &&
    event.status === status
  );
}

export function accountPageEvidence(requests, began) {
  const { publicAccount, systemAccount } = SEARCH_FIXTURE;
  let broad = Infinity;
  let publicDone = Infinity;
  let systemDone = Infinity;
  for (const event of requests) {
    if (!completedFirstPage(event, began)) continue;
    if (event.pathname === publicAccount.collection) broad = Math.min(broad, event.done);
    else if (event.pathname === publicAccount.list) publicDone = Math.min(publicDone, event.done);
    else if (event.pathname === systemAccount.list) systemDone = Math.min(systemDone, event.done);
  }
  const scoped = Math.max(publicDone, systemDone);
  if (broad === Infinity && scoped === Infinity) return null;
  return { broad: broad === Infinity ? null : broad, scoped: scoped === Infinity ? null : scoped };
}

const API_PATH =
  /^(\/api\/v1|\/apis\/[a-z0-9]+(?:[.-][a-z0-9]+)*\/v\d+(?:(?:alpha|beta)\d+)?)(?:\/(?:namespaces\/([a-z0-9][a-z0-9-]*)\/)?([a-z]+)(?:\/([a-z0-9][a-z0-9.:-]*))?)?$/;
const READ_COLLECTIONS = new Map([
  // Forward only the Overview sources, registration monitors, and checked kinds.
  ['/api/v1/namespaces', 'cluster'],
  ['/api/v1/nodes', 'cluster'],
  ['/api/v1/pods', 'both'],
  ['/api/v1/services', 'both'],
  ['/api/v1/persistentvolumeclaims', 'both'],
  [SEARCH_FIXTURE.publicAccount.collection, 'both'],
  [CATALOG_FIXTURE.existing.collection, 'both'],
  ['/apis/apps/v1/deployments', 'both'],
  ['/apis/apps/v1/statefulsets', 'both'],
  ['/apis/apps/v1/daemonsets', 'both'],
  ['/apis/batch/v1/jobs', 'both'],
  ['/apis/batch/v1/cronjobs', 'both'],
  ['/apis/apiextensions.k8s.io/v1/customresourcedefinitions', 'cluster'],
  ['/apis/apiregistration.k8s.io/v1/apiservices', 'cluster'],
  [SEARCH_FIXTURE.role.collection, 'cluster'],
  [CATALOG_FIXTURE.added.collection, 'both'],
  [CATALOG_FIXTURE.clusterScoped.collection, 'cluster'],
  // Forward this collection, but never grant it in RBAC. Verify the API's real denial.
  [CATALOG_FIXTURE.denied.collection, 'both'],
]);
const EXACT_GETS = new Set([
  '/api/v1/namespaces/kube-system', // Provider's native cluster identity probe.
  ...Object.values(SEARCH_FIXTURE).map(exactPath),
  ...Object.values(CATALOG_FIXTURE).map(exactPath),
]);
const READ_KINDS = new Set(
  Array.from(READ_COLLECTIONS.keys(), (route) => route.slice(route.lastIndexOf('/') + 1)),
);
const MAX_REPORTED_READS = 8;

function configMapPartition(pathname) {
  const route = API_PATH.exec(pathname);
  if (route?.[1] === '/api/v1' && route[3] === 'configmaps' && route[4] === undefined)
    return route[2] ?? '';
}

export function isInventoryConfigMapList(event) {
  return event.limit === 128 && !event.watch && configMapPartition(event.pathname) !== undefined;
}

export function assertRestrictedInventoryReads(gates) {
  for (const { requests } of gates) {
    for (const { pathname } of requests) {
      const partition = configMapPartition(pathname);
      assert(
        partition === undefined || partition === CATALOG_FIXTURE.existing.namespace,
        'Restriction sent a ConfigMap collection request outside the permitted namespace',
      );
      assert.notEqual(
        pathname,
        SEARCH_FIXTURE.role.list,
        'Restriction sent an excluded ClusterRole collection request',
      );
    }
  }
}

export function gateOperationCounts(gate) {
  const forwarded = Object.create(null);
  const configMapLists = Object.create(null);
  const partitions = new Map();
  for (const event of gate.requests) {
    const action = `${classifyRead(event)} HTTP ${event.status ?? 'pending'}`;
    forwarded[action] = (forwarded[action] ?? 0) + 1;
    const namespace = configMapPartition(event.pathname);
    if (event.watch || namespace === undefined) continue;
    if (namespace && !partitions.has(namespace))
      partitions.set(namespace, `other-${partitions.size + 1}`);
    const partition = !namespace
      ? 'all'
      : namespace === FIXTURE_NAMESPACE
        ? 'fixture'
        : namespace === EXCLUDED_NAMESPACE
          ? 'excluded'
          : partitions.get(namespace);
    const key = `${partition}/limit-${event.limit}/HTTP-${event.status ?? 'pending'}`;
    configMapLists[key] = (configMapLists[key] ?? 0) + 1;
  }
  return { rejectedByGate: gate.rejected.count, forwarded, configMapLists };
}

export async function command(
  file,
  args,
  env,
  input,
  { timeout = WAIT, label = `${file} ${args[0]}` } = {},
) {
  const result = exec(file, args, { encoding: 'buffer', timeout, maxBuffer: 32 << 20, env });
  if (input !== undefined) {
    result.child.stdin.on('error', () => {}); // exec reports an early child exit.
    result.child.stdin.end(input);
  }
  try {
    return (await result).stdout;
  } catch (error) {
    // Never surface stderr or stdin: kind and kubectl handle private credentials.
    throw new Error(`${label} failed (${error.code ?? error.signal})`);
  }
}

export function privateEnv(home) {
  return {
    PATH: process.env.PATH,
    LANG: 'en_US.UTF-8',
    SHELL: '/bin/zsh',
    ZDOTDIR: home,
    HOME: home,
    USERPROFILE: home,
    TMPDIR: home,
    XDG_CONFIG_HOME: path.join(home, 'config'),
    XDG_CACHE_HOME: path.join(home, 'cache'),
    XDG_DATA_HOME: path.join(home, 'data'),
    AWS_EC2_METADATA_DISABLED: 'true',
    GOWORK: 'off',
    GOTOOLCHAIN: 'local',
    GOENV: 'off',
    PPROF_TMPDIR: home,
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
    if (deadline.aborted && !cancel?.aborted)
      throw new Error(`Timed out: ${label}`, { cause: error });
    throw error;
  }
}

// The loopback gate only forwards discovery, reviewed List/Watch collections,
// and exact fixture Gets, with a dedicated least-privilege Kubernetes identity.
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
  return !name || EXACT_GETS.has(pathname) ? pathname : null;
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
  const operation = watch
    ? 'Watch'
    : object
      ? 'Get'
      : continuation
        ? 'Continuation'
        : limit > 0
          ? 'Paged List'
          : 'List';
  return `${operation} ${kind} (${namespaced ? 'namespace' : 'cluster'}${hasResourceVersion ? ', rv set' : ''})`;
}

export const requestEnd = ({ done, closed }) => done ?? closed ?? Infinity;

export function summarizeGateReads(gates, began, ended, { allowSourceHealth = false } = {}) {
  const samples = [];
  let count = 0;
  let sourceProbes = 0;
  for (const [index, { requests }] of gates.entries()) {
    let sourceProbeSeen = false;
    for (const event of requests) {
      if (event.at > ended || (event.at < began && (event.watch || requestEnd(event) <= began)))
        continue;
      // The plugin's following-source monitor issues a bare /version GET every
      // 8–12 s. Client-go REST reads send Accept. Only excuse one such probe
      // from a route that already had a live watch before this 5 s window.
      if (
        allowSourceHealth &&
        !sourceProbeSeen &&
        event.pathname === '/version' &&
        event.bare &&
        event.status === 200 &&
        requests.some(
          (prior) =>
            prior.watch &&
            prior.status === 200 &&
            prior.at < began &&
            prior.at <= event.at &&
            requestEnd(prior) > event.at,
        )
      ) {
        sourceProbeSeen = true;
        sourceProbes += 1;
        continue;
      }
      count += 1;
      if (samples.length < MAX_REPORTED_READS) {
        const timing =
          event.at < began ? 'in flight at start' : `+${Math.round(event.at - began)}ms`;
        samples.push(
          `route ${index + 1} ${timing} ${classifyRead(event)} HTTP ${event.status ?? 'pending'}`,
        );
      }
    }
  }
  const unexpected = count
    ? `${count} request(s): ${samples.join('; ')}${count > samples.length ? '; …' : ''}`
    : '';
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

function fixtureObject(apiVersion, kind, metadata, fields = {}) {
  return { apiVersion, kind, metadata, ...fields };
}

function fixtureReader(revokeConfigMapGet = false) {
  const grants = new Map();
  for (const collection of READ_COLLECTIONS.keys()) {
    if (collection === CATALOG_FIXTURE.denied.collection) continue;
    if (revokeConfigMapGet && collection === CATALOG_FIXTURE.existing.collection) continue;
    const [, root, groupOrVersion, versionOrResource, resource] = collection.split('/');
    const group = root === 'api' ? '' : groupOrVersion;
    if (!grants.has(group)) grants.set(group, []);
    grants.get(group).push(resource ?? versionOrResource);
  }
  const rules = [...grants].map(([group, resources]) => ({
    apiGroups: [group],
    resources,
    verbs: ['get', 'list', 'watch'],
  }));
  if (revokeConfigMapGet)
    rules.push({ apiGroups: [''], resources: ['configmaps'], verbs: ['list', 'watch'] });
  return fixtureObject(
    'rbac.authorization.k8s.io/v1',
    'ClusterRole',
    { name: FIXTURE_READER },
    { rules },
  );
}

function seedObjects() {
  const rbac = 'rbac.authorization.k8s.io/v1';
  const role = { apiGroup: 'rbac.authorization.k8s.io', kind: 'ClusterRole', name: FIXTURE_READER };
  return [
    fixtureObject('v1', 'Namespace', { name: FIXTURE_NAMESPACE }),
    fixtureObject('v1', 'Namespace', { name: EXCLUDED_NAMESPACE }),
    ...[CATALOG_FIXTURE.existing, CATALOG_FIXTURE.excluded].map(({ namespace, name }) =>
      fixtureObject(
        'v1',
        'ConfigMap',
        { namespace, name },
        {
          data:
            namespace === FIXTURE_NAMESPACE
              ? { payload: BODY_MARKER }
              : { payload: BODY_MARKER, sibling: 'different object' },
        },
      ),
    ),
    fixtureReader(),
    fixtureObject(
      rbac,
      'ClusterRoleBinding',
      { name: FIXTURE_READER },
      {
        roleRef: role,
        subjects: [{ apiGroup: role.apiGroup, kind: 'User', name: FIXTURE_READER }],
      },
    ),
  ];
}

function foregroundObjects(rows) {
  const { namespace, name, kind, container } = FOREGROUND_POD;
  const objects = [
    fixtureObject(
      'v1',
      kind,
      { namespace, name },
      {
        spec: {
          // The probe needs a listed object, not a running container or image pull.
          schedulerName: 'inventory-proof-unavailable',
          containers: [{ name: container, image: 'registry.k8s.io/pause:3.10' }],
        },
      },
    ),
  ];
  for (let i = 0; i < rows; i += 1) {
    objects.push(
      fixtureObject(
        'v1',
        'ConfigMap',
        { namespace: LOAD_NAMESPACE, name: `inventory-load-${i}` },
        { data: { payload: randomBytes(3072).toString('base64') } },
      ),
    );
  }
  return objects;
}

const registrationName = ({ plural, group }) => `${plural}.${group}`;

function fixtureCRD(target) {
  return fixtureObject(
    'apiextensions.k8s.io/v1',
    'CustomResourceDefinition',
    { name: registrationName(target) },
    {
      spec: {
        group: target.group,
        scope: target.namespace ? 'Namespaced' : 'Cluster',
        names: { plural: target.plural, kind: target.kind },
        versions: [
          {
            name: 'v1',
            served: true,
            storage: true,
            schema: {
              openAPIV3Schema: {
                type: 'object',
                properties: {
                  spec: { type: 'object', properties: { message: { type: 'string' } } },
                },
              },
            },
          },
        ],
      },
    },
  );
}

// Never borrow an existing context, even if one is already running in Kind.
export async function openKind(home, { loadRows = 0 } = {}) {
  const env = privateEnv(home);
  const name = `ov-inventory-${randomUUID().replaceAll('-', '')}`;
  const kubeconfig = path.join(home, 'kind.kubeconfig');
  const context = `kind-${name}`;
  const kindEnv = {
    ...env,
    KIND_EXPERIMENTAL_PROVIDER: 'docker',
    DOCKER_HOST: 'unix:///var/run/docker.sock',
  };
  const kind = (args, label) =>
    command('kind', [...args, '--name', name, '--kubeconfig', kubeconfig], kindEnv, undefined, {
      timeout: 150_000,
      label,
    });
  const destroy = () => kind(['delete', 'cluster'], 'isolated Kind cleanup');
  const kubectl = (args, label, input) =>
    command('kubectl', ['--kubeconfig', kubeconfig, '--context', context, ...args], env, input, {
      timeout: 35_000,
      label,
    });
  const writeObjects = (verb, items, label) =>
    kubectl([verb, '-f', '-'], label, JSON.stringify({ apiVersion: 'v1', kind: 'List', items }));
  await writeFile(kubeconfig, '', { mode: 0o600, flag: 'wx' });
  try {
    await kind(
      ['create', 'cluster', '--image', KIND_NODE_IMAGE, '--wait', '90s'],
      'isolated Kind creation',
    );
    const raw = await kubectl(
      ['config', 'view', '--raw', '--minify', '-o', 'json'],
      'isolated kubeconfig read',
    );
    let config;
    try {
      config = JSON.parse(raw);
    } catch {
      throw new Error('Could not decode the isolated kubeconfig');
    } finally {
      raw.fill(0);
    }
    await writeObjects('apply', seedObjects(), 'base inventory fixture apply');
    if (loadRows > 0)
      await writeObjects('create', foregroundObjects(loadRows), 'foreground workload creation');
    const transport = kindTransport(config, context);
    return {
      ...transport,
      async installCRDs() {
        const targets = [
          CATALOG_FIXTURE.added,
          CATALOG_FIXTURE.clusterScoped,
          CATALOG_FIXTURE.denied,
        ];
        await writeObjects('apply', targets.map(fixtureCRD), 'inventory CRD apply');
        await kubectl(
          [
            'wait',
            '--for=condition=Established',
            '--timeout=25s',
            ...targets.map((target) => `crd/${registrationName(target)}`),
          ],
          'inventory CRD establishment',
        );
        await writeObjects(
          'apply',
          targets.map(({ version, kind, namespace, name }) =>
            fixtureObject(version, kind, { namespace, name }, { spec: { message: BODY_MARKER } }),
          ),
          'inventory CR instance apply',
        );
      },
      async removeAddedCRD() {
        await kubectl(
          ['delete', 'crd', registrationName(CATALOG_FIXTURE.added), '--timeout=25s'],
          'inventory CRD removal',
        );
      },
      async withConfigMapGetRevoked(run) {
        const uri = exactPath(CATALOG_FIXTURE.existing);
        const status = () => transport.readerStatus(uri);
        assert.equal(
          await status(),
          200,
          'The fixture reader could not Get the ConfigMap before revocation',
        );
        await writeObjects('apply', [fixtureReader(true)], 'fixture ConfigMap Get revocation');
        try {
          await until(
            async () => (await status()) === 403,
            'Kind applies the fixture reader revocation',
          );
          return await run();
        } finally {
          await writeObjects('apply', [fixtureReader()], 'fixture ConfigMap Get restoration');
        }
      },
      async close() {
        try {
          await transport.close();
        } finally {
          await destroy();
        }
      },
    };
  } catch (error) {
    try {
      await destroy();
    } catch (cleanup) {
      throw new AggregateError([error, cleanup], 'Isolated Kind setup and cleanup failed');
    }
    throw error;
  }
}

function kindTransport(config, expectedContext) {
  const context = config.contexts?.[0];
  assert(
    context?.name === expectedContext && config['current-context'] === expectedContext,
    'Expected only the new Kind fixture context',
  );
  const cluster = config.clusters.find((entry) => entry.name === context.context.cluster)?.cluster;
  const user = config.users.find((entry) => entry.name === context.context.user)?.user;
  assert(
    /^https:\/\/127\.0\.0\.1:[1-9][0-9]*$/.test(cluster?.server ?? ''),
    'Expected numeric loopback HTTPS kind endpoint',
  );
  const credential = [
    cluster['certificate-authority-data'],
    user?.['client-certificate-data'],
    user?.['client-key-data'],
  ];
  assert(
    credential.every((part) => typeof part === 'string' && part.length > 0),
    'Expected kind TLS credentials',
  );
  const [ca, cert, key] = credential.map((part) => Buffer.from(part, 'base64'));
  const agent = new Agent({ ca, cert, key });
  const upstream = (uri, headers, callback) =>
    request(new URL(uri, cluster.server), { agent, headers }, callback);
  const gates = [];
  const oracleRead = (uri, headers) => {
    assert(readPath('GET', uri), 'Oracle must use a Kubernetes read path');
    return new Promise((resolve, reject) => {
      const req = upstream(uri, { accept: 'application/json', ...headers }, resolve);
      req.on('error', reject);
      req.setTimeout(WAIT, () => req.destroy(new Error('Kind oracle timed out')));
      req.end();
    });
  };

  return {
    async read(uri) {
      const response = await oracleRead(uri);
      assert(response.statusCode === 200, `Kind oracle returned HTTP ${response.statusCode}`);
      return new Response(response).json();
    },
    async readerStatus(uri) {
      const response = await oracleRead(uri, { 'impersonate-user': FIXTURE_READER });
      response.destroy();
      return response.statusCode;
    },
    async gate(connection, { listDelay = 0, holdInventory = false } = {}) {
      const requests = [];
      const rejected = { count: 0 };
      let parked = false;
      const server = createServer((incoming, outgoing) => {
        const pathname = readPath(incoming.method, incoming.url);
        if (pathname === null || incoming.headers.upgrade !== undefined) {
          rejected.count += 1;
          outgoing.writeHead(403).end();
          return;
        }
        const { searchParams } = new URL(incoming.url, 'http://127.0.0.1');
        const partition = configMapPartition(pathname);
        const event = {
          pathname,
          at: performance.now(),
          limit: Number(searchParams.get('limit')),
          watch: searchParams.get('watch') === 'true',
          continuation: searchParams.has('continue'),
          fixtureConfigMaps: partition === LOAD_NAMESPACE || partition === '',
          fixturePod:
            pathname === FOREGROUND_POD.list &&
            searchParams.get('fieldSelector') === `metadata.name=${FOREGROUND_POD.name}`,
          hasResourceVersion: searchParams.has('resourceVersion'),
          bare: incoming.url === pathname && incoming.headers.accept === undefined,
        };
        requests.push(event);
        // No caller-supplied auth or impersonation is forwarded. Only the
        // in-process oracle uses the fixture admin identity without impersonation.
        const headers = { 'impersonate-user': FIXTURE_READER };
        for (const name of ['accept', 'accept-encoding', 'user-agent']) {
          if (incoming.headers[name] !== undefined) headers[name] = incoming.headers[name];
        }
        let timer;
        const req = upstream(incoming.url, headers, (response) => {
          event.status = response.statusCode;
          event.headersAt = performance.now();
          if (response.statusCode >= 300 && response.statusCode < 400) {
            response.resume();
            outgoing.writeHead(502).end();
            return;
          }
          const forward = () => {
            outgoing.writeHead(response.statusCode, response.headers);
            response.pipe(outgoing);
          };
          response.on('error', () => outgoing.destroy());
          if (
            holdInventory &&
            !parked &&
            response.statusCode === 200 &&
            event.fixtureConfigMaps &&
            !event.continuation &&
            isInventoryConfigMapList(event)
          ) {
            parked = true;
            event.parkedAt = performance.now();
            // Don't consume or relay this response; cancel with the request.
          } else if (listDelay && event.limit > 0 && !event.watch) {
            timer = setTimeout(forward, listDelay);
          } else {
            forward();
          }
        });
        outgoing.on('finish', () => {
          event.done = performance.now();
        });
        outgoing.on('close', () => {
          clearTimeout(timer);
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
      const gate = {
        connection,
        url: `http://127.0.0.1:${port}`,
        requests,
        rejected,
        close: () => close(server),
      };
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
    await writeFile(
      path.join(kube, 'config'),
      JSON.stringify({
        apiVersion: 'v1',
        kind: 'Config',
        'current-context': PRIMARY,
        clusters: gates.map(({ connection, url }) => ({
          name: connection,
          cluster: { server: url },
        })),
        contexts: gates.map(({ connection }) => ({
          name: connection,
          context: { cluster: connection, user: 'test' },
        })),
        users: [{ name: 'test', user: {} }],
      }),
      { mode: 0o600 },
    );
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
  assert(
    dir.isDirectory() && dir.uid === uid && (dir.mode & 0o7777) === 0o700,
    'Inventory directory is not private (0700)',
  );
  const file = path.join(directory, 'index.db');
  const stat = await lstat(file).catch((error) => {
    if (error.code !== 'ENOENT') throw error;
    return null;
  });
  if (!stat) return null;
  assert(
    stat.isFile() && stat.uid === uid && stat.nlink === 1 && (stat.mode & 0o7777) === 0o600,
    'Inventory database is not private (0600)',
  );
  return { file: await realpath(file), directory, bytes: stat.size, allocated: stat.blocks * 512 };
}

export async function inventoryFileContents(file, terms) {
  const needles = terms.map((term) => Buffer.from(term));
  const carry = Math.max(...needles.map(({ length }) => length)) - 1;
  const found = needles.map(() => false);
  let suffix = Buffer.alloc(0);
  for await (const chunk of createReadStream(file)) {
    const joint = Buffer.concat([suffix, chunk.subarray(0, carry)]);
    needles.forEach((needle, i) => {
      found[i] ||= chunk.includes(needle) || joint.includes(needle);
    });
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
    ...privateEnv(home),
    OMNIVIEW_CHANNEL: CHANNEL,
    WAILS_SERVER_HOST: '127.0.0.1',
    WAILS_SERVER_PORT: String(port),
    ...(disabled ? { OMNIVIEW_DISABLE_ESTATE_INVENTORY: '1' } : {}),
    ...(profile ? { OMNIVIEW_PPROF_PORT: '0' } : {}),
  };
  const log = await open(path.join(home, 'host.log'), 'a', 0o600);
  const child = spawn(binary, [], {
    cwd: home,
    env,
    detached: true,
    stdio: ['ignore', log.fd, log.fd],
  });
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
    const timedOut = await Promise.race([
      exited.then(() => false),
      delay(4000, true, { signal: timer.signal }),
    ]);
    timer.abort();
    if (timedOut) {
      signal('SIGKILL');
      await exited;
    }
    return !timedOut && child.exitCode === 0;
  };
  try {
    await until(async (signal) => {
      if (child.exitCode !== null || child.signalCode !== null || child.pid === undefined)
        throw new Error('Isolated host exited before startup');
      const response = await fetch(base, {
        redirect: 'error',
        signal: AbortSignal.any([signal, AbortSignal.timeout(700)]),
      }).catch(() => null);
      await response?.body?.cancel();
      return response?.ok;
    }, 'isolated host listening');
    await checkListener(child.pid, port, env);
  } catch (error) {
    await stop();
    throw error;
  }
  return {
    base,
    pid: child.pid,
    env,
    stop,
    async call(binding, ...args) {
      const response = await fetch(`${base}/wails/runtime`, {
        method: 'POST',
        redirect: 'error',
        signal: AbortSignal.timeout(WAIT),
        headers: { 'content-type': 'application/json', 'x-wails-client-id': 'estate-profiler' },
        body: JSON.stringify({
          object: 0,
          method: 0,
          args: {
            'call-id': randomUUID(),
            methodName: `github.com/omniviewdev/omniview/${BINDINGS[binding]}`,
            args,
          },
        }),
      });
      assert(response.ok, `${binding} HTTP ${response.status}`);
      return response.json();
    },
  };
}

export async function checkListener(pid, port, env) {
  const listeners = await command(
    'lsof',
    ['-a', '-p', String(pid), '-iTCP', '-sTCP:LISTEN', '-Fn', '-n', '-P'],
    env,
  );
  assert(
    String(listeners).split('\n').includes(`n127.0.0.1:${port}`),
    'Listener is not owned by the expected process',
  );
}

export async function copyProfilingSettings(binary, home) {
  const state = await prepareHome(home, [], undefined);
  const seed = await startHost(binary, home, { disabled: true });
  try {
    const result = await seed.call(
      'settings',
      { kind: 'host' },
      {
        'developer.plugin_pprof_enabled': true,
        'telemetry.enabled': false,
        'telemetry.profiling': false,
      },
    );
    assert(result.applied && !result.uncertain, 'Isolated profiling settings were not saved');
  } finally {
    await seed.stop();
  }
  return (otherState) =>
    copyFile(path.join(state, 'settings.db'), path.join(otherState, 'settings.db'));
}
