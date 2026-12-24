import { Stack } from '@omniviewdev/kit';
import { SourceMark } from './SourceMark';

/** The marks of types of source: a mark the page holds, a mark the kit holds, a glyph, and a name nobody knows. */
export const Marks = () => (
  <Stack direction="row" gap={8}>
    <SourceMark icon="SiPrometheus" />
    <SourceMark icon="SiGrafana" />
    <SourceMark icon="SiPostgresql" />
    <SourceMark icon="database" />
    <SourceMark icon="SiUnlisted" />
  </Stack>
);

/** With the state of the source on the corner. */
export const States = () => (
  <Stack direction="row" gap={8}>
    <SourceMark icon="SiGrafana" status="error" />
    <SourceMark icon="SiPrometheus" status="attention" />
    <SourceMark icon="database" status="progress" />
  </Stack>
);

/** The tile of a row. */
export const Small = () => (
  <Stack direction="row" gap={8}>
    <SourceMark icon="SiPrometheus" size={24} />
    <SourceMark icon="SiGrafana" size={24} status="error" />
    <SourceMark icon="database" size={24} />
  </Stack>
);
