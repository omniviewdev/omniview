import { AccessChip, Stack } from '@omniviewdev/kit';

/** Read access alone: muted, with a lock. The words are the tip and what a screen reader says. */
export const ReadOnly = () => <AccessChip mode="read-only" />;

/** Read and write: the info tone. */
export const ReadWrite = () => <AccessChip mode="read-write" />;

/** Write access alone. */
export const WriteOnly = () => <AccessChip mode="write-only" />;

/** The three modes in a column, as the rows of a table draw them: the chips are as wide as their codes and as tall as a line. */
export const InColumn = () => (
  <Stack gap={4} align="start">
    <AccessChip mode="read-write" />
    <AccessChip mode="read-only" />
    <AccessChip mode="write-only" />
  </Stack>
);
