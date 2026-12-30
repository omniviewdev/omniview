import type { NamedConnection } from '@omniviewdev/runtime/ui/v2';
import { ConnectionLabel } from '../../ConnectionLabel';
import { usersOf } from '../model';

/** Who reads a source, on one line: the one connection by its tile and its name, more by the first name and a number. */
export function Users({ of }: { readonly of: readonly NamedConnection[] }) {
  const [only, second] = of;
  return only !== undefined && second === undefined ? (
    <ConnectionLabel connection={only} />
  ) : (
    usersOf(of.map(({ name }) => name))
  );
}
