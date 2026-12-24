import { Rating, Stack } from '@omniviewdev/kit';

/** One outlined star and a score for a compact list. */
export function Compact() {
  return <Rating value={4.7} />;
}

/** A filled star and an optional total count in a detail header. */
export function Header() {
  return <Rating value={4.7} variant="header" count={1_205} />;
}

/** An aggregate score and tally above a row with five stars for an individual rating. */
export function Reviews() {
  return (
    <Stack gap={8} align="start">
      <Rating value={4.7} variant="summary" count={1_205} />
      <Rating value={3} variant="stars" />
    </Stack>
  );
}
