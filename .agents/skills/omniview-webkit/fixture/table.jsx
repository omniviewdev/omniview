import React from 'react';
import { createRoot } from 'react-dom/client';
import { DataTable } from '../../../../packages/kit/dist/index.js';
import '../../../../packages/kit/dist/styles.css';

const rows = Array.from({ length: 30_000 }, (_, i) => ({
  id: `job-${i}`,
  group: `group-${i % 13}`,
}));
const getRowKey = (row) => row.id;
const columns = [
  { id: 'id', header: 'Job', fit: 'id', text: getRowKey, cell: getRowKey },
  { id: 'group', header: 'Group', fit: 'flex', text: (row) => row.group, cell: (row) => row.group },
];
createRoot(document.getElementById('root')).render(
  <DataTable
    label="Jobs"
    columns={columns}
    rows={rows}
    getRowKey={getRowKey}
    rowsAreImmutable
    maxHeight={600}
  />,
);
