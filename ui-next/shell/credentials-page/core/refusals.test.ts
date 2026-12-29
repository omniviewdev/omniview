import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { rowsOf } from './model';
import { bindingsOf, credentialsOf } from './read';
import type { ConnectionNames, PluginFacts } from './types';
import { REFUSALS } from './words';

// Why the host refused to start a connection on a credential, in the page's words: the window's connection store keeps the host's code (its sentences are longer than a line that is safe to show), the page words it by the code, and a code it has no
// words for says nothing.

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..');

const facts: PluginFacts = {
  id: 'atlas',
  name: 'Atlas',
  running: true,
  credentials: credentialsOf([
    {
      id: 'a',
      type: 'core.bearer/v1',
      label: 'ci-token',
      created: '2026-12-01T09:30:00.000Z',
      updated: '2026-12-01T09:30:00.000Z',
      revision: 1,
      status: 'ready',
      kind: 'stored',
    },
  ]),
  bindings: bindingsOf([
    {
      connection: 'mirror',
      slot: 'api',
      credential: 'a',
      exists: true,
      status: 'ready',
      damaged: false,
    },
  ]),
  damaged: [],
  problem: undefined,
};

/** The window's connections: `mirror` fails to start, with the host's code when one is given. */
const names = (code: string | undefined, listed = true): ConnectionNames => ({
  loaded: true,
  find: (plugin, key) =>
    listed && plugin === 'atlas' && key === 'mirror'
      ? {
          name: 'Mirror',
          face: { role: 'error', word: 'Connection failed' },
          connected: false,
          code,
        }
      : undefined,
  of: () => [],
});

describe('why the host refused to start a connection on a credential', () => {
  it('has words for each refusal of a credential at a start, by codes the host spells, in a title and one line', () => {
    const host = readFileSync(path.join(repo, 'backend/pkg/apperror/resource.go'), 'utf8');
    expect(Object.keys(REFUSALS).sort()).toEqual([
      'CREDENTIAL_AUDIENCE_MISMATCH',
      'CREDENTIAL_ISSUER_UNAVAILABLE',
      'CREDENTIAL_RECORD_DAMAGED',
      'CREDENTIAL_TARGET_MISMATCH',
    ]);
    for (const [code, { label, line }] of Object.entries(REFUSALS)) {
      expect({ code, spelledByHost: host.includes(`"${code}"`) }).toEqual({
        code,
        spelledByHost: true,
      });
      expect(label.length).toBeLessThanOrEqual(32);
      expect(line.length).toBeLessThanOrEqual(80);
    }
  });

  it("says why a connection that uses the credential was refused, in the page's words for the host's code", () => {
    const [audience] = rowsOf(facts, names('CREDENTIAL_AUDIENCE_MISMATCH'));
    expect(audience?.usedBy[0]).toMatchObject({
      name: 'Mirror',
      refusal: {
        label: 'Not valid for this server',
        line: 'Use another credential, or point the connection at the server it was issued for.',
      },
    });
    const [target] = rowsOf(facts, names('CREDENTIAL_TARGET_MISMATCH'));
    expect(target?.usedBy[0]?.refusal?.label).toBe('Approved for another server');
  });

  it('says a connection may be approved again only where the host refused it for a server that is not the one that was approved: binding the credential again is the answer to that, and to nothing else', () => {
    expect(rowsOf(facts, names('CREDENTIAL_TARGET_MISMATCH'))[0]?.usedBy[0]?.approvable).toBe(true);
    for (const code of [
      'CREDENTIAL_AUDIENCE_MISMATCH',
      'CREDENTIAL_ISSUER_UNAVAILABLE',
      'CREDENTIAL_RECORD_DAMAGED',
      'UNAUTHORIZED',
      undefined,
    ]) {
      expect(rowsOf(facts, names(code))[0]?.usedBy[0]?.approvable).toBe(false);
    }

    expect(
      rowsOf(facts, names('CREDENTIAL_TARGET_MISMATCH', false))[0]?.usedBy[0]?.approvable,
    ).toBe(false);
  });

  it('says nothing for a code the page has no words for, for a connection with none, and for one the window does not list', () => {
    expect(rowsOf(facts, names('UNAUTHORIZED'))[0]?.usedBy[0]?.refusal).toBeUndefined();
    expect(rowsOf(facts, names(undefined))[0]?.usedBy[0]?.refusal).toBeUndefined();
    expect(rowsOf(facts, names('CREDENTIAL_AUDIENCE_MISMATCH', false))[0]?.usedBy[0]).toMatchObject(
      { known: 'unlisted', refusal: undefined },
    );
    // An inherited member of an object is no code.
    expect(rowsOf(facts, names('constructor'))[0]?.usedBy[0]?.refusal).toBeUndefined();
    expect(rowsOf(facts, names('__proto__'))[0]?.usedBy[0]?.refusal).toBeUndefined();
  });
});
