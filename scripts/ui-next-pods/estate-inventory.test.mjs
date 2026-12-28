import assert from 'node:assert/strict';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { inventoryOverlap, summarizeForegroundPairs } from './estate-inventory.connect.mjs';
import {
  accountPageEvidence,
  assertClusterHeaderFacts,
  assertObservedResolution,
  assertRestrictedInventoryReads,
  CATALOG_FIXTURE,
  readPath,
  SEARCH_FIXTURE,
  summarizeGateReads,
} from './estate-inventory.lib.mjs';
import { completedInRecording, timedCapture } from './estate-inventory.profile.mjs';

const roles = '/apis/rbac.authorization.k8s.io/v1/clusterroles';
const account = '/api/v1/namespaces/kube-public/serviceaccounts/default';

test('selection proof rejects a different incarnation, sibling namespace, or connection', () => {
  const target = CATALOG_FIXTURE.existing;
  const expected = { uid: 'fixture-incarnation', connection: 'started', target };
  const reply = {
    pluginID: 'kubernetes',
    connectionID: 'started',
    route: { connection: 'started' },
    reference: {
      incarnation: 'fixture-incarnation',
      address: {
        provider: 'kubernetes',
        type: target.type,
        id: target.name,
        scope: [{ dimension: 'namespace', value: target.namespace }],
      },
    },
  };
  assertObservedResolution(reply, expected);
  assert.throws(
    () =>
      assertObservedResolution(
        { ...reply, reference: { ...reply.reference, incarnation: 'same-address-replacement' } },
        expected,
      ),
    /did not match/,
  );
  assert.throws(
    () =>
      assertObservedResolution(
        {
          ...reply,
          reference: {
            ...reply.reference,
            address: {
              ...reply.reference.address,
              scope: [{ dimension: 'namespace', value: CATALOG_FIXTURE.excluded.namespace }],
            },
          },
        },
        expected,
      ),
    /did not match/,
  );
  assert.throws(
    () => assertObservedResolution({ ...reply, route: { connection: 'peer' } }, expected),
    /did not match/,
  );
});

test('selection proof distinguishes same-named custom types in different groups', () => {
  const target = CATALOG_FIXTURE.clusterScoped;
  const expected = { uid: 'cluster-incarnation', connection: 'started', target };
  const reply = {
    pluginID: 'kubernetes',
    connectionID: 'started',
    route: { connection: 'started' },
    reference: {
      incarnation: 'cluster-incarnation',
      address: { provider: 'kubernetes', type: target.type, id: target.name, scope: [] },
    },
  };
  assertObservedResolution(reply, expected);
  reply.reference.address.type = CATALOG_FIXTURE.added.type;
  assert.throws(() => assertObservedResolution(reply, expected), /did not match/);
});

test('one broad ServiceAccount page never supplies two scoped page timings', () => {
  const { publicAccount, systemAccount } = SEARCH_FIXTURE;
  const page = (pathname, done, options) => ({
    pathname,
    at: 10,
    done,
    status: 200,
    limit: 128,
    ...options,
  });
  const broad = page(publicAccount.collection, 30);
  const publicPage = page(publicAccount.list, 40);
  const continuation = page(publicAccount.collection, 50, { continuation: true });
  const systemPage = page(systemAccount.list, 60);
  assert.equal(accountPageEvidence([publicPage, continuation], 5), null);
  assert.deepEqual(accountPageEvidence([broad, publicPage, continuation], 5), {
    broad: 30,
    scoped: null,
  });
  assert.deepEqual(accountPageEvidence([publicPage, systemPage], 5), { broad: null, scoped: 60 });
  assert.deepEqual(accountPageEvidence([broad, publicPage, continuation, systemPage], 5), {
    broad: 30,
    scoped: 60,
  });
});

test('restricted inventory rejects ConfigMap Lists for any other namespace or all namespaces', () => {
  const { existing, excluded } = CATALOG_FIXTURE;
  const allowed = [{ pathname: existing.list }, { pathname: `${excluded.list}/${excluded.name}` }];
  assertRestrictedInventoryReads([{ requests: allowed }]);
  for (const pathname of [
    existing.collection,
    excluded.list,
    '/api/v1/namespaces/default/configmaps',
  ]) {
    assert.throws(
      () => assertRestrictedInventoryReads([{ requests: [...allowed, { pathname }] }]),
      /outside the permitted namespace/,
    );
  }
});

