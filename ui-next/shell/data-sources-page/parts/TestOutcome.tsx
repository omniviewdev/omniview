import { LineChart, Notice, Stack, Text } from '@omniviewdev/kit';
import { nameOf, stepsOf } from '../model';
import type { Tried } from '../state';
import type { Form } from '../types';
import { verdictOf } from '../words';
import styles from './TestOutcome.module.css';
import { TestSteps } from './TestSteps';

const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });

/** What a test found: its steps, one thing the source says now, and in the host's words what went wrong. */
export function TestOutcome({ form, tried }: { readonly form: Form; readonly tried: Tried }) {
  if (tried.refused !== undefined) {
    return <Notice tone="error" live="alert">{tried.refused}</Notice>;
  }

  const { result, asked } = tried;
  const verdict = result === undefined ? undefined : verdictOf(form, result);
  const sample = result?.sample ?? undefined;
  return (
    <Stack gap={12}>
      <TestSteps label="Test" steps={stepsOf(result, asked)} />
      {verdict === undefined ? null : <Notice tone={result?.ok === true ? 'info' : 'error'} live="status">{verdict}</Notice>}
      {sample === undefined ? null : (
        <div className={styles.sample}>
          <p className={styles.head}>
            <Text variant="caption" tone="muted">{nameOf(sample.name)}</Text>
            <Text variant="title">{`${number.format(sample.value)} ${nameOf(sample.unit)}`.trim()}</Text>
          </p>
          {sample.points.length < 2 ? null : (
            <LineChart label={nameOf(sample.name)} height={120} series={[{ id: 'sample', label: nameOf(sample.name), tone: 'blue', area: true, points: sample.points.map(({ time, value }) => ({ timeMs: time / 1000, value })) }]} />
          )}
        </div>
      )}
    </Stack>
  );
}
