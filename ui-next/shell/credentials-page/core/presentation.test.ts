import { describe, expect, it } from 'vitest';
import { declaredOf } from './entry';
import { issuersOf } from './issuers';
import { rowsOfAll } from './model';
import { NO_WORDS, presentationOf } from './presentation';
import { bindingsOf, credentialsOf } from './read';
import { slotRowsOf } from './slots';
import { typeTitle } from './titles';
import type { ConnectionNames, PluginFacts, WireDeclarations, WireIssuer } from './types';

// What a type, a slot, an issuer and an input are called to a person: the words a plugin declares first, the page's own after, and the id or the name last.

const declarations = (over: Partial<WireDeclarations>): WireDeclarations => ({
  reason: '',
  maxLabelBytes: 256,
  types: [],
  slots: [],
  ...over,
});
const wireIssuer = (over: Partial<WireIssuer>): WireIssuer => ({
  plugin: 'vault',
  issuer: 'tokens',
  produces: 'core.bearer/v1',
  serving: true,
  reason: '',
  ...over,
});

describe('presentationOf: what a person calls a type, a slot, an issuer and an input', () => {
  it("says each by the words a plugin declares, and by the page's own words or the name where none is declared", () => {
    const words = presentationOf(
      new Map([
        [
          'atlas',
          declaredOf(
            declarations({
              types: [
                { id: 'core.bearer/v1', title: 'Deploy token', fields: [] },
                { id: 'core.basic/v1', fields: [] },
              ],
              slots: [
                { name: 'api', accepts: [], title: 'API access' },
                { name: 'plain', accepts: [] },
              ],
            }),
          ),
        ],
      ]),
      issuersOf([
        wireIssuer({
          title: 'Short-lived tokens',
          inputs: [
            { name: 'login', accepts: [], title: 'Vault login' },
            { name: 'other', accepts: [] },
          ],
        }),
      ]),
    );
    expect(words.typeTitle('core.bearer/v1')).toBe('Deploy token');
    expect(words.typeTitle('core.basic/v1')).toBe(typeTitle('core.basic/v1'));
    expect(words.typeTitle('vendor.engine/v1')).toBe(typeTitle('vendor.engine/v1'));
    expect(words.slotTitle('atlas', 'api')).toBe('API access');
    expect(words.slotTitle('atlas', 'plain')).toBe('plain');
    expect(words.issuerTitle('vault', 'tokens')).toBe('Short-lived tokens');
    expect(words.inputTitle('vault', 'tokens', 'login')).toBe('Vault login');
    expect(words.inputTitle('vault', 'tokens', 'other')).toBe('other');
  });

  it('says what no plugin declared as a page that read nothing does', () => {
    const words = presentationOf(new Map(), []);
    expect(words.typeTitle('core.bearer/v1')).toBe(NO_WORDS.typeTitle('core.bearer/v1'));
    expect(words.slotTitle('atlas', 'api')).toBe('api');
    expect(words.issuerTitle('vault', 'tokens')).toBe('tokens');
    expect(words.inputTitle('vault', 'tokens', 'login')).toBe('login');
  });

  it('keeps a slot of one plugin apart from the slot of the same name of another, and an input of one issuer from the input of the same name of another', () => {
    const words = presentationOf(
      new Map([
        [
          'atlas',
          declaredOf(declarations({ slots: [{ name: 'api', accepts: [], title: 'Atlas API' }] })),
        ],
        [
          'borealis',
          declaredOf(
            declarations({ slots: [{ name: 'api', accepts: [], title: 'Borealis API' }] }),
          ),
        ],
      ]),
      issuersOf([
        wireIssuer({
          issuer: 'one',
          inputs: [{ name: 'login', accepts: [], title: 'First login' }],
        }),
        wireIssuer({
          issuer: 'two',
          inputs: [{ name: 'login', accepts: [], title: 'Second login' }],
        }),
      ]),
    );
    expect(words.slotTitle('atlas', 'api')).toBe('Atlas API');
    expect(words.slotTitle('borealis', 'api')).toBe('Borealis API');
    expect(words.inputTitle('vault', 'one', 'login')).toBe('First login');
    expect(words.inputTitle('vault', 'two', 'login')).toBe('Second login');
  });

  it('titles a type once for all plugins, by the first that declares it', () => {
    const words = presentationOf(
      new Map([
        [
          'atlas',
          declaredOf(
            declarations({ types: [{ id: 'vendor.k/v1', title: 'First key', fields: [] }] }),
          ),
        ],
        [
          'borealis',
          declaredOf(
            declarations({ types: [{ id: 'vendor.k/v1', title: 'Second key', fields: [] }] }),
          ),
        ],
      ]),
      [],
    );
    expect(words.typeTitle('vendor.k/v1')).toBe('First key');
  });
});

describe('the words of a slot, where the rows of the connections hold them', () => {
  const declared = declaredOf(
    declarations({
      types: [{ id: 'vendor.k/v1', title: 'Vendor key', fields: [] }],
      slots: [
        {
          name: 'api',
          accepts: ['core.bearer/v1'],
          title: 'API access',
          description: 'Reaches the deploy API.',
        },
        { name: 'deploy', accepts: ['core.basic/v1', 'vendor.k/v1'] },
      ],
    }),
  );
  const words = presentationOf(new Map([['atlas', declared]]), []);
  const facts: PluginFacts = {
    id: 'atlas',
    name: 'Atlas',
    running: true,
    credentials: credentialsOf([
      {
        id: 'a',
        label: 'deploy token',
        type: 'core.bearer/v1',
        created: '2026-12-01T09:30:00.000Z',
        updated: '2026-12-01T09:30:00.000Z',
        revision: 1,
        status: 'ready',
        kind: 'stored',
      },
    ]),
    bindings: bindingsOf([
      {
        connection: 'production',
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
  const names: ConnectionNames = {
    loaded: true,
    find: (plugin, key) =>
      plugin === 'atlas' && key === 'production'
        ? { name: 'Production', face: { role: 'healthy', word: 'Connected' }, connected: true }
        : undefined,
    of: () => [{ key: 'production', name: 'Production', connected: true }],
  };
  const rows = slotRowsOf(
    rowsOfAll([facts], names, new Set(), words),
    [{ id: 'atlas', name: 'Atlas' }],
    names.of,
    (plugin) => (plugin === 'atlas' ? declared.slots : []),
    words,
  );

  it('shows a slot by the title its plugin declares and says what it is for, in the row of what is bound to it and in the row of a slot nothing is bound to', () => {
    expect(rows.find((row) => row.slot === 'api')).toMatchObject({
      slotTitle: 'API access',
      slotNote: 'Reaches the deploy API.',
    });
    expect(rows.find((row) => row.slot === 'deploy')).toMatchObject({
      slotTitle: 'deploy',
      slotNote: '',
      bound: undefined,
    });
  });

  it('says the types a slot takes by their titles', () => {
    expect(rows.find((row) => row.slot === 'api')?.takes).toEqual([typeTitle('core.bearer/v1')]);
    expect(rows.find((row) => row.slot === 'deploy')?.takes).toEqual([
      typeTitle('core.basic/v1'),
      'Vendor key',
    ]);
  });
});
