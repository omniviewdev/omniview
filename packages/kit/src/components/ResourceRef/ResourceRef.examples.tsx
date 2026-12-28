import {
  LinkProvider,
  ResourceRef,
  Stack,
  VisualSourceProvider,
  type LinkHandler,
  type LinkedResource,
  type TileVisual,
  type VisualSource,
} from '@omniviewdev/kit';

// A fixed source in place of the host's store: the mark of two kinds of thing, as the host would resolve them for their plugin.
const VISUALS: Readonly<Record<string, TileVisual>> = {
  'type:gadgets': { icon: 'layers', tone: 'blue' },
  'type:sprockets': { icon: 'wrench', tone: 'orange' },
};
const source: VisualSource = { get: (key) => VISUALS[key], subscribe: () => () => undefined };

const GADGET: LinkedResource = {
  plugin: 'acme',
  connection: 'north',
  reference: {
    address: {
      provider: 'acme',
      type: 'gadgets',
      scope: [{ dimension: 'bay', value: 'east' }],
      id: 'bolt-7x5nx',
    },
  },
};

const withName = (resource: LinkedResource, type: string, id: string): LinkedResource => ({
  ...resource,
  reference: { address: { ...resource.reference.address, type, id } },
});

/** A host that has a page for a gadget and none for anything else: a resource is a link only where the host says where it goes. */
const HANDLER: LinkHandler = {
  hrefOf: (target) => `#/${target.page}`,
  onOpen: () => undefined,
  resources: {
    hrefOf: ({ plugin, reference: { address } }) =>
      address.type === 'gadgets' ? `#/${plugin}/gadget?name=${address.id}` : undefined,
    onOpen: () => undefined,
  },
};

/** A resource the host has a page for: the mark of its kind, the kind in words and the name, as one link with the address and the clicks of a `Link`. Hover it, Tab to it, or click it. */
export const Linked = () => (
  <VisualSourceProvider source={source}>
    <LinkProvider handler={HANDLER}>
      <ResourceRef
        kind="Gadget"
        type="type:gadgets"
        name="bolt-7x5nx"
        target={{ resource: GADGET }}
      />
    </LinkProvider>
  </VisualSourceProvider>
);

/** A reference with no target is text: the same line, with no link. */
export const Plain = () => (
  <VisualSourceProvider source={source}>
    <ResourceRef kind="Gadget" type="type:gadgets" name="bolt-7x5nx" />
  </VisualSourceProvider>
);

/** A resource the host has no page for: the name stays in sight, it is not a link, and a mark says why. The words of the mark are the caller's. */
export const Unavailable = () => (
  <VisualSourceProvider source={source}>
    <LinkProvider handler={HANDLER}>
      <ResourceRef
        kind="Sprocket"
        type="type:sprockets"
        name="cog-4"
        target={{ resource: withName(GADGET, 'sprockets', 'cog-4') }}
        unavailable="No page shows this"
      />
    </LinkProvider>
  </VisualSourceProvider>
);

/** A resource that is gone: its name is struck and muted, and it goes nowhere. */
export const Removed = () => (
  <VisualSourceProvider source={source}>
    <ResourceRef kind="Gadget" type="type:gadgets" name="bolt-3a9" state="removed" />
  </VisualSourceProvider>
);

/** What a window is told of a resource it may not read: the mark and the kind, and nothing else. There is no name to draw and no page to go to. */
export const Stub = () => (
  <VisualSourceProvider source={source}>
    <ResourceRef kind="Gadget" type="type:gadgets" state="stub" />
  </VisualSourceProvider>
);

/** An identifier in the code face, and a box narrower than the name: the start gives way with an ellipsis and the end stays whole, in a link as in text. */
export const Narrow = () => (
  <VisualSourceProvider source={source}>
    <LinkProvider handler={HANDLER}>
      <Stack gap={4} align="start">
        <ResourceRef
          kind="Gadget"
          type="type:gadgets"
          name="bolt-for-the-reconciliation-team-7x5nx"
          mono
          tail={8}
          target={{
            resource: withName(GADGET, 'gadgets', 'bolt-for-the-reconciliation-team-7x5nx'),
          }}
        />
      </Stack>
    </LinkProvider>
  </VisualSourceProvider>
);
