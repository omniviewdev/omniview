import { ChooserPanel, type ColumnChooserColumn, type DataTableLayout } from '@omniviewdev/kit';
import { useState } from 'react';

const ACTIONS: readonly ColumnChooserColumn[] = [
  { id: 'logs', header: 'Logs', icon: 'scroll-text', group: 'Jobs', defaultHidden: true },
  { id: 'shell', header: 'Shell', icon: 'square-terminal', group: 'Jobs', defaultHidden: true },
  { id: 'history', header: 'History', icon: 'history', group: 'Audit', defaultHidden: true },
];

/** `chosen`: a list of what a person added, in their order whatever its group, with a limit. */
export const Added = () => {
  const [layout, setLayout] = useState<DataTableLayout>({
    order: ['history', 'logs', 'shell'],
    hidden: ['shell'],
  });
  return (
    <ChooserPanel
      label="Row buttons"
      columns={ACTIONS}
      layout={layout}
      onLayoutChange={setLayout}
      noun="actions"
      hint="Drag, or Alt with Up or Down, to move."
      reset={{ label: 'Reset row buttons', unchanged: 'No action is added.' }}
      chosen={{ heading: 'Added', limit: 2, full: '2 at most' }}
    />
  );
};
