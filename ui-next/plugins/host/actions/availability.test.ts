import { describe, expect, it } from 'vitest';
import { tellBody } from '@omniviewdev/runtime/ui/testing';
import type {
  ActionAvailability,
  ActionCondition,
  Coverage,
  ResourceRecord,
  Value,
} from '@omniviewdev/runtime/ui/v2';
import { actionDisabledReason } from './availability';
import type { ActionTargetV1 } from './types';

const reference = {
  address: { provider: 'example', authority: 'one', type: 'widget', scope: [], id: 'one' },
  incarnation: 'first',
};
const target: ActionTargetV1 = { pluginID: 'example', route: { connection: 'one' }, reference };
const record: ResourceRecord = {
  reference,
  representation: { id: 'native', revision: '9' },
  coverage: { kind: 'complete', paths: [] },
  body: {},
};
const failure = 'Widget state does not allow this action.';
// Every sentence a plugin wrote is shown quoted and attributed to it, whichever arm gave it.
const attributed = `example says: “${failure}”`;
const availability = (...when: ActionCondition[]): ActionAvailability => ({
  representation: 'native',
  when,
  reason: failure,
});

function reason(
  condition: ActionCondition,
  body: Readonly<Record<string, Value>> = {},
  coverage = record.coverage,
) {
  return actionDisabledReason(availability(condition), {
    ...target,
    record: { ...record, ...tellBody({ kind: 'map', value: body }), coverage },
  });
}

