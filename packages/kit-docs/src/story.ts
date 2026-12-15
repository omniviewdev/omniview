import { storyPrefix, storyTitle } from '../scripts/nav.ts';
import { exampleSlug } from './exampleName.ts';

/** Where an example's story is in Storybook, under the site root. A part's stories sit under its category: `Kit/<Category>/<Part>`. */
export const storyPath = (placement: { category: string; label: string }, example: string) =>
  `storybook/?path=/story/${storyPrefix(storyTitle(placement.category, placement.label, false))}--${exampleSlug(example)}`;
