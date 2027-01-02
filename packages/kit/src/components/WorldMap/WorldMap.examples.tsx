import { WorldMap, type WorldMapPin } from '@omniviewdev/kit';

const pin = (
  id: string,
  latitude: number,
  longitude: number,
  value: number,
  tone?: WorldMapPin['tone'],
): WorldMapPin => ({
  id,
  latitude,
  longitude,
  label: id,
  value,
  valueText: `${String(value)}%`,
  tone,
});

const SITES: readonly WorldMapPin[] = [
  pin('Virginia', 39, -77.5, 31),
  pin('Frankfurt', 50.1, 8.7, 12),
  pin('Dublin', 53.3, -6.3, 14),
  pin('London', 51.5, -0.1, 12),
  pin('San Francisco', 37.7, -122.4, 8),
  pin('Tokyo', 35.7, 139.7, 7),
  pin('Singapore', 1.35, 103.8, 6),
  pin('Dallas', 32.8, -96.8, 5),
  pin('Mumbai', 19.1, 72.9, 2),
  pin('São Paulo', -23.5, -46.6, 2),
  pin('Cape Town', -33.9, 18.4, 1),
  pin('Sydney', -33.9, 151.2, 3),
];

/** Twelve sites by their share of requests: the largest six that find room are labelled, and every one says itself in its tip. */
export const Default = () => <WorldMap label="Where requests enter" pins={SITES} />;

/** A tone says a state, and the words say it too. */
export const Tones = () => (
  <WorldMap
    label="Sites by health"
    pins={[
      { ...pin('Virginia', 39, -77.5, 60, 'success'), valueText: 'healthy' },
      { ...pin('Frankfurt', 50.1, 8.7, 30, 'warning'), valueText: 'degraded' },
      { ...pin('Sydney', -33.9, 151.2, 10, 'error'), valueText: 'down' },
    ]}
  />
);

/** A label near the right edge stands to the left of its pin. */
export const Edges = () => (
  <WorldMap
    label="Sites at the edges"
    pins={[pin('Auckland', -36.8, 174.8, 40), pin('Anchorage', 61.2, -149.9, 20)]}
  />
);

/** Without a pin the map stands alone. */
export const Empty = () => <WorldMap label="No sites" pins={[]} />;
