import { Stack } from '@omniviewdev/kit';
import { GivesStrip } from './GivesStrip';

const ALL = [
  { icon: 'chart-column', label: 'Metrics' },
  { icon: 'scroll-text', label: 'Logs' },
  { icon: 'route', label: 'Traces' },
  { icon: 'bell', label: 'Incidents' },
] as const;

/** One kind, several kinds, and the glyphs alone, which keep their words for a screen reader and as tips. */
export const Strips = () => (
  <Stack gap={8}>
    <GivesStrip label="Gives" gives={ALL.slice(0, 1)} />
    <GivesStrip label="Gives" gives={ALL} />
    <GivesStrip label="Gives" gives={ALL} glyphsOnly />
  </Stack>
);

/** A long word of a plugin is cut to one line; a glyph nobody knows is a plain box. */
export const Hostile = () => (
  <GivesStrip label="Gives" gives={[{ icon: 'constructor', label: 'Aufzeichnungen aller Ereignisse dieses Dienstes und seiner Nachbarn seit dem Anfang '.repeat(4) }]} />
);
