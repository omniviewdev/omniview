import { TestSteps } from './TestSteps';

const WORDS = [
  { id: 'answers', passed: 'The server answers', failed: 'The server does not answer' },
  { id: 'sign-in', passed: 'The sign-in is accepted', failed: 'The sign-in is refused' },
  { id: 'data', passed: 'It has data to read', failed: 'It has no data to read' },
] as const;
const [ANSWERS, SIGN_IN, DATA] = WORDS;

export const Passed = () => (
  <TestSteps
    label="Test"
    steps={[
      { ...ANSWERS, state: 'passed', detail: 'metrics.staging.internal, 34 ms' },
      { ...SIGN_IN, state: 'passed', detail: 'Read token' },
      { ...DATA, state: 'passed', detail: '1,284 metrics' },
    ]}
  />
);

/** A failed step says so in its own words; what comes after it was not checked. */
export const Failed = () => (
  <TestSteps
    label="Test"
    steps={[
      { ...ANSWERS, state: 'passed', detail: 'main.example.com, 34 ms' },
      { ...SIGN_IN, state: 'failed', detail: 'Old read token' },
      { ...DATA, state: 'unchecked' },
    ]}
  />
);

export const Running = () => (
  <TestSteps
    label="Test"
    steps={[
      { ...ANSWERS, state: 'running' },
      { ...SIGN_IN, state: 'unchecked' },
      { ...DATA, state: 'unchecked' },
    ]}
  />
);

/** A long address is cut to one line, and whole in the tip and for a screen reader. */
export const Long = () => <TestSteps label="Test" steps={[{ ...ANSWERS, state: 'failed', detail: `metrics.${'very-long-team-name.'.repeat(8)}internal, after 10 s` }]} />;