test('loaded cluster detail rejects any extra namespace fact', () => {
  const { kind } = CATALOG_FIXTURE.clusterScoped;
  assertClusterHeaderFacts([kind, '42s'], kind);
  assert.throws(
    () => assertClusterHeaderFacts([kind, 'default', '42s'], kind),
    /no namespace fact/,
  );
  assert.throws(() => assertClusterHeaderFacts([kind, 'default'], kind), /no namespace fact/);
});

test('post-detail, idle-gap, and unpopulated reads cannot qualify a foreground pair', () => {
  const phases = { connection: [10, 20], podsList: [30, 40], podDetail: [50, 80] };
  const event = {
    pathname: '/api/v1/namespaces/default/configmaps',
    limit: 128,
    fixtureConfigMaps: true,
  };
  const missed = inventoryOverlap(
    [
      { ...event, at: 21, done: 30 },
      { ...event, at: 42, closed: 49 },
      { ...event, at: 80, done: 99 },
      { ...event, at: 32, done: 38, fixtureConfigMaps: false },
      { ...event, at: 55, done: 56, pathname: `${event.pathname}/object` },
    ],
    phases,
  );
  const hit = inventoryOverlap([{ ...event, at: 39, closed: 51, continuation: true }], phases);
  assert.deepEqual(missed, []);
  assert.deepEqual(hit, ['podsList', 'podDetail']);

  const summary = summarizeForegroundPairs([
    { off: { nativeDetail: 90 }, on: { nativeDetail: 200, backgroundPhases: missed } },
    { off: { nativeDetail: 91 }, on: { nativeDetail: 95, backgroundPhases: hit } },
  ]);
  assert.deepEqual(summary.noOverlap, [1]);
  assert.deepEqual(summary.metrics.nativeDetail, {
    off: { median: 91, min: 91, max: 91 },
    on: { median: 95, min: 95, max: 95 },
    pairedOnMinusOff: [4],
    delta: { median: 4, min: 4, max: 4 },
  });
});

test('kind gate admits paged List and exact Get without logging cursor or encoded name', () => {
  assert.equal(readPath('GET', `${roles}?limit=128&continue=opaque`), roles);
  assert.equal(
    readPath('GET', `${roles}/system%3Acontroller%3acertificate-controller`),
    `${roles}/system:controller:certificate-controller`,
  );
  assert.equal(readPath('GET', account), account);
});

test('kind gate admits discovery and the collections used by Overview and inventory', () => {
  for (const uri of [
    '/version',
    '/api',
    '/apis',
    '/api/v1',
    '/apis/apps/v1',
    '/openapi/v3/apis/batch/v1?hash=opaque',
    '/api/v1/namespaces',
    '/api/v1/nodes?watch=true',
    '/api/v1/pods?watch=true&resourceVersion=42',
    '/api/v1/namespaces/kube-system',
    '/api/v1/namespaces/default/services?limit=128',
    '/api/v1/serviceaccounts?limit=128',
    '/api/v1/namespaces/kube-system/serviceaccounts?limit=128',
    '/api/v1/configmaps?limit=128',
    '/api/v1/namespaces/inventory-fixture/pods?fieldSelector=metadata.name%3Dinventory-foreground',
    '/api/v1/namespaces/inventory-fixture/configmaps/inventory-present-config',
    '/apis/apps/v1/namespaces/default/deployments?limit=128',
    '/apis/batch/v1/jobs',
    '/apis/apiextensions.k8s.io/v1/customresourcedefinitions',
    '/apis/apiregistration.k8s.io/v1/apiservices',
    '/apis/inventory-proof.example.com/v1/inventorywidgets?limit=128',
    '/apis/inventory-proof.example.com/v1/namespaces/inventory-fixture/inventorywidgets/inventory-late-widget',
    '/apis/inventory-cluster-proof.example.com/v1/inventorywidgets?limit=128',
    '/apis/inventory-cluster-proof.example.com/v1/inventorywidgets/inventory-late-widget',
    '/apis/inventory-proof.example.com/v1/inventorydenied?limit=128',
  ]) {
    assert.equal(readPath('GET', uri), uri.split('?')[0], uri);
  }
});

