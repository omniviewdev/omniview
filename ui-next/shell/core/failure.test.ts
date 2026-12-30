import { describe, expect, it } from 'vitest';
import { failureText } from './failure';

describe('the cause a plugin or the host wrote for a person', () => {
  it.each([
    // An upgrade: readiness, a hook, its time, a right it lacks.
    'resource Deployment/shop/web not ready. status: InProgress, message: Available: 1/3: context deadline exceeded',
    'release web failed, and has been rolled back due to rollback-on-failure being set: resource Deployment/shop/web not ready: context deadline exceeded',
    'pre-upgrade hooks failed: 1 error occurred: * timed out waiting for the condition',
    'post-install hooks failed: job migrate failed: BackoffLimitExceeded',
    'timed out waiting for the condition',
    'client rate limiter Wait returned an error: context deadline exceeded',
    'another operation (install/upgrade/rollback) is in progress',
    'secrets is forbidden: User "ana" cannot list resource "secrets" in API group "" in the zone "shop"',
    // What an API server answers.
    'failed calling webhook "validate.example.io": failed to call webhook: Post "https://admission.shop.svc:443/check": context deadline exceeded',
    'admission webhook "policy.example.io" denied the request: spec.tls: Required value',
    'error reading tls: secret "web-tls" not found',
    'Operation cannot be fulfilled on deployments.apps "web": the object has been modified; please apply your changes to the latest version and try again',
    'exceeded quota: compute, requested: limits.cpu=2, used: limits.cpu=8, limited: limits.cpu=8',
    'services "web" is forbidden: User "ana" cannot get resource "services" in API group "" in the zone "shop"',
    // How a drain ends.
    'Cannot evict web-1 as it would violate the disruption budget.',
    '3 evicted, 2 left: global timeout reached: 2m0s',
    // The install of a plugin.
    'The package was not installed: its checksum does not match.',
    'install acme: fetch the package: x509: certificate signed by unknown authority',
    // A program that says of another one that it could not be reached.
    'The app does not start: dial tcp 10.0.0.9:5432: connect: connection refused',
    'open the archive: rpc error: code = Unavailable desc = connection error',
    'connection refused',
    '',
  ])('is shown as it is: %s', (said) => {
    expect(failureText(said)).toEqual({ text: said });
  });
});

describe('the raw text of a connection', () => {
  it.each([
    ['context deadline exceeded', 'No answer in time'],
    ['context canceled', 'Canceled'],
    ['dial tcp 10.0.0.1:443: connect: connection refused', 'Connection refused'],
    ['dial tcp 10.0.0.1:443: connect: no route to host', 'No connection'],
    ['dial tcp: lookup api.example.io: no such host', 'Address not found'],
    ['dial tcp 10.0.0.1:443: i/o timeout', 'No answer in time'],
    ['connection refused: 10.0.0.1:443', 'Connection refused'],
    ['10.0.0.1:443: connect: connection refused', 'Connection refused'],
    [
      'Get "https://10.0.0.1/list?limit=500": dial tcp 10.0.0.1:443: connect: connection refused',
      'Connection refused',
    ],
    ['Post "https://10.0.0.1/check": context deadline exceeded', 'No answer in time'],
    [
      'rpc error: code = Unavailable desc = connection error: desc = "transport: Error while dialing: dial tcp 10.0.0.1:443: connect: connection refused"',
      'Connection refused',
    ],
    [
      'rpc error: code = Unavailable desc = connection error: desc = "transport: Error while dialing"',
      'No connection',
    ],
    ['x509: certificate signed by unknown authority', 'Certificate not accepted'],
    [
      'Get "https://10.0.0.1/version": tls: failed to verify certificate: x509: certificate has expired or is not yet valid: current time 2026-12-25T10:00:00Z is after 2026-12-24T10:00:00Z',
      'Certificate not accepted',
    ],
    ['EOF', 'Connection lost'],
    ['Get "https://10.0.0.1/version": EOF', 'Connection lost'],
    ['net/http: TLS handshake timeout', 'No answer in time'],
    ['read tcp 10.0.0.2:51234->10.0.0.1:443: read: connection reset by peer', 'Connection lost'],
    ['connection reset by peer', 'Connection lost'],
    ['write tcp 10.0.0.2:51234->10.0.0.1:443: write: broken pipe', 'Connection lost'],
    ['http2: client connection lost', 'Connection lost'],
    ['rpc error: code = Unavailable desc = error reading from server: EOF', 'Connection lost'],
    ['rpc error: code = DeadlineExceeded desc = context deadline exceeded', 'No answer in time'],
    ['rpc error: code = Canceled desc = context canceled', 'Canceled'],
    ['rpc error: code = PermissionDenied desc = ', 'Not allowed'],
  ])('is said in our words, with the original beside it: %s', (said, text) => {
    expect(failureText(said)).toEqual({ text, raw: said });
  });

  it.each([
    ['rpc error: code = Internal desc = The archive is full.', 'The archive is full.'],
    [
      'rpc error: code = NotFound desc = failed to pull image "registry.local/web:2.10.0"',
      'failed to pull image "registry.local/web:2.10.0"',
    ],
    [
      'rpc error: code = Unavailable desc = resource Deployment/shop/web not ready: context deadline exceeded',
      'resource Deployment/shop/web not ready: context deadline exceeded',
    ],
  ])('gives way to the sentence it carries: %s', (said, text) => {
    expect(failureText(said)).toEqual({ text, raw: said });
  });

  it.each([
    'rpc error: code = Internal desc = ',
    'Get "https://10.0.0.1/list": unsupported protocol scheme',
  ])('is never guessed at: %s', (said) => {
    expect(failureText(said)).toEqual({ text: said });
  });
});
