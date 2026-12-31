import type { TogetherApi } from './list';

/** The one binding of the lists over several connections to the host. Its client is not exported from the runtime that plugins import. */
export const togetherHost: TogetherApi = {
  open: async (binding, fields, signal) =>
    (await import('../../../../packages/omniviewdev-runtime/src/viewdata/unionView')).openUnionView(
      binding,
      { fields, displayName: true },
      signal,
    ),
};
