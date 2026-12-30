import { ActivityTrack } from '@omniviewdev/kit';

/** A few of them: one piece for each, the finished first. */
export const Pieces = () => (
  <ActivityTrack
    label="Restart 8 services"
    total={8}
    parts={[
      { role: 'good', count: 4, label: 'done' },
      { role: 'near', count: 2, label: 'running' },
      { role: 'bad', count: 1, label: 'failed' },
    ]}
  />
);

/** Many of them: each part by its share. */
export const Shares = () => (
  <ActivityTrack
    label="Restart 300 services"
    total={300}
    parts={[
      { role: 'good', count: 206, label: 'done' },
      { role: 'near', count: 60, label: 'running' },
      { role: 'bad', count: 12, label: 'failed' },
      { role: 'old', count: 8, label: 'stopped' },
    ]}
  />
);

/** Nobody knows how many there are. */
export const Unknown = () => <ActivityTrack label="Scan files" parts={[]} valueText="Scanning" />;

/** The counts are the last that were seen. */
export const Still = () => (
  <ActivityTrack
    label="Upload files"
    total={5}
    parts={[{ role: 'good', count: 3, label: 'done' }]}
    still
  />
);
