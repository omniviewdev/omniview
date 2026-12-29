import { Field, Select, TextInput } from '@omniviewdev/kit';
import { REASONS, SNOOZE_ENDS, SUPPRESS_ENDS } from '../../../shell/checks/words';

// What a person chooses before a finding is suppressed or snoozed. The choices are held by the sheet, so a question that is refused leaves them as they were.

export type SuppressDraft = {
  /** The value of one of the scope choices: the scope, and after a slash the dimension of `check-in`. */
  readonly scope: string;
  readonly reason: string;
  readonly note: string;
  /** How long it lasts, in milliseconds, or empty for no end. */
  readonly ends: string;
};

export const NO_SUPPRESSION: SuppressDraft = { scope: 'finding', reason: '', note: '', ends: '' };

/** The time that is `ends` milliseconds from now, or nothing for no end. */
const endOf = (ends: string): string | undefined =>
  ends === '' ? undefined : new Date(Date.now() + Number(ends)).toISOString();

/** The input of the suppression a draft says, of one finding: each scope names what it takes and nothing else. */
export function suppressInput(
  plugin: string,
  connection: string,
  finding: string,
  draft: SuppressDraft,
): Record<string, unknown> {
  const [scope, ...dimension] = draft.scope.split('/');
  const expires = endOf(draft.ends);
  return {
    plugin,
    connection,
    scope,
    ...(scope === 'connection' ? {} : { finding }),
    ...(scope === 'check-in' ? { dimension: dimension.join('/') } : {}),
    ...(draft.reason === '' ? {} : { reason: draft.reason }),
    ...(draft.note === '' ? {} : { note: draft.note }),
    ...(expires === undefined ? {} : { expires }),
  };
}

export function snoozeInput(row: string, ends: string): Record<string, unknown> {
  const until = endOf(ends);
  return until === undefined ? { id: row } : { id: row, until };
}

export function SuppressForm({
  draft,
  scope,
  onChange,
}: {
  readonly draft: SuppressDraft;
  /** The parts of the connection the object is in. */
  readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>;
  readonly onChange: (next: SuppressDraft) => void;
}) {
  const scopes = [
    { value: 'finding', label: 'This finding' },
    { value: 'subject', label: 'Every finding on this object' },
    { value: 'check', label: 'This check on this connection' },
    ...scope.map((one) => ({
      value: `check-in/${one.dimension}`,
      label: `This check where ${one.dimension} is ${one.value}`,
    })),
    { value: 'connection', label: 'Every finding on this connection' },
  ];
  return (
    <>
      <Field label="What to hide">
        <Select
          value={draft.scope}
          options={scopes}
          onValueChange={(next) => {
            onChange({ ...draft, scope: next });
          }}
        />
      </Field>
      <Field label="Reason">
        <Select
          value={draft.reason}
          options={REASONS}
          onValueChange={(reason) => {
            onChange({ ...draft, reason });
          }}
        />
      </Field>
      <Field label="Note">
        <TextInput
          value={draft.note}
          maxLength={512}
          onValueChange={(note) => {
            onChange({ ...draft, note });
          }}
        />
      </Field>
      <Field label="Ends">
        <Select
          value={draft.ends}
          options={SUPPRESS_ENDS}
          onValueChange={(ends) => {
            onChange({ ...draft, ends });
          }}
        />
      </Field>
    </>
  );
}

export function SnoozeForm({
  ends,
  onChange,
}: {
  readonly ends: string;
  readonly onChange: (next: string) => void;
}) {
  return (
    <Field label="Ends">
      <Select value={ends} options={SNOOZE_ENDS} onValueChange={onChange} />
    </Field>
  );
}
