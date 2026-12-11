import assert from 'node:assert/strict';
import test from 'node:test';
import { readPath } from './estate-inventory.lib.mjs';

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
