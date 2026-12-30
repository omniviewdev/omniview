import type { Value, WriteOnlyValues } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { keepingWithheld, withheldOf, withholdWriteOnly } from './withheld';

const text = (value: string): Value => ({ kind: 'string', value });
const map = (value: Record<string, Value>): Value => ({ kind: 'map', value });
const field = (Name: string) => ({ Kind: 'field' as const, Name });
/** The names a schema declares, as the form asks of them. */
const declared = (path: readonly string[]) =>
  ['creds', 'creds/username', 'creds/password', 'token', 'keys'].includes(path.join('/'));

const verdict: WriteOnlyValues = {
  paths: [
    [field('creds')],
    [field('token')],
    [field('keys'), { Kind: 'mapValue', Except: ['shown'] }],
  ],
};
const places = withheldOf(verdict);
const stored = map({
  creds: map({ username: text('ops'), password: text('hush') }),
  token: text('hush'),
  keys: map({ shown: text('seen'), main: text('hush') }),
});

describe('the write-only values of a record', () => {
  it('are not the members a schema names beside those it does not', () => {
    const { body, held } = withholdWriteOnly(
      map({ keys: map({ shown: text('seen'), main: text('hush') }) }),
      places,
    );
    expect(held).toBe(true);
    expect(body).toEqual(map({ keys: map({ shown: text('seen') }) }));
  });

  it('are changed one typed value at a time, so that an object keeps what was not typed', () => {
    expect(
      keepingWithheld(
        [{ path: ['creds'], value: map({ password: text('new'), username: text('') }) }],
        stored,
        places,
        declared,
      ),
    ).toEqual([{ path: ['creds', 'password'], value: text('new') }]);
  });

  it.each([
    ['a list', { path: ['creds'], value: { kind: 'list', value: [] } satisfies Value }],
    ['taken away', { path: ['creds'], value: undefined }],
    ['nothing in the place of a map', { path: ['creds'], value: text('flat') }],
  ])('are not written over by %s', (_case, edit) => {
    expect(keepingWithheld([edit], stored, places, declared)).toEqual({ path: edit.path });
  });

  it('are not written over by a name a person adds that is already stored', () => {
    expect(
      keepingWithheld([{ path: ['keys', 'main'], value: text('new') }], stored, places, declared),
    ).toEqual({ path: ['keys', 'main'], stored: true });
    expect(
      keepingWithheld([{ path: ['keys', 'other'], value: text('new') }], stored, places, declared),
    ).toEqual([{ path: ['keys', 'other'], value: text('new') }]);
  });
});
