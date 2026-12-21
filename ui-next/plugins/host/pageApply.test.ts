import { describe, expect, it } from 'vitest';
import type { ActionRequest } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import type { SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { ActionEvidence } from './actions/host';
import type { PageFacts } from './context';
import { APPLY_ACTION } from '../loader/pageApplyGate';
import { pageMayApply, type PageApplyWindow } from './pageApply';

// A page applies an edit only to the record the window shows it with: the page on screen is the plugin's, read in the connection the request names, and the record is the one the page published as
// its instance and has read, at the incarnation it read. What the page claims decides nothing: the window's facts and the action host's evidence do.

const ADDRESS = { provider: 'native', authority: 'cluster', type: 'widgets', scope: [{ dimension: 'namespace', value: 'default' }], id: 'widget-1' };

const shown: SubjectV1 = Object.freeze({ kind: 'resource', route: { connection: 'conn-1' }, reference: { address: ADDRESS, incarnation: 'uid-1' } });

function windowOf(overrides: { plugin?: string; verified?: string | null | undefined; tab?: string; evidence?: ActionEvidence | undefined } = {}): PageApplyWindow {
  const active = { tabId: overrides.tab ?? 'tab-1', visit: 3 };
  const facts = {
    active, route: { plugin: overrides.plugin ?? 'fixture-plugin' }, entry: { id: overrides.plugin ?? 'fixture-plugin' }, connection: { verified: 'verified' in overrides ? overrides.verified : 'conn-1' },
  } as unknown as PageFacts;
  const evidence = 'evidence' in overrides ? overrides.evidence : { tabId: 'tab-1', visit: 3, instance: shown };
  return { facts: () => facts, evidence: () => evidence };
}

const INPUT: ActionRequest['input'] = { kind: 'map', value: { object: { kind: 'map', value: {} }, expectedRevision: { kind: 'string', value: 'r1' } } };

type Named = { readonly connection?: string; readonly address?: typeof ADDRESS; readonly incarnation?: string | undefined; readonly action?: string };

/** An apply of the record on screen, or of what `named` changes of it. */
function apply(named: Named = {}): ActionRequest {
  const incarnation = 'incarnation' in named ? named.incarnation : 'uid-1';
  return {
    route: { connection: named.connection ?? 'conn-1' }, action: named.action ?? APPLY_ACTION, input: INPUT,
    reference: { address: structuredClone(named.address ?? ADDRESS), ...(incarnation === undefined ? {} : { incarnation }) },
  };
}

describe('a page may apply', () => {
  it('to the record its page on screen shows and has read, in that connection, at that incarnation', () => {
    expect(pageMayApply(windowOf(), 'fixture-plugin', apply())).toBe(true);
  });

  it.each([
    ['another plugin', 'other-plugin', apply()],
    ['another connection', 'fixture-plugin', apply({ connection: 'conn-2' })],
    ['an object it never read', 'fixture-plugin', apply({ address: { ...ADDRESS, id: 'widget-2' } })],
    ['another type', 'fixture-plugin', apply({ address: { ...ADDRESS, type: 'gadgets' } })],
    ['another scope', 'fixture-plugin', apply({ address: { ...ADDRESS, scope: [{ dimension: 'namespace', value: 'other' }] } })],
    ['an object re-created under its name', 'fixture-plugin', apply({ incarnation: 'uid-2' })],
    ['no incarnation', 'fixture-plugin', apply({ incarnation: undefined })],
    ['a type target', 'fixture-plugin', { route: { connection: 'conn-1' }, action: APPLY_ACTION, input: INPUT, typeTarget: { provider: 'native', authority: 'cluster', type: 'widgets', scope: [] } } satisfies ActionRequest],
  ])('not to %s', (_name, plugin, request: ActionRequest) => {
    expect(pageMayApply(windowOf(), plugin, request)).toBe(false);
  });

  it('not when the page on screen is another plugin\'s: a page in the background or held applies nothing', () => {
    expect(pageMayApply(windowOf({ plugin: 'other-plugin' }), 'fixture-plugin', apply())).toBe(false);
  });

  it('not when the page has published no record, or its evidence is of another tab, stale or gone', () => {
    expect(pageMayApply(windowOf({ evidence: undefined }), 'fixture-plugin', apply())).toBe(false);
    expect(pageMayApply(windowOf({ evidence: { tabId: 'tab-1', visit: 3 } }), 'fixture-plugin', apply())).toBe(false);
    expect(pageMayApply(windowOf({ tab: 'tab-2' }), 'fixture-plugin', apply())).toBe(false);
  });

  it('not when nothing proves the connection the page is read in', () => {
    expect(pageMayApply(windowOf({ verified: undefined }), 'fixture-plugin', apply())).toBe(false);
    expect(pageMayApply(windowOf({ verified: null }), 'fixture-plugin', apply())).toBe(false);
  });

  it('not when it navigated away after it previewed: the record on screen is asked at the run, not at the preview', () => {
    let evidence: ActionEvidence | undefined = { tabId: 'tab-1', visit: 3, instance: shown };
    const onScreen: PageApplyWindow = { facts: windowOf().facts, evidence: () => evidence };
    expect(pageMayApply(onScreen, 'fixture-plugin', apply())).toBe(true);
    evidence = { tabId: 'tab-1', visit: 3, instance: { ...shown, reference: { address: { ...ADDRESS, id: 'widget-9' }, incarnation: 'uid-9' } } };
    expect(pageMayApply(onScreen, 'fixture-plugin', apply())).toBe(false);
  });

  it('only the host\'s apply: no other action is its to allow', () => {
    expect(pageMayApply(windowOf(), 'fixture-plugin', apply({ action: 'omniview/resource.delete.v1' }))).toBe(false);
  });
});