test('kind gate excludes writes, unrelated reads, and resource subresources', () => {
  for (const method of ['POST', 'PUT', 'PATCH', 'DELETE', 'CONNECT']) {
    assert.equal(readPath(method, account), null, method);
  }
  for (const uri of [
    '/api/v1/namespaces/default/secrets',
    `${account}/token`,
    '/api/v1/namespaces/default/Secrets',
    '/api/v1/namespaces/default/pods/example/exec',
    '/api/v1/nodes/example/proxy/metrics',
    '/api/v1/namespaces/default/pods/example/attach',
    '/api/v1/namespaces/default/pods/example/portforward',
    '/api/v1/namespaces/default/pods/example/log?follow=true',
    '/api/v1/namespaces/default/pods/example/status',
    '/api/v1/namespaces/default/pods/example',
    '/api/v1/namespaces/default/configmaps/unrelated',
    '/api/v1/namespaces/inventory-fixture/pods/inventory-foreground',
    '/api/v1/serviceaccounts/default',
    '/api/v1/namespaces/default/serviceaccounts/default',
    '/api/v1/namespaces/default/clusterroles',
    '/api/v1/namespaces/unrelated',
    '/apis/other.example.com/v1/deployments',
    '/apis/apps/v1beta1/deployments',
    '/apis/other.example.com/v1/clusterroles',
    '/apis/other.example.com/v1/private',
    '/apis/inventory-proof.example.com/v1/inventorywidgets/unrelated',
    '/apis/inventory-proof.example.com/v1/namespaces/default/inventorywidgets/inventory-late-widget',
    '/apis/inventory-cluster-proof.example.com/v1/namespaces/inventory-fixture/inventorywidgets/inventory-late-widget',
    '/openapi/v3/apis/apps/v1/deployments',
    '/openapi/private',
    '/version/private',
    '/api/v1/%2e%2e/api/v1/secrets',
    '/api/v1/../apis',
    '/api/v1/nodes/example%2fproxy/metrics',
    '//127.0.0.1:1234/version',
    'https://127.0.0.1:1234/version',
  ]) {
    assert.equal(readPath('GET', uri), null, uri);
  }
});

test('window diagnostics preserve List/Get/Watch distinction without leaking resource names', () => {
  const ns = '/api/v1/namespaces/private-namespace';
  const event = (pathname, flags) => ({ at: 501, pathname, status: 200, ...flags });
  const requests = [
    event('/version', { at: 498, done: 499 }),
    event(`${ns}/pods`, { watch: true, hasResourceVersion: true }),
    event(`${ns}/pods`, { limit: 128 }),
    event(`${ns}/pods/private-name`),
    event(`${ns}/private-kind/private-name`),
    ...Array.from({ length: 8 }, () => event(roles)),
  ];
  const { unexpected: result } = summarizeGateReads([{ requests }], 500, 600);
  assert.match(result, /^12 request\(s\):/);
  assert.match(result, /Watch pods \(namespace, rv set\)/);
  assert.match(result, /Paged List pods \(namespace\)/);
  assert.match(result, /Get pods \(namespace\)/);
  assert.match(result, /Get other \(namespace\)/);
  assert.doesNotMatch(result, /private-|version/);
  assert.match(result, /; …$/);
});

test('quiet profiles reject paged GETs already in flight when the window begins', () => {
  const page = { pathname: roles, at: 450, limit: 128, status: 200 };
  const { unexpected } = summarizeGateReads(
    [
      {
        requests: [
          { ...page, done: 499 },
          { ...page, closed: 499 },
          { ...page, done: 501 },
          { ...page, closed: 502 },
          { ...page, status: undefined },
          { ...page, at: 601 },
        ],
      },
    ],
    500,
    600,
    { allowSourceHealth: true },
  );
  assert.match(unexpected, /^3 request\(s\):/);
  assert.equal(unexpected.match(/in flight at start Paged List clusterroles/g)?.length, 3);
});

