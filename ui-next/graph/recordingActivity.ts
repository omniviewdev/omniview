import type { GraphHistoryRecording } from '@omniviewdev/runtime/models';
import { useEffect } from 'react';
import { activity, type ActivityHandle } from '../shell/activity';

// One task per connection, shared by the Graph page and all detail tabs. These are
// observers, not owners: leaving the last view releases the indicator, not recording.
type Observation = { readers: number; task?: ActivityHandle };
const observations = new Map<string, Observation>();

export function useRecordingActivity(
  plugin: string,
  connection: string,
  recording: GraphHistoryRecording | undefined,
) {
  const key =
    recording?.connected && !recording.clearing ? JSON.stringify([plugin, connection]) : undefined;
  useEffect(() => {
    if (!key) {
      return;
    }

    const entry: Observation = observations.get(key) ?? { readers: 0 };
    entry.readers++;
    observations.set(key, entry);
    return () => {
      if (--entry.readers === 0) {
        entry.task?.finish('cancelled');
        observations.delete(key);
      }
    };
  }, [key]);

  useEffect(() => {
    if (!key || !recording) {
      return;
    }

    const entry = observations.get(key);
    if (!entry) {
      return;
    }

    let starting = 0;
    let running = 0;
    let blocked = 0;
    for (const { state } of recording.types) {
      if (state === 'starting') {
        starting++;
      } else if (state === 'recording') {
        running++;
      } else if (state === 'interrupted' || state === 'incomplete' || state === 'stopped') {
        blocked++;
      }
    }

    if (!recording.environment || starting > 0) {
      entry.task ??= activity.start('Starting graph recording', key);
      if (!recording.environment) {
        entry.task.update('Waiting for the recording environment');
      } else {
        entry.task.update('Kinds recording', running, running + starting + blocked);
      }
    } else if (entry.task) {
      entry.task.finish(
        blocked ? 'failed' : 'done',
        `${running} recording · ${blocked} stopped, incomplete or interrupted`,
      );
      delete entry.task;
    }
  }, [key, recording]);
}
