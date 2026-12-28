import { resourceVisualKey, typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { normaliseSubject } from '../core/tabs/subject';
import type { VisualSubject } from '../core/tabs';

// What a session is about, for its glyph: the keys the window's visual store knows its resource by. A target says WHICH resource (the host's address key) and of what type; the host makes the keys (nobody concatenates them) and the
// store, fed by the backend, says what they look like. The tab and the card draw the tool's glyph with the resource as a badge on it; a resource that has no visual of its own is drawn as its type is, and a store that knows
// neither leaves the glyph the target gave (the kind's own).

/** How a target names the resource its session belongs to, besides the words and the route of its card: the host's address key (`HostRecord.addressKey`) and the provider and type of the resource. Both are optional: a plugin that knows neither says none. */
export type ResourceIdentity = {
  readonly addressKey?: string | undefined;
  readonly type?: { readonly provider: string; readonly type: string } | undefined;
};

/** The subject of a session whose target named `resource`: its key, its type's key and the kind's glyph. `undefined` for a session that is about no resource, and for a resource that names none of the three. */
export function subjectOfResource(
  resource: (ResourceIdentity & { readonly icon?: string | undefined }) | undefined,
): VisualSubject | undefined {
  if (resource === undefined) {
    return undefined;
  }

  const { addressKey, type, icon } = resource;
  return normaliseSubject({
    visual:
      typeof addressKey === 'string' && addressKey !== ''
        ? resourceVisualKey(addressKey)
        : undefined,
    type:
      typeof type?.provider === 'string' &&
      typeof type.type === 'string' &&
      type.provider !== '' &&
      type.type !== ''
        ? typeVisualKey(type.provider, type.type)
        : undefined,
    fallback: icon,
  });
}