describe('action availability evidence', () => {
  it('requires the actual reference, incarnation and representation', () => {
    const rule = availability({ field: ['state'], op: 'absent' });
    expect(actionDisabledReason(undefined, target)).toBeUndefined();
    expect(actionDisabledReason(rule, { ...target, record })).toBeUndefined();
    expect(actionDisabledReason(rule, target)).toMatch(/unavailable/i);
    expect(
      actionDisabledReason(rule, {
        ...target,
        record: { ...record, reference: { ...reference, incarnation: 'second' } },
      }),
    ).toMatch(/unavailable/i);
    expect(
      actionDisabledReason(rule, {
        ...target,
        record: { ...record, representation: { id: 'summary', revision: '9' } },
      }),
    ).toMatch(/unavailable/i);
    expect(
      actionDisabledReason(rule, {
        ...target,
        record: {
          ...record,
          reference: { ...reference, address: { ...reference.address, authority: 'two' } },
        },
      }),
    ).toMatch(/unavailable/i);
  });

  it('uses exact scalar tags and integer strings without numeric coercion', () => {
    const equals: ActionCondition = {
      field: ['value'],
      op: 'equals',
      value: { kind: 'int64', value: '9007199254740993' },
    };
    expect(reason(equals, { value: equals.value })).toBeUndefined();
    expect(reason(equals, { value: { kind: 'int64', value: '9007199254740992' } })).toBe(
      attributed,
    );
    expect(reason(equals, { value: { kind: 'uint64', value: '9007199254740993' } })).toBe(
      attributed,
    );
    expect(reason(equals, { value: { kind: 'string', value: '9007199254740993' } })).toBe(
      attributed,
    );
    expect(reason(equals, { value: { kind: 'double', value: 9007199254740992 } })).toBe(attributed);
    expect(
      reason(
        { field: ['value'], op: 'equals', value: { kind: 'double', value: -0 } },
        { value: { kind: 'double', value: 0 } },
      ),
    ).toBe(attributed);
  });

  it('implements null, missing and map-only paths without inherited properties', () => {
    const field = ['state'];
    const nullable = { state: { kind: 'null' } } as const;
    expect(reason({ field, op: 'equals', value: { kind: 'null' } }, nullable)).toBeUndefined();
    expect(reason({ field, op: 'equals', value: { kind: 'null' } })).toBe(attributed);
    expect(reason({ field, op: 'notEquals', value: { kind: 'null' } })).toBeUndefined();
    expect(reason({ field, op: 'notEquals', value: { kind: 'null' } }, nullable)).toBe(attributed);
    expect(reason({ field, op: 'present' }, nullable)).toBe(attributed);
    expect(
      reason({ field, op: 'present' }, { state: { kind: 'bool', value: false } }),
    ).toBeUndefined();
    expect(reason({ field, op: 'absent' }, nullable)).toBeUndefined();
    expect(
      reason(
        { field: ['state', '0'], op: 'present' },
        { state: { kind: 'list', value: [{ kind: 'null' }] } },
      ),
    ).toBe(attributed);
    expect(reason({ field: ['constructor'], op: 'absent' })).toBeUndefined();
  });

  it('distinguishes unavailable coverage from known failure using escaped JSON pointer segments', () => {
    const condition: ActionCondition = {
      field: ['a/b', '~field'],
      op: 'notEquals',
      value: { kind: 'null' },
    };
    expect(reason(condition, {}, { kind: 'unknown', paths: [], reason: 'Unknown.' })).toMatch(
      /unavailable/i,
    );
    expect(
      reason(condition, {}, { kind: 'partial', paths: ['/a~1b'], reason: 'Partial.' }),
    ).toMatch(/unavailable/i);
    expect(
      reason(condition, {}, { kind: 'partial', paths: ['/a~1b/~0field'], reason: 'Partial.' }),
    ).toMatch(/unavailable/i);
    expect(
      reason(
        condition,
        {},
        { kind: 'partial', paths: ['/a~1b/~0field/some-child'], reason: 'Partial.' },
      ),
    ).toMatch(/unavailable/i);
    expect(
      reason(condition, {}, { kind: 'partial', paths: ['/a~1b/~0fields'], reason: 'Partial.' }),
    ).toBeUndefined();
    expect(
      reason(condition, {}, { kind: 'partial', paths: ['/a/b/~0field'], reason: 'Partial.' }),
    ).toBeUndefined();
    expect(
      reason(
        condition,
        { 'a/b': { kind: 'map', value: { '~field': { kind: 'null' } } } },
        { kind: 'partial', paths: ['/other'], reason: 'Partial.' },
      ),
    ).toBe(attributed);
  });

  it('uses delivered projection fields, but never treats a cut field as absent', () => {
    const body = { status: { phase: 'Running', stopped: null } };
    const projected = {
      ...target,
      record: {
        ...record,
        body,
        coverage: { kind: 'partial', paths: [], projectedFrom: 'complete' },
      },
    };
    const running: ActionCondition = {
      field: ['status', 'phase'],
      op: 'equals',
      value: { kind: 'string', value: 'Running' },
    };
    expect(
      actionDisabledReason(
        availability(running, { field: ['status', 'stopped'], op: 'absent' }),
        projected,
      ),
    ).toBeUndefined();
    expect(actionDisabledReason(availability({ ...running, op: 'notEquals' }), projected)).toBe(
      attributed,
    );
    expect(
      actionDisabledReason(
        availability(running, { field: ['status', 'missing'], op: 'absent' }),
        projected,
      ),
    ).toMatch(/unavailable/i);
  });

  it('judges a field that the reader named, or one inside it, as absent when a cut record lacks it', () => {
    const rule = (...field: string[]): ActionCondition => ({ field, op: 'absent' });
    const judge = (condition: ActionCondition, coverage: Partial<Coverage> = {}) =>
      reason(
        condition,
        { spec: { kind: 'map', value: {} } },
        {
          kind: 'partial',
          paths: [],
          projectedFrom: 'complete',
          fields: ['/spec/paused', '/a~1b'],
          ...coverage,
        },
      );
    expect(judge(rule('spec', 'paused'))).toBeUndefined();
    expect(judge(rule('spec', 'paused', 'since'))).toBeUndefined();
    expect(judge(rule('a/b'))).toBeUndefined();
    expect(judge({ field: ['spec', 'paused'], op: 'present' })).toBe(attributed);
    expect(judge(rule('spec', 'pausedAt'))).toMatch(/unavailable/i);
    expect(judge(rule('spec'))).toBe(attributed);
    expect(
      judge(rule('spec', 'paused'), { projectedFrom: 'partial', paths: ['/spec'] }),
      'what the source could not read is unknown',
    ).toMatch(/unavailable/i);
  });

  it('takes a covered value for unknown, not for one the object lacks', () => {
    const covered = (op: 'present' | 'absent', ...field: string[]) =>
      actionDisabledReason(availability({ field, op }), {
        ...target,
        record: { ...record, ...tellBody({ kind: 'map', value: { spec: { kind: 'null' } } }) },
        covered: ['/spec'],
      });
    // The host covers only what is there.
    expect(covered('present', 'spec')).toBeUndefined();
    expect(covered('absent', 'spec')).toBe(attributed);
    for (const op of ['present', 'absent'] as const) {
      expect(covered(op, 'spec', 'token')).toMatch(/unavailable/i);
    }

    // What stands beside a covered value is judged as ever.
    expect(covered('absent', 'status')).toBeUndefined();
  });

  it('does not mistake incomplete acquisition for a reader-only cut, even with the field present', () => {
    const condition: ActionCondition = { field: ['score'], op: 'present' };
    const body = { score: { kind: 'int64', value: '3' } } as const;
    for (const projectedFrom of ['unknown', 'partial']) {
      expect(reason(condition, body, { kind: 'partial', paths: [], projectedFrom })).toMatch(
        /unavailable/i,
      );
    }

    expect(
      reason(condition, body, { kind: 'partial', paths: ['/score'], projectedFrom: 'partial' }),
    ).toMatch(/unavailable/i);
    expect(
      reason(condition, body, { kind: 'partial', paths: ['/other'], projectedFrom: 'partial' }),
    ).toBeUndefined();
    expect(
      reason(condition, body, { kind: 'partial', paths: [], reason: 'Reader projection.' }),
    ).toMatch(/unavailable/i);
  });

  it('requires every condition, and a known failed condition suffices when another is unavailable', () => {
    const rule = availability(
      { field: ['unknown'], op: 'absent' },
      { field: ['state'], op: 'present' },
    );
    const partial = { kind: 'partial', paths: ['/unknown'], reason: 'Partial.' };
    expect(actionDisabledReason(rule, { ...target, record })).toBe(attributed);
    expect(
      actionDisabledReason(rule, { ...target, record: { ...record, coverage: partial } }),
    ).toBe(attributed);
    const body = { state: [] };
    expect(
      actionDisabledReason(rule, { ...target, record: { ...record, body, coverage: partial } }),
    ).toMatch(/unavailable/i);
    expect(actionDisabledReason(rule, { ...target, record: { ...record, body } })).toBeUndefined();
  });

  it('fails closed for a provider-arm-only availability until the provider has said allowed, with or without a record', () => {
    // The SDK omits `representation` and `when` on the wire when only `provider` is declared.
    const providerOnly: ActionAvailability = {
      reason: failure,
      provider: { operations: ['widgets:update'] },
    };
    expect(actionDisabledReason(providerOnly, target)).toMatch(/unavailable/i);
    expect(actionDisabledReason(providerOnly, { ...target, record })).toMatch(/unavailable/i);
    expect(actionDisabledReason(providerOnly, target, { kind: 'pending' })).toMatch(/checking/i);
    expect(
      actionDisabledReason(providerOnly, target, { kind: 'answered', state: 'unknown' }),
    ).toMatch(/could not be confirmed/i);
    expect(
      actionDisabledReason(providerOnly, target, { kind: 'answered', state: 'allowed' }),
    ).toBeUndefined();
    expect(
      actionDisabledReason(
        providerOnly,
        { ...target, record },
        { kind: 'answered', state: 'allowed' },
      ),
    ).toBeUndefined();
  });

  it('shows a denial as the plugin’s own quoted text under its name, and the declared reason when the plugin gave none', () => {
    const providerOnly: ActionAvailability = {
      reason: failure,
      provider: { operations: ['widgets:update'] },
    };
    const denied = (reason?: string) =>
      actionDisabledReason(providerOnly, target, {
        kind: 'answered',
        state: 'denied',
        ...(reason === undefined ? undefined : { reason }),
      });
    expect(denied('Your role cannot update widgets.')).toBe(
      'example says: “Your role cannot update widgets.”',
    );
    expect(denied()).toBe(`example says: “${failure}”`);
    expect(denied('  ')).toBe(`example says: “${failure}”`);
    // Markup is text: the string is the whole answer, and a quote in it cannot end the quotation early.
    expect(denied('<img src=x onerror=alert(1)> ”close“ it')).toBe(
      'example says: “<img src=x onerror=alert(1)> "close" it”',
    );
    expect(denied('x'.repeat(500))).toBe(`example says: “${'x'.repeat(200)}”`);
  });

  it('cleans the action’s declared reason as it cleans an answer: no line breaks, no control or bidi characters, no split pair', () => {
    const rule = (reason: string): ActionAvailability => ({
      representation: 'native',
      when: [{ field: ['state'], op: 'absent' }],
      reason,
    });
    const busy = { ...record, body: { state: 'busy' } } as const;
    const shown = (reason: string) =>
      actionDisabledReason(rule(reason), { ...target, record: busy });
    // A new line cannot start a line that reads as free-standing text, and a run of spaces is one.
    expect(shown('First line.\n\nSecond   line.\t\u0007Third.')).toBe(
      'example says: “First line. Second line. Third.”',
    );
    // A bidi override, an isolate and a zero-width joiner are format characters: they go.
    expect(shown('Ready\u202E gnirts\u2066 here\u200D.')).toBe(
      'example says: “Ready gnirts here.”',
    );
    // The cut is at 200 code points, and never inside a surrogate pair.
    const whole = shown(`${'a'.repeat(199)}😀tail`)!;
    expect(whole).toBe(`example says: “${'a'.repeat(199)}😀”`);
    const cut = shown(`${'a'.repeat(200)}😀tail`)!;
    expect(cut).toBe(`example says: “${'a'.repeat(200)}”`);
    expect(/\p{Surrogate}/u.test(cut)).toBe(false); // with the u flag, only an unpaired surrogate matches
    // A provider's answer goes through the same function.
    const providerOnly: ActionAvailability = {
      reason: 'Declared.',
      provider: { operations: ['widgets:update'] },
    };
    expect(
      actionDisabledReason(providerOnly, target, {
        kind: 'answered',
        state: 'denied',
        reason: 'No.\u202E\nNo.',
      }),
    ).toBe('example says: “No. No.”');
  });

  it('is disabled if either arm says so, and enabled only if neither does', () => {
    const both: ActionAvailability = {
      representation: 'native',
      when: [{ field: ['state'], op: 'absent' }],
      reason: failure,
      provider: { operations: ['widgets:update'] },
    };
    const allowed = { kind: 'answered', state: 'allowed' } as const;
    const denied = { kind: 'answered', state: 'denied', reason: 'No.' } as const;
    expect(actionDisabledReason(both, { ...target, record }, allowed)).toBeUndefined();
    expect(actionDisabledReason(both, { ...target, record }, denied)).toBe('example says: “No.”');
    const blocked = { ...record, body: { state: 'busy' } } as const;
    expect(actionDisabledReason(both, { ...target, record: blocked }, allowed)).toBe(attributed);
    // A conditions arm that cannot be evaluated is disabled whatever the provider says.
    expect(actionDisabledReason(both, target, allowed)).toMatch(/unavailable/i);
  });

  it('quotes and attributes the plugin’s own reason when conditions fail beside a provider arm, whatever the provider says', () => {
    const both: ActionAvailability = {
      representation: 'native',
      when: [{ field: ['state'], op: 'absent' }],
      reason: failure,
      provider: { operations: ['widgets:update'] },
    };
    const busy = { ...record, body: { state: 'busy' } } as const;
    // The condition fails and the provider denies at once: one answer, the plugin's reason quoted, never the raw sentence.
    for (const access of [
      undefined,
      { kind: 'pending' },
      { kind: 'answered', state: 'allowed' },
      { kind: 'answered', state: 'denied', reason: 'Your role cannot update.' },
    ] as const) {
      const shown = actionDisabledReason(both, { ...target, record: busy }, access);
      expect(shown).toBe(attributed);
      expect(shown).not.toBe(failure);
    }
  });

  it('quotes markup in a plugin’s reason of the conditions arm too: it is text', () => {
    const rule: ActionAvailability = {
      representation: 'native',
      when: [{ field: ['state'], op: 'absent' }],
      reason: '<img src=x onerror=alert(1)> ”x“',
    };
    const busy = { ...record, body: { state: 'busy' } } as const;
    expect(actionDisabledReason(rule, { ...target, record: busy })).toBe(
      'example says: “<img src=x onerror=alert(1)> "x"”',
    );
  });

  it('leaves an availability with no provider arm alone, whatever answer is passed', () => {
    const rule = availability({ field: ['state'], op: 'absent' });
    expect(
      actionDisabledReason(
        rule,
        { ...target, record },
        { kind: 'answered', state: 'denied', reason: 'No.' },
      ),
    ).toBeUndefined();
  });
});
