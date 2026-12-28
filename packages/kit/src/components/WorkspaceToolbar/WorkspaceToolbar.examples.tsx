import { Button, SearchField, Select, Stack, Text, WorkspaceToolbar } from '@omniviewdev/kit';
import { useState } from 'react';

// The lane written the way a consumer writes it: the controls are the view's, the lane only lays them out.
function Lane({ filtered, withEnd }: { readonly filtered: boolean; readonly withEnd: boolean }) {
  const [draft, setDraft] = useState(filtered ? 'orders' : '');
  return (
    <WorkspaceToolbar
      label="Search and filter items"
      end={
        withEnd ? (
          <Button variant="ghost" size="compact" icon="columns">
            Columns
          </Button>
        ) : undefined
      }
    >
      <SearchField label="Search items" value={draft} onValueChange={setDraft} />
      {filtered ? (
        <Button
          variant="ghost"
          size="compact"
          icon="close"
          onClick={() => {
            setDraft('');
          }}
        >
          Clear filters
        </Button>
      ) : null}
    </WorkspaceToolbar>
  );
}

/** The search field alone: it takes the whole lane. */
export const Default = () => <Lane filtered={false} withEnd={false} />;

/** The field, a Clear filters command while a filter is on, and the Columns chooser at the end of the lane. The count is not here: the footer has it. */
export const WithFiltersAndEnd = () => <Lane filtered withEnd />;

const boards = [
  { value: 'home', label: 'Home' },
  { value: 'overview', label: 'Overview' },
];
const ranges = [
  { value: '1h', label: 'Last hour' },
  { value: '6h', label: 'Last six hours' },
];
const connections = [
  { value: 'west', label: 'West' },
  { value: 'east', label: 'East' },
];

// The service supplies the panel text for each connection and time range.
const west = {
  resume: 'Gateway releases',
  capacity: 'Storage headroom: 38%',
  hour: 'Gateway release paused',
  sixHours: 'Gateway release paused; cache restored',
};
const east = {
  resume: 'Worker history',
  capacity: 'Storage headroom: 12%',
  hour: 'Worker queue delayed',
  sixHours: 'Worker queue delayed; storage threshold crossed',
};

/** Switch boards without losing the panel search, time range or connection. Reset filters keeps the current board. */
export function Dashboard() {
  const [board, setBoard] = useState('home');
  const [search, setSearch] = useState('');
  const [time, setTime] = useState('1h');
  const [connection, setConnection] = useState('west');
  const snapshot = connection === 'west' ? west : east;
  const attention = {
    title: 'Needs attention',
    text: time === '1h' ? snapshot.hour : snapshot.sixHours,
  };
  const panels =
    board === 'home'
      ? [{ title: 'Resume', text: snapshot.resume }, attention]
      : [attention, { title: 'Capacity', text: snapshot.capacity }];
  const query = search.trim().toLowerCase();
  const matches = query
    ? panels.filter((panel) => panel.title.toLowerCase().includes(query))
    : panels;

  function resetFilters() {
    setSearch('');
    setTime('1h');
    setConnection('west');
  }

  return (
    <Stack gap={12}>
      <WorkspaceToolbar
        label="Dashboard controls"
        end={
          <Button
            variant="ghost"
            size="compact"
            disabledReason={
              !search && time === '1h' && connection === 'west'
                ? 'Filters are at their defaults.'
                : undefined
            }
            onClick={resetFilters}
          >
            Reset filters
          </Button>
        }
      >
        <Select label="Dashboard" value={board} options={boards} onValueChange={setBoard} />
        <SearchField label="Search panels" value={search} onValueChange={setSearch} />
        <Select label="Time range" value={time} options={ranges} onValueChange={setTime} />
        <Select
          label="Connection"
          value={connection}
          options={connections}
          onValueChange={setConnection}
        />
      </WorkspaceToolbar>
      <div role="status">
        {matches.length === 0 ? (
          <Text>
            No matching panels on {board === 'home' ? 'Home' : 'Overview'}. Clear search to show all
            panels.
          </Text>
        ) : (
          <Stack gap={8}>
            {matches.map((panel) => (
              <Stack key={panel.title} gap={4}>
                <Text variant="title">{panel.title}</Text>
                <Text selectable>{panel.text}</Text>
              </Stack>
            ))}
          </Stack>
        )}
      </div>
    </Stack>
  );
}
