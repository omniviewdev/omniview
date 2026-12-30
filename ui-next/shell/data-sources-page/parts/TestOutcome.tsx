import { Field, LineChart, Notice, Select, Stack, Text } from '@omniviewdev/kit';
import { nameOf, stepsOf, wantsSignIn } from '../model';
import type { Tried } from '../state';
import type { Form } from '../types';
import { verdictOf } from '../words';
import styles from './TestOutcome.module.css';
import { TestSteps } from './TestSteps';

const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });

/** What a test found: its steps, one thing the source says now, and in the host's words what went wrong. */
export function TestOutcome({
  form,
  tried,
  asking = false,
  onChoose,
}: {
  readonly form: Form;
  readonly tried: Tried;
  readonly asking?: boolean;
  readonly onChoose?: ((field: string, value: string) => void) | undefined;
}) {
  if (tried.refused !== undefined) {
    return (
      <Notice tone="error" live="alert">
        {tried.refused}
      </Notice>
    );
  }

  const { result, asked } = tried;
  const sent = asked.signIn !== '';
  const verdict = result === undefined ? undefined : verdictOf(form, result, sent);
  const sample = result?.sample ?? undefined;
  // What the source offers for one field is its data: each value is said beside its name, as text.
  const offered = onChoose === undefined ? undefined : (result?.choices ?? undefined);
  const field = form.fields.find((each) => each.name === offered?.field);
  return (
    <Stack gap={12}>
      <TestSteps
        label="Test"
        steps={stepsOf(result, asked).map((step) =>
          asking && step.state === 'running' ? { ...step, state: 'asking' } : step,
        )}
      />
      {verdict === undefined ? null : (
        <Notice
          tone={result?.ok === true && !wantsSignIn(result, sent) ? 'info' : 'error'}
          live="status"
        >
          {verdict}
        </Notice>
      )}
      {offered === undefined || field === undefined || offered.choices.length === 0 ? null : (
        <Field
          label={nameOf(field.display)}
          help={offered.more ? 'The source has more than are listed here.' : undefined}
        >
          <Select
            value=""
            placeholder="Choose one that the source offers"
            onValueChange={(value) => {
              onChoose?.(offered.field, value);
            }}
            options={offered.choices.map((choice) => ({
              value: choice.value,
              label: `${nameOf(choice.name)} (${nameOf(choice.value)})`,
            }))}
          />
        </Field>
      )}
      {sample === undefined ? null : (
        <div className={styles.sample}>
          <p className={styles.head}>
            <Text variant="caption" tone="muted">
              {nameOf(sample.name)}
            </Text>
            <Text variant="title">
              {`${number.format(sample.value)} ${nameOf(sample.unit)}`.trim()}
            </Text>
          </p>
          {sample.points.length < 2 ? null : (
            <LineChart
              label={nameOf(sample.name)}
              height={120}
              series={[
                {
                  id: 'sample',
                  label: nameOf(sample.name),
                  tone: 'blue',
                  area: true,
                  points: sample.points.map(({ time, value }) => ({ timeMs: time / 1000, value })),
                },
              ]}
            />
          )}
        </div>
      )}
    </Stack>
  );
}
