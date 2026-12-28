import { useMemo, type ReactNode } from 'react';
import {
  MAX_PARAMS,
  readViewParams,
  VIEW_ADDRESS_BYTES,
  type ViewParams,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { normaliseExtensionView, type ExtensionViewRoute } from '../../../shell/core/tabs';
import { OwnViewContext, type OwnView } from '../../viewParamsHook';

/**
 * The location of a view with other parameters, or what is wrong with them. Plugin data, read as such (`readViewParams`): refused whole where one of them does not fit, and where the address would be over its bound.
 */
export function askedViewParams(
  view: ExtensionViewRoute,
  next: unknown,
): { readonly route: ExtensionViewRoute } | { readonly problem: string } {
  const read = readViewParams(next ?? {});
  if ('problem' in read) {
    return read;
  }

  const route = normaliseExtensionView({ ...view, params: read.params });
  if (route === undefined || (route.params === undefined && Object.keys(read.params).length > 0)) {
    return {
      problem: `the address of the view would be over ${String(VIEW_ADDRESS_BYTES)} bytes (at most ${String(MAX_PARAMS)} short texts)`,
    };
  }

  return { route };
}

/** The functions a visit of a view lends it, the same for as long as the visit is (`ExtensionView`). */
export type OwnViewCalls = Pick<OwnView, 'setParams' | 'openPage'>;

export function LentOwnView({
  calls,
  params,
  children,
}: {
  readonly calls: OwnViewCalls;
  readonly params: ViewParams | undefined;
  readonly children: ReactNode;
}) {
  const lent = useMemo(
    (): OwnView => ({ params, setParams: calls.setParams, openPage: calls.openPage }),
    [calls, params],
  );
  return <OwnViewContext.Provider value={lent}>{children}</OwnViewContext.Provider>;
}
