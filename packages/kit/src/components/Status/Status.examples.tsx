import { Stack, Status, StatusMark } from '@omniviewdev/kit';
import { REPEATED_STARTUP_FAILURE } from './exampleRefinement';

/** A good verdict or outcome: the filled check, pinned to the success colour. */
export const Healthy = () => <Status role="healthy">Passed</Status>;

/** Up and doing its work: the play glyph. It asserts no verdict, so it is not the check. */
export const Running = () => <Status role="running">Running</Status>;

/** Work under way: the loader. */
export const InProgress = () => <Status role="progress">Shutting down</Status>;

/** Last known progress, not an assertion that the operation is still running. */
export const Snapshot = () => (
  <Status role="progress" motion="still">
    Copying at disconnect
  </Status>
);

/** Work that waits to start: the clock, still the progress role. */
export const Queued = () => (
  <Status role="progress" queued>
    Pending
  </Status>
);

/** Needs a look and is not broken: the warning glyph. */
export const Attention = () => <Status role="attention">Attention</Status>;

/** It failed or cannot work: the error glyph. The platform's word keeps its spelling. */
export const Failed = () => <Status role="error">Failed</Status>;

/** Stopped, disabled or disconnected, with nothing wrong: the minus in a circle. */
export const Stopped = () => <Status role="stopped">Stopped</Status>;

/** An informational message or an available update. */
export const Info = () => <Status role="info">Update available</Status>;

/** The whole table in one column: the glyphs share one left axis, whatever the length of the word. */
export const AllRoles = () => (
  <Stack gap={8} align="start">
    <Status role="healthy">Passed</Status>
    <Status role="running">Running</Status>
    <Status role="progress">Shutting down</Status>
    <Status role="progress" queued>
      Pending
    </Status>
    <Status role="attention">Attention</Status>
    <Status role="error">Failed</Status>
    <Status role="stopped">Stopped</Status>
    <Status role="info">Update available</Status>
  </Stack>
);

/** The state that most rows of a list are in, drawn quietly, so that the others stand out. */
export const Muted = () => (
  <Stack gap={8} align="start">
    <Status role="stopped" tone="muted">
      Disconnected
    </Status>
    <Status role="healthy">Connected</Status>
  </Stack>
);

/** A plugin can distinguish failures by ink without inventing a new glyph. Missing paint falls back to the parent. */
export const Refinements = () => (
  <Stack gap={8} align="start">
    <Status role="error" data-example-status="base">
      Failed
    </Status>
    <Status role="error" data-example-status="refined" refinement={REPEATED_STARTUP_FAILURE}>
      Startup keeps failing
    </Status>
    <Status
      role="error"
      data-example-status="fallback"
      refinement={{ owner: 'fixture-a-ok', id: 'restart-needed', refines: 'status-error' }}
    >
      Restart needed
    </Status>
    <Status
      role="error"
      data-example-status="dark-only"
      refinement={{
        owner: 'fixture-a-ok',
        id: 'retry-stalled',
        refines: 'status-error',
        defaults: { dark: '#DF9490' },
      }}
    >
      Retry stalled
    </Status>
  </Stack>
);

/** The glyph alone, for a control that has no room for the word and says it in its own name and tip. */
export const Mark = () => <StatusMark role="attention" />;

/** A boolean is not a state: it prints as plain words, with no glyph, whatever role it was given. */
export const BooleanWord = () => <Status role="stopped">No</Status>;