test('quiet profiles distinguish one existing-watch liveness probe from resource and other traffic', () => {
  const pods = '/api/v1/namespaces/private-namespace/pods';
  const open = { pathname: pods, watch: true, at: 450, status: 200 };
  const probe = { pathname: '/version', bare: true, at: 501, status: 200 };
  const options = { allowSourceHealth: true };
  const clean = summarizeGateReads([{ requests: [open, probe] }], 500, 600, options);
  assert.deepEqual(clean, { unexpected: '', sourceProbes: 1 });

  const mixed = summarizeGateReads(
    [
      {
        requests: [
          open,
          probe,
          { ...probe, at: 502 },
          { ...probe, bare: false },
          { ...probe, pathname: `${pods}/version` },
          { ...probe, pathname: pods, limit: 128 },
          { ...open, at: 504 },
        ],
      },
      { requests: [probe] },
    ],
    500,
    600,
    options,
  );
  assert.equal(mixed.sourceProbes, 1);
  assert.match(mixed.unexpected, /^6 request\(s\):/);
  assert.match(
    mixed.unexpected,
    /Get pods .*Paged List pods .*Watch pods .*route 2.*bare version probe/,
  );
  const retired = summarizeGateReads(
    [{ requests: [{ ...open, closed: 499 }, probe] }],
    500,
    600,
    options,
  );
  assert.equal(retired.sourceProbes, 0);
  assert.match(retired.unexpected, /bare version probe/);
  const overlappingProbe = { ...probe, at: 490, done: 501 };
  assert.deepEqual(
    summarizeGateReads([{ requests: [open, overlappingProbe] }], 500, 600, options),
    { unexpected: '', sourceProbes: 1 },
  );
  const watchStartedLater = summarizeGateReads(
    [{ requests: [{ ...open, at: 495 }, overlappingProbe] }],
    500,
    600,
    options,
  );
  assert.equal(watchStartedLater.sourceProbes, 0);
  assert.match(watchStartedLater.unexpected, /bare version probe/);
});

test('a successful List flushed after sampling stopped cannot prove capture overlap', () => {
  const captured = { at: 550, done: 600, status: 200 };
  assert(completedInRecording(captured, 500, 600));
  assert(!completedInRecording({ ...captured, done: 601 }, 500, 600));
  assert(!completedInRecording({ ...captured, at: 499 }, 500, 600));
  assert(!completedInRecording({ ...captured, done: undefined }, 500, 600));
  assert(!completedInRecording({ ...captured, status: 403 }, 500, 600));
});

async function checkCaptureFailure(t, respond, reason) {
  const home = await mkdtemp(path.join(tmpdir(), 'estate-profile-test-'));
  const server = createServer(respond);
  server.listen(0, '127.0.0.1');
  t.after(async () => {
    const closed = once(server, 'close');
    server.close();
    server.closeAllConnections();
    await closed;
    await rm(home, { recursive: true, force: true });
  });
  await once(server, 'listening');
  const processes = ['host', 'plugin'].map((name) => ({
    name,
    url: new URL(`http://127.0.0.1:${server.address().port}/${name}/`),
  }));
  await assert.rejects(
    timedCapture(processes, {
      kind: 'trace',
      label: 'stalled',
      home,
      workload: () => assert.fail('Workload started before both recordings were ready'),
    }),
    reason,
  );
}

test(
  'capture readiness deadline cancels stalled goroutine response bodies',
  { timeout: 3000 },
  async (t) => {
    const probes = [];
    await checkCaptureFailure(
      t,
      (req, res) => {
        if (!req.url.endsWith('/goroutine?debug=1')) return;
        probes.push(once(res, 'close'));
        res.write('goroutine profile: total 3\n'); // Leave the body open.
      },
      /Timed out: (?:host|plugin) recording trace/,
    );
    assert.equal(probes.length, 2);
    await Promise.all(probes);
  },
);

test(
  'failed capture cancels unfinished readiness on both endpoints',
  { timeout: 3000 },
  async (t) => {
    let failing;
    const probes = [];
    await checkCaptureFailure(
      t,
      (req, res) => {
        if (req.url.startsWith('/host/trace?')) failing = res;
        if (req.url.endsWith('/goroutine?debug=1')) {
          probes.push(once(res, 'close'));
          res.write('goroutine profile: total 3\n');
        }
        if (failing && !failing.headersSent && probes.length === 2) failing.writeHead(503).end();
      },
      /host pprof trace\?seconds=\d+ HTTP 503/,
    );
    await Promise.all(probes);
  },
);
