import { afterEach, test } from 'vitest';
import assert from 'node:assert/strict';
import * as runtime from '@wailsio/runtime';
import * as wails from '../wailsCall';

// What the generated bindings import (tracedWailsCall.ts): the runtime's API with a `Call.ByID` that the tracer can hold.
let uninstall: (() => void) | undefined;
afterEach(() => {
  uninstall?.();
  uninstall = undefined;
});

const RuntimeCall = runtime.Call;

test('re-exports the runtime: everything but Call is the runtime\'s own, and Call keeps its other members', () => {
  assert.equal(wails.CancellablePromise, runtime.CancellablePromise);
  assert.equal(wails.Create, runtime.Create);
  assert.equal(wails.Events, runtime.Events);
  assert.equal(wails.Call.ByName, RuntimeCall.ByName);
  assert.notEqual(wails.Call.ByID, RuntimeCall.ByID);
  assert.ok(Object.isFrozen(wails.Call));
});

test('ByID is the runtime\'s until a tracer is installed, then the tracer\'s, and the runtime\'s again once it is uninstalled', () => {
  const seen: unknown[][] = [];
  const result = wails.installCallTracer((byID) => {
    assert.equal(byID, RuntimeCall.ByID, 'the tracer wraps the runtime\'s own ByID');
    return (id, ...args) => {
      seen.push([id, ...args]);
      return 'traced';
    };
  });
  uninstall = result.uninstall;
  assert.equal(result.installed, true);
  assert.equal(wails.Call.ByID(7, 'a', 2), 'traced');
  assert.deepEqual(seen, [[7, 'a', 2]]);

  result.uninstall();
  // The slot is free again (the runtime's ByID needs a host, so it is not called here): a new tracer installs.
  const next = wails.installCallTracer((byID) => byID);
  uninstall = next.uninstall;
  assert.equal(next.installed, true);
  assert.equal(seen.length, 1);
});

test('a second install while one stands is refused, so two tracers never stack', () => {
  const first = wails.installCallTracer(() => () => 'first');
  uninstall = first.uninstall;
  const second = wails.installCallTracer(() => () => 'second');
  assert.equal(second.installed, false);
  assert.equal(wails.Call.ByID(1), 'first');
  second.uninstall();
  assert.equal(wails.Call.ByID(1), 'first', 'the refused install\'s uninstall changes nothing');
});
