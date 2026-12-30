import { test } from 'vitest';
import assert from 'node:assert/strict';
import { BINDING_ALLOW_LIST, buildAllowList, SERVICE_DOMAINS } from '../bindingOps';
import { BINDING_NAMES } from '../bindingNames.gen';
import { OP_DOMAINS } from '../registry';
import { opFor } from '../bindingTracer';

const services = new Set(
  Object.values(BINDING_NAMES).map((name) => name.slice(0, name.indexOf('.'))),
);

test('every service the table places in a domain still exists, and every domain is declared', () => {
  for (const [service, domain] of Object.entries(SERVICE_DOMAINS)) {
    assert.ok(services.has(service), `${service} is not in bindingNames.gen.ts: renamed in Go?`);
    assert.ok(
      (OP_DOMAINS as readonly string[]).includes(domain),
      `${domain} is not an omniview.op.domain value`,
    );
  }
});

test('the allow-list holds every generated method once, named as the table names it', () => {
  const names = Object.values(BINDING_NAMES);
  assert.equal(Object.keys(BINDING_ALLOW_LIST).length, new Set(names).size);
  for (const name of names) {
    assert.equal(BINDING_ALLOW_LIST[name].name, name);
  }

  assert.equal(opFor(BINDING_ALLOW_LIST, '_resource_servicewrapper', 'Get').domain, 'resource');
  assert.equal(
    opFor(
      BINDING_ALLOW_LIST,
      'SettingsService',
      Object.values(BINDING_NAMES)
        .find((n) => n.startsWith('SettingsService.'))!
        .split('.')[1],
    ).domain,
    'settings',
  );
});

test('a service no domain names is other; an unknown method is other/other', () => {
  const allow = buildAllowList({ 1: 'NewService.Do', 2: 'not-qualified' });
  assert.deepEqual({ ...allow }, { 'NewService.Do': { domain: 'other', name: 'NewService.Do' } });
  assert.deepEqual(opFor(allow, 'NewService', 'Other'), { domain: 'other', name: 'other' });
});
