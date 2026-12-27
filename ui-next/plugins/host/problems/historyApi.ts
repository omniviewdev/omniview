import { Resolved } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/history/service';

// The call of the host's service of what resolved, in a module of its own: a window loads it when there is something to read.
export const resolved = async (encoded: string) => Resolved(encoded);
