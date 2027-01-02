import { describe, expect, it } from 'vitest';
import {
  classify,
  incompatibleFailure,
  unloadedFailure,
  type PlainGoneCause,
} from '../../../plugins/loader/failure';
import type { PluginEntry } from '../../../plugins/loader/pluginStore';
import { acme } from '../../../plugins/testing';
import { stateOf } from './state';
import type { Installed } from './types';

// The one state of a plugin, as the page says it: from the phase the host holds it in, whether the person turned it off, and what the window's plugin store says of its interface (the same entries the rail reads, so
// the page and the rail cannot say two things of one plugin). Every word and sentence here is the host's own: nothing of the plugin's own text, and nothing the page would have to guess.

const plugin = (patch: Partial<Installed> = {}): Installed => ({
  id: 'alpha',
  name: 'Alpha Metrics',
  version: '1.8.2',
  versionIdentity: '1.8.2',
  revision: 'fixture-alpha',
  installedAt: '',
  description: 'Dashboards and data sources for the alpha service.',
  publisher: 'Fixture Labs',
  license: 'Apache-2.0',
  category: 'Monitoring',
  repository: '',
  website: '',
  tags: [],
  requires: [],
  capabilities: ['resource'],
  declarationsKnown: true,
  undeclaredCapabilities: [],
  unservedCapabilities: [],
  iconUrl: '',
  hasSettings: false,
  builtin: false,
  enabled: true,
  devMode: false,
  releaseChannel: '',
  phase: 'Running',
  ...patch,
});

const ready: PluginEntry = {
  id: 'alpha',
  name: 'Alpha Metrics',
  phase: 'ready',
  contribution: acme(),
};
const loading: PluginEntry = { id: 'alpha', name: 'Alpha Metrics', phase: 'loading' };
const gone = (cause: PlainGoneCause): PluginEntry => ({
  id: 'alpha',
  name: 'Alpha Metrics',
  phase: 'failed',
  failure: unloadedFailure(cause),
});
const broken: PluginEntry = {
  id: 'alpha',
  name: 'Alpha Metrics',
  phase: 'failed',
  failure: classify(new Error('boom')),
};

describe('a plugin the host holds', () => {
  it('running has no word to say: a healthy plugin has no state', () => {
    expect(stateOf({ installed: plugin(), entry: undefined, removing: false })).toMatchObject({
      kind: 'running',
      word: '',
      tone: 'success',
      busy: false,
      faulted: false,
      title: 'Alpha Metrics is running',
    });
  });

  it.each([
    ['with its interface ready', ready],
    [
      "with its interface still loading, which is the window's business and no state of the plugin",
      loading,
    ],
  ])('running is running %s', (_name, entry) => {
    expect(stateOf({ installed: plugin(), entry, removing: false })).toMatchObject({
      kind: 'running',
      word: '',
    });
  });

  it.each(['Starting', 'Validating', 'Installing', 'Building'])(
    'in the phase %s is starting, which is work and no fault',
    (phase) => {
      expect(
        stateOf({ installed: plugin({ phase }), entry: undefined, removing: false }),
      ).toMatchObject({
        kind: 'starting',
        word: 'Starting',
        tone: 'neutral',
        busy: true,
        faulted: false,
      });
    },
  );

  it('recovering from a crash says so: the host is starting it again', () => {
    expect(
      stateOf({ installed: plugin({ phase: 'Recovering' }), entry: undefined, removing: false }),
    ).toMatchObject({ kind: 'starting', word: 'Recovering', busy: true, faulted: false });
  });

  it('degraded says it is running with errors', () => {
    expect(
      stateOf({ installed: plugin({ phase: 'Degraded' }), entry: undefined, removing: false }),
    ).toMatchObject({
      kind: 'degraded',
      word: 'Degraded',
      tone: 'warning',
      busy: false,
      title: 'Alpha Metrics is running with errors',
    });
  });

  it('stopping is work', () => {
    expect(
      stateOf({ installed: plugin({ phase: 'Stopping' }), entry: undefined, removing: false }),
    ).toMatchObject({ kind: 'stopping', word: 'Stopping', busy: true });
  });

  it.each(['Stopped', 'Installed'])(
    'stopped in the phase %s, enabled, is stopped: it is not running and it was not turned off',
    (phase) => {
      expect(
        stateOf({ installed: plugin({ phase }), entry: undefined, removing: false }),
      ).toMatchObject({
        kind: 'stopped',
        word: 'Stopped',
        tone: 'neutral',
        busy: false,
        faulted: false,
        title: 'Alpha Metrics is stopped',
      });
    },
  );

  it('turned off is disabled, whatever phase the host holds it in', () => {
    for (const phase of ['Installed', 'Stopped', 'Stopping', 'Running']) {
      expect(
        stateOf({
          installed: plugin({ enabled: false, phase }),
          entry: undefined,
          removing: false,
        }),
      ).toMatchObject({
        kind: 'disabled',
        word: 'Disabled',
        tone: 'neutral',
        busy: false,
        faulted: false,
        title: 'Alpha Metrics is disabled',
      });
    }
  });

  it("whose start failed says it did not start, in the host's sentence", () => {
    expect(
      stateOf({ installed: plugin({ phase: 'Failed' }), entry: undefined, removing: false }),
    ).toMatchObject({
      kind: 'failed',
      word: 'Did not start',
      tone: 'error',
      cause: 'failed',
      faulted: true,
      sentence: unloadedFailure('failed').message,
    });
  });

  it('whose development build failed says the build failed', () => {
    expect(
      stateOf({
        installed: plugin({ phase: 'BuildFailed', devMode: true }),
        entry: undefined,
        removing: false,
      }),
    ).toMatchObject({
      kind: 'failed',
      word: 'Build failed',
      cause: 'build',
      faulted: true,
      sentence: "The development build failed, so the plugin can't start.",
    });
  });

  it('being uninstalled is removing', () => {
    expect(
      stateOf({ installed: plugin({ phase: 'Uninstalling' }), entry: undefined, removing: false }),
    ).toMatchObject({ kind: 'removing', word: 'Removing', busy: true });
  });

  it('in a phase this version does not know says it does not know, and claims nothing', () => {
    expect(
      stateOf({ installed: plugin({ phase: 'Levitating' }), entry: undefined, removing: false }),
    ).toMatchObject({
      kind: 'unknown',
      word: 'Unknown',
      tone: 'neutral',
      busy: false,
      faulted: false,
    });
  });
});

