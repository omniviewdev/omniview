import assert from 'node:assert/strict';
import test from 'node:test';
import { readPath, summarizeGateReads } from './estate-inventory.lib.mjs';

const roles = '/apis/rbac.authorization.k8s.io/v1/clusterroles';
const account = '/api/v1/namespaces/kube-public/serviceaccounts/default';

test('kind gate admits paged List and exact Get without logging cursor or encoded name', () => {
  assert.equal(readPath('GET', `${roles}?limit=128&continue=opaque`), roles);
  assert.equal(readPath('GET', `${roles}/system%3Acontroller%3acertificate-controller`), `${roles}/system:controller:certificate-controller`);
  assert.equal(readPath('GET', account), account);
});

test('kind gate excludes writes, private reads and Kubernetes forwarding subresources', () => {
  for (const method of ['POST', 'PUT', 'PATCH', 'DELETE', 'CONNECT']) {
    assert.equal(readPath(method, account), null, method);
  }
  for (const uri of [
    '/api/v1/namespaces/default/secrets', `${account}/token`,
    '/api/v1/namespaces/default/Secrets',
    '/api/v1/namespaces/default/pods/example/exec', '/api/v1/nodes/example/proxy/metrics',
    '/api/v1/namespaces/default/pods/example/attach', '/api/v1/namespaces/default/pods/example/portforward',
    '/api/v1/%2e%2e/api/v1/secrets', '/api/v1/../apis', '/api/v1/nodes/example%2fproxy/metrics',
    '//127.0.0.1:1234/version', 'https://127.0.0.1:1234/version',
  ]) {
    assert.equal(readPath('GET', uri), null, uri);
  }
});

test('window diagnostics preserve List/Get/Watch distinction without leaking resource names', () => {
  const ns = '/api/v1/namespaces/private-namespace';
  const event = (pathname, flags) => ({ at: 501, pathname, status: 200, ...flags });
  const requests = [
    event('/version', { at: 498 }),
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

test('quiet profiles distinguish one existing-watch liveness probe from resource and other traffic', () => {
  const pods = '/api/v1/namespaces/private-namespace/pods';
  const open = { pathname: pods, watch: true, at: 450, status: 200 };
  const probe = { pathname: '/version', bare: true, at: 501, status: 200 };
  const options = { allowSourceHealth: true };
  const clean = summarizeGateReads([{ requests: [open, probe] }], 500, 600, options);
  assert.deepEqual(clean, { unexpected: '', sourceProbes: 1 });

  const mixed = summarizeGateReads([
    { requests: [
      open, probe, { ...probe, at: 502 }, { ...probe, bare: false },
      { ...probe, pathname: `${pods}/version` }, { ...probe, pathname: pods, limit: 128 },
      { ...open, at: 504 },
    ] },
    { requests: [probe] },
  ], 500, 600, options);
  assert.equal(mixed.sourceProbes, 1);
  assert.match(mixed.unexpected, /^6 request\(s\):/);
  assert.match(mixed.unexpected, /Get pods .*Paged List pods .*Watch pods .*route 2.*bare version probe/);
  const retired = summarizeGateReads([{ requests: [{ ...open, closed: 499 }, probe] }], 500, 600, options);
  assert.equal(retired.sourceProbes, 0);
  assert.match(retired.unexpected, /bare version probe/);
});
