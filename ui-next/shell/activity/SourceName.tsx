import { Chip, type IconName } from '@omniviewdev/kit';
import type { Operation } from '../panel/operations/types';

type Source = Omit<Operation['source'], 'id'>;

/** A plugin chooses its name and its id, and not its mark. */
export const markOf = ({ isHost }: Source): IconName => (isHost ? 'badge-check' : 'puzzle');

/** Whose something is: a plugin by the mark of plugins, and Omniview by its own. */
export function SourceName({ source }: { readonly source: Source }) {
  return (
    <Chip size="small" tone={source.isHost ? 'neutral' : 'muted'} icon={markOf(source)}>
      {source.isHost ? 'Omniview' : source.name}
    </Chip>
  );
}
