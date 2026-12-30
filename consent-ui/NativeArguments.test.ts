import { describe, expect, it } from 'vitest';
import asked from '../backend/pkg/actions/testdata/command/consent.json?raw';
import { readNativeDetails } from './NativeArguments';

// What the host's Go asks the question of a command of a resource with (`backend/pkg/actions/command_window_test.go`), read by the page's own decoder.
const read = (argumentsJSON: string) =>
  readNativeDetails('command', {
    argumentsJSON,
    incarnation: '',
    label: 'Purge',
    effect: 'destructive',
    target: {
      Provider: 'cogs',
      Connection: 'west',
      ResourceType: '',
      Object: '',
      Action: 'cogs/purge',
      Scope: null,
    },
  });

describe('the arguments of a command of a resource', () => {
  it('are read, with the resource the host was told', () => {
    expect(read(asked.trim())).toMatchObject({
      kind: 'command',
      point: 'host/resource-item',
      label: 'Purge cog',
      targetLabel: 'Wheel',
    });
  });

  it.each([
    ['another member', '{"plugin":"owner","key":"key-first","verified":true}'],
    ['no key', '{"plugin":"owner"}'],
    ['no plugin', '{"key":"key-first","plugin":""}'],
    ['no object', '"key-first"'],
  ])('are refused where the resource has %s', (_name, resource) => {
    expect(
      read(asked.trim().replace('{"plugin":"owner","key":"key-first"}', resource)),
    ).toBeUndefined();
  });
});
