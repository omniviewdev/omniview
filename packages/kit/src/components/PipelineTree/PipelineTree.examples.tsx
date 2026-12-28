import { useState } from 'react';
import { PipelineTree, type PipelineTreeRow } from '@omniviewdev/kit';
import styles from './PipelineTree.examples.module.css';

const rows: readonly PipelineTreeRow[] = [
  {
    id: 'compile',
    label: 'Build',
    role: 'healthy',
    status: 'Passed',
    elapsed: '0:12',
    visual: { fallback: 'package' },
  },
  {
    id: 'verify',
    label: 'Checks',
    role: 'progress',
    status: 'Testing',
    elapsed: '0:18',
    children: [
      {
        id: 'linux',
        label: 'Linux',
        role: 'progress',
        status: 'Testing',
        elapsed: '0:18',
        visual: { fallback: 'server' },
      },
      {
        id: 'mac',
        label: 'Desktop',
        role: 'error',
        status: 'Failed',
        elapsed: '0:06',
        issue: true,
        visual: { fallback: 'server' },
      },
    ],
  },
  {
    id: 'publish',
    label: 'Publish',
    role: 'progress',
    queued: true,
    status: 'Queued',
    visual: { fallback: 'archive' },
  },
];

/** Collapse Checks to see the count of hidden issues. The selected step stays visible when its result changes. */
export function Checks() {
  const [selection, select] = useState('linux');
  const [collapsed, collapse] = useState<readonly string[]>([]);
  return (
    <div className={styles.frame}>
      <PipelineTree
        label="Build steps"
        rows={rows}
        selectedId={selection}
        onSelect={select}
        collapsedIds={collapsed}
        onCollapsedIdsChange={collapse}
        live
      />
    </div>
  );
}
