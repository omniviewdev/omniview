import { typeVisualKey, type HostRecord } from '@omniviewdev/runtime/ui/v2';
import type { PageAbout } from './tabContext';

// What a page is about, read off its own view for the tab's context (`TabContext.resourceType`, `resourceKey`): a list names its type by the `typeTarget` of its view, a detail page names its type and its resource by the `record` of its view. The page's answers
// are plugin data until they are read: each member is checked as text and a view that gives none says nothing, so the tab's context is never made of what is not there.

const nonempty = (value: unknown): value is string => typeof value === 'string' && value !== '';

/** The key of the type a list reads, from the `typeTarget` its view gave; nothing for one that does not name a provider and a type. */
export function listAbout(typeTarget: unknown): PageAbout | undefined {
  if (typeof typeTarget !== 'object' || typeTarget === null) {
    return undefined;
  }

  const provider: unknown = Reflect.get(typeTarget, 'provider');
  const type: unknown = Reflect.get(typeTarget, 'type');
  return nonempty(provider) && nonempty(type)
    ? { resourceType: typeVisualKey(provider, type) }
    : undefined;
}

/** The key of the type and of the resource a detail page shows, from the record its view displays; nothing while the view displays none. */
export function detailAbout(
  record: (() => HostRecord | undefined) | undefined,
): PageAbout | undefined {
  try {
    const host = record?.();
    if (host === undefined) {
      return undefined;
    }

    const { provider, type } = host.record.reference.address;
    const resourceType =
      nonempty(provider) && nonempty(type) ? typeVisualKey(provider, type) : undefined;
    const resourceKey = nonempty(host.addressKey) ? host.addressKey : undefined;
    return resourceType === undefined && resourceKey === undefined
      ? undefined
      : { resourceType, resourceKey };
  } catch {
    // A page whose record throws says nothing of what it is about; its own hook is the plugin's to fix.
    return undefined;
  }
}
