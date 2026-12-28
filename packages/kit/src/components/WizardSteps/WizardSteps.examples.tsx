import { WizardSteps, type WizardStep } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './WizardSteps.examples.module.css';

const STEPS: readonly WizardStep[] = [
  { id: 'configure', label: 'Configure' },
  { id: 'networking', label: 'Networking' },
  { id: 'security', label: 'Security' },
  { id: 'observability', label: 'Observability & add-ons' },
  { id: 'compute', label: 'Compute' },
  { id: 'review', label: 'Review' },
];

/** A wizard on its second step: the first is done and goes back to it; the steps to come are not reached until the ones before them are checked. */
export const Default = () => {
  const [current, setCurrent] = useState('networking');
  return (
    <div className={styles.frame}>
      <WizardSteps label="Create steps" steps={STEPS} current={current} onSelect={setCurrent} />
    </div>
  );
};

/** Every step filled, as in an edit flow: every other step is a button. */
export const AllReachable = () => {
  const [current, setCurrent] = useState('review');
  return (
    <div className={styles.frame}>
      <WizardSteps
        label="Edit steps"
        steps={STEPS}
        current={current}
        onSelect={setCurrent}
        reach="all"
      />
    </div>
  );
};

/** Steps that only say where the flow is: no step is a control. */
export const Static = () => (
  <div className={styles.frame}>
    <WizardSteps
      label="Upgrade steps"
      current="nodes"
      steps={[
        { id: 'check', label: 'Check readiness' },
        { id: 'plane', label: 'Upgrade control plane' },
        { id: 'nodes', label: 'Upgrade nodes' },
        { id: 'addons', label: 'Update add-ons' },
      ]}
    />
  </div>
);