describe("what the window says of the plugin's interface is the rail's word", () => {
  it.each<[PlainGoneCause, string, boolean, string]>([
    ['crashed', 'Stopped', true, 'failed'],
    ['reloaded', 'Starting again', false, 'starting'],
    ['failed', 'Did not start', true, 'failed'],
    ['timeout', 'Timed out', true, 'failed'],
  ])('a plugin that is gone because it %s says %s (a fault: %s)', (cause, word, faulted, kind) => {
    expect(stateOf({ installed: plugin(), entry: gone(cause), removing: false })).toMatchObject({
      kind,
      word,
      faulted,
      cause,
      sentence: unloadedFailure(cause).message,
      busy: cause === 'reloaded',
    });
  });

  it('a plugin that needs a newer Omniview says which in its title', () => {
    const refused: PluginEntry = {
      id: 'alpha',
      name: 'Alpha Metrics',
      phase: 'failed',
      failure: incompatibleFailure({
        pluginProtocol: 1,
        accepted: { oldest: 1, newest: 1 },
        minOmniview: { major: 0, minor: 37, patch: 0 },
      }),
    };

    expect(
      stateOf({ installed: plugin({ phase: 'Failed' }), entry: refused, removing: false }),
    ).toMatchObject({
      kind: 'incompatible',
      title: 'Alpha Metrics needs Omniview 0.37 or newer',
      needsOmniview: true,
    });
  });

  it("a plugin the host refused for the protocol it speaks says update required in the rail's word and the host's sentence with both versions, and is of its own kind so that no Retry is drawn for it (S4)", () => {
    const refused: PluginEntry = {
      id: 'alpha',
      name: 'Alpha Metrics',
      phase: 'failed',
      failure: incompatibleFailure({ pluginProtocol: 2, accepted: { oldest: 1, newest: 1 } }),
    };

    expect(
      stateOf({ installed: plugin({ phase: 'Failed' }), entry: refused, removing: false }),
    ).toEqual({
      kind: 'incompatible',
      word: 'Update required',
      tone: 'error',
      busy: false,
      cause: 'incompatible',
      title: 'Alpha Metrics is not compatible with this version of Omniview',
      sentence:
        'This plugin was built for a different version of Omniview. It uses plugin protocol 2; this Omniview accepts protocol 1.',
      faulted: true,
    });
  });

  it("a plugin the host refused for its id says why in the host's sentence and the rule, with the id quoted, and is of its own cause so that no Retry is drawn for it", () => {
    const rule = 'plugin id must not contain an underscore';
    const state = stateOf({
      installed: plugin({ id: 'acme_widgets', phase: 'Failed', idRefusal: rule }),
      entry: undefined,
      removing: false,
    });

    expect(state).toEqual({
      kind: 'failed',
      word: 'Not valid',
      tone: 'error',
      busy: false,
      cause: 'id-refused',
      title: 'Alpha Metrics cannot run on this version of Omniview',
      sentence: `This plugin's id "acme_widgets" is not valid for this version of Omniview: ${rule}.`,
      faulted: true,
    });
  });

  it("a plugin held back on an installation that was cut off says so, whatever its phase and the person's choice", () => {
    const held = (enabled: boolean) =>
      stateOf({
        installed: plugin({ phase: 'Failed', enabled, interrupted: 'restore' }),
        entry: undefined,
        removing: false,
      });

    expect(held(true)).toEqual({
      kind: 'failed',
      word: 'Held back',
      tone: 'error',
      busy: false,
      cause: 'interrupted',
      title: 'Alpha Metrics is held back',
      sentence: 'Its installation was cut off and Omniview could not finish it.',
      faulted: true,
    });
    expect(held(false)).toMatchObject({ cause: 'interrupted' });
  });

  it('quotes the id as inert text, whatever it holds, and cuts it', () => {
    const sentence = stateOf({
      installed: plugin({
        id: `a"\n<b>${'x'.repeat(100)}`,
        phase: 'Failed',
        idRefusal: 'plugin id must be lower case letters',
      }),
      entry: undefined,
      removing: false,
    }).sentence;

    expect(sentence).not.toContain('\n');
    expect(sentence).toContain('\\n');
    expect(sentence.length).toBeLessThan(260);
  });

  it('cuts the id at 64 code points, never inside a character', () => {
    const quoted = (id: string) =>
      stateOf({
        installed: plugin({
          id,
          phase: 'Failed',
          idRefusal: 'plugin id must be lower case letters',
        }),
        entry: undefined,
        removing: false,
      }).sentence;
    const point = '\u{1F600}';

    expect(quoted(point.repeat(64))).toContain(`"${point.repeat(64)}"`);
    const cut = quoted(point.repeat(70));
    expect(cut).toContain(`"${point.repeat(63)}…"`);
    expect(cut).not.toMatch(/\\ud[89a-f][0-9a-f]{2}/i);
  });

  it('a refused plugin that the person turned off says it is disabled', () => {
    expect(
      stateOf({
        installed: plugin({
          phase: 'Failed',
          enabled: false,
          idRefusal: 'plugin id must not contain an underscore',
        }),
        entry: undefined,
        removing: false,
      }),
    ).toMatchObject({ kind: 'disabled' });
  });

  it('whose interface did not load says it did not load, with the sentence the window gave it', () => {
    expect(stateOf({ installed: plugin(), entry: broken, removing: false })).toMatchObject({
      kind: 'failed',
      word: 'Did not load',
      tone: 'error',
      cause: 'interface',
      faulted: true,
      sentence: classify(new Error('boom')).message,
    });
  });

  it("is never the text of an error: a plugin's own words are nowhere in a state", () => {
    const text = JSON.stringify(
      stateOf({ installed: plugin({ phase: 'Failed' }), entry: broken, removing: false }),
    );
    expect(text).not.toMatch(/boom/);
  });

  it("is only what the plugin is when it is turned off: a stale failure of the interface does not outrank the person's choice", () => {
    expect(
      stateOf({ installed: plugin({ enabled: false }), entry: gone('crashed'), removing: false }),
    ).toMatchObject({ kind: 'disabled', word: 'Disabled' });
  });

  it('is removing from the moment the host says it is being uninstalled, whatever else it says', () => {
    expect(stateOf({ installed: plugin(), entry: ready, removing: true })).toMatchObject({
      kind: 'removing',
      word: 'Removing',
      busy: true,
    });
    expect(
      stateOf({ installed: plugin({ enabled: false }), entry: undefined, removing: true }),
    ).toMatchObject({ kind: 'removing' });
  });
});
