import { describe, expect, it } from 'vitest';
import { readIncompatibility } from '../../../plugins/loader/failure';
import { stateOf } from './state';
import type { Installed } from './types';

// A plugin the host refused for its contract.json says which way it does not fit, on its chip, title and sentence.

const refused = (unfit: unknown, waitsFor?: string): Installed => ({
  id: 'alpha',
  name: 'Alpha',
  version: '1.0.0',
  versionIdentity: '1.0.0',
  revision: 'r',
  installedAt: '',
  description: '',
  publisher: '',
  license: '',
  category: '',
  repository: '',
  website: '',
  tags: [],
  requires: [],
  capabilities: [],
  declarationsKnown: true,
  undeclaredCapabilities: [],
  unservedCapabilities: [],
  iconUrl: '',
  hasSettings: false,
  builtin: false,
  enabled: true,
  devMode: false,
  releaseChannel: '',
  phase: 'Failed',
  incompatible: readIncompatibility(
    { pluginProtocol: 1, accepted: { oldest: 1, newest: 1 }, wire: true, contract: true, waitsFor },
    unfit,
  ),
});

const of = (installed: Installed) => stateOf({ installed, entry: undefined, removing: false });

describe('a plugin that does not fit', () => {
  it.each([
    ['too-new', 'Needs newer Omniview', 'Alpha needs a newer Omniview', true],
    ['too-old', 'Plugin needs update', 'Alpha needs an update', undefined],
    ['missing', 'Not compatible', 'Alpha uses something this Omniview does not have', undefined],
  ])('%s: chip, title and whose update it needs', (fit, word, title, needsOmniview) => {
    expect(of(refused({ fit, lacks: [] }))).toMatchObject({
      kind: 'incompatible',
      word,
      title,
      needsOmniview,
      faulted: true,
    });
  });

  it('names the key of a later manifest', () => {
    expect(
      of(refused({ fit: 'too-new', lacks: [{ surface: 'plugin.yaml', item: 'key:sparkles' }] }))
        .sentence,
    ).toBe(
      'plugin.yaml has "sparkles", which this Omniview does not know. Update Omniview, or install an earlier version of this plugin.',
    );
  });

  it('a value of a newer host says the plain sentence', () => {
    expect(of(refused({ fit: 'sideways' }))).toMatchObject({
      kind: 'incompatible',
      sentence: 'This plugin was built for a different version of Omniview.',
    });
  });

  it('one that waits says whom for, and that the app is what needs the update', () => {
    expect(of(refused({ fit: 'too-new' }, 'beta'))).toMatchObject({
      word: 'Waiting',
      waitsFor: 'beta',
      needsOmniview: true,
      sentence: 'Waits for beta, which needs a newer Omniview.',
    });
  });

  it('one whose owner lacks a part says so, and not that it needs an update', () => {
    expect(of(refused({ fit: 'missing' }, 'beta'))).toMatchObject({
      word: 'Waiting',
      sentence: 'Waits for beta, which uses something this Omniview does not have.',
    });
  });

  it('knows which way from the event alone', () => {
    const facts = readIncompatibility({
      pluginProtocol: 1,
      accepted: { oldest: 1, newest: 1 },
      wire: true,
      contract: true,
      fit: 'too-new',
    });
    expect(of({ ...refused(undefined), incompatible: facts })).toMatchObject({
      word: 'Needs newer Omniview',
      needsOmniview: true,
    });
  });

  it('keeps names short and on one line, and at most five', () => {
    const facts = refused({
      fit: 'too-new',
      lacks: Array.from({ length: 9 }, () => ({
        surface: 'host/kit@0',
        item: `export:${'x'.repeat(300)}\n`,
      })),
      more: 4,
    }).incompatible;
    expect(facts?.unfit?.lacks).toHaveLength(5);
    expect(facts?.unfit?.lacks[0]?.item).toHaveLength(128);
    expect(facts?.unfit?.more).toBe(4);
  });
});
