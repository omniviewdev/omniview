import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { LinkProvider, type LinkActivation, type LinkedResource, type LinkHandler } from '../Link';
import { VisualSourceProvider } from '../ResourceGlyph';
import { ResourceRef, type ResourceRefProps } from './ResourceRef';
import * as examples from './ResourceRef.examples';

const GADGET: LinkedResource = {
  plugin: 'acme',
  connection: 'north',
  reference: {
    address: {
      provider: 'acme',
      type: 'gadgets',
      scope: [{ dimension: 'bay', value: 'east' }],
      id: 'bolt',
    },
  },
};
const SPROCKET: LinkedResource = {
  ...GADGET,
  reference: { address: { ...GADGET.reference.address, type: 'sprockets', id: 'cog' } },
};

const FACTS = {
  type: 'click',
  button: 0,
  metaKey: false,
  ctrlKey: false,
  shiftKey: false,
  altKey: false,
};

/** A host with a page for a gadget and none for a sprocket. */
function hostOf() {
  const onOpen = vi.fn<(resource: LinkedResource, activation: LinkActivation) => void>();
  const onPage = vi.fn<(target: { readonly page: string }) => void>();
  const handler: LinkHandler = {
    hrefOf: (target) => `#/${target.page}`,
    onOpen: (target) => {
      onPage(target);
    },
    resources: {
      hrefOf: ({ plugin, reference: { address } }) =>
        address.type === 'gadgets' ? `#/${plugin}/gadget?name=${address.id}` : undefined,
      onOpen,
    },
  };
  return { handler, onOpen, onPage };
}

const refOf = (container: HTMLElement): HTMLElement => {
  const found = container.querySelector<HTMLElement>('[data-ov-part="resource-ref"]');
  if (found === null) {
    throw new Error('no reference was drawn');
  }

  return found;
};

describe('a resource the host has a page for', () => {
  it('is one link, named by its kind and its name, at the address the host gives, with the mark, the kind and the name inside it', () => {
    const { handler } = hostOf();
    const { container } = render(
      <LinkProvider handler={handler}>
        <ResourceRef kind="Gadget" name="bolt" target={{ resource: GADGET }} />
      </LinkProvider>,
    );

    const link = screen.getByRole('link', { name: 'Gadget bolt' });
    expect(link.getAttribute('href')).toBe('#/acme/gadget?name=bolt');
    expect(container.querySelectorAll('a')).toHaveLength(1);
    expect(within(link).getByText('Gadget').textContent).toBe('Gadget');
    expect(refOf(container).getAttribute('data-ov-linked')).toBe('true');
    expect(refOf(container).hasAttribute('data-ov-state')).toBe(false);
  });

  it('hands the resource and what the person did to the host, as a link does: a plain click, a modified click, a middle click', () => {
    const { handler, onOpen } = hostOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceRef kind="Gadget" name="bolt" target={{ resource: GADGET }} />
      </LinkProvider>,
    );
    const link = screen.getByRole('link');

    expect(fireEvent.click(link)).toBe(false);
    fireEvent.click(link, { metaKey: true });
    fireEvent(link, new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }));
    expect(onOpen.mock.calls).toEqual([
      [GADGET, FACTS],
      [GADGET, { ...FACTS, metaKey: true }],
      [GADGET, { ...FACTS, type: 'auxclick', button: 1 }],
    ]);
  });

  it("is a link to a page of the plugin it is in, when its target is a page: the host's page handler opens it", () => {
    const { handler, onPage, onOpen } = hostOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceRef
          kind="Gadget"
          name="bolt"
          target={{ page: 'gadget', params: { name: 'bolt' } }}
        />
      </LinkProvider>,
    );

    fireEvent.click(screen.getByRole('link'));
    expect(onPage).toHaveBeenCalledWith({ page: 'gadget', params: { name: 'bolt' } });
    expect(onOpen).not.toHaveBeenCalled();
  });
});

describe('a resource the host has no page for', () => {
  it("keeps its name in sight, is no link, opens nothing, and says so by a mark with the caller's words", () => {
    const { handler, onOpen, onPage } = hostOf();
    const { container } = render(
      <LinkProvider handler={handler}>
        <ResourceRef
          kind="Sprocket"
          name="cog"
          target={{ resource: SPROCKET }}
          unavailable="No page shows this"
        />
      </LinkProvider>,
    );

    expect(screen.queryByRole('link')).toBeNull();
    expect(refOf(container).textContent).toBe('Sprocketcog');
    expect(refOf(container).getAttribute('data-ov-state')).toBe('unavailable');
    expect(screen.getByRole('img', { name: 'No page shows this' })).not.toBeNull();
    fireEvent.click(screen.getByText('cog'));
    expect(onOpen).not.toHaveBeenCalled();
    expect(onPage).not.toHaveBeenCalled();
  });

  it('draws no mark when it is given no words for one, and a host without `resources` is the same', () => {
    const quiet: LinkHandler = { hrefOf: () => '#', onOpen: () => undefined };
    const { container } = render(
      <LinkProvider handler={quiet}>
        <ResourceRef kind="Gadget" name="bolt" target={{ resource: GADGET }} />
      </LinkProvider>,
    );

    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.queryByRole('img', { name: /./ })).toBeNull();
    expect(refOf(container).getAttribute('data-ov-state')).toBe('unavailable');
  });

  it('is told by the caller too: a state of `unavailable` is no link whatever the host would say', () => {
    const { handler } = hostOf();
    const { container } = render(
      <LinkProvider handler={handler}>
        <ResourceRef
          kind="Gadget"
          name="bolt"
          state="unavailable"
          target={{ resource: GADGET }}
          unavailable="Nothing opens it"
        />
      </LinkProvider>,
    );

    expect(screen.queryByRole('link')).toBeNull();
    expect(refOf(container).getAttribute('data-ov-state')).toBe('unavailable');
    expect(screen.getByRole('img', { name: 'Nothing opens it' })).not.toBeNull();
  });
});

describe('a stub', () => {
  it('draws the kind and the mark and has no name and no link in the DOM, whatever a caller that the types do not reach gives it', () => {
    const { handler } = hostOf();
    const given = {
      kind: 'Gadget',
      state: 'stub',
      name: 'bolt',
      target: { resource: GADGET },
    } as unknown as ResourceRefProps;
    const { container } = render(
      <LinkProvider handler={handler}>
        <ResourceRef {...given} />
      </LinkProvider>,
    );

    expect(refOf(container).textContent).toBe('Gadget');
    expect(container.textContent).not.toContain('bolt');
    expect(container.querySelector('a, [data-ov-part="name"]')).toBeNull();
    expect(refOf(container).getAttribute('data-ov-state')).toBe('stub');
  });

  it('needs no provider: it is not a link', () => {
    const { container } = render(<ResourceRef kind="Gadget" state="stub" />);
    expect(refOf(container).textContent).toBe('Gadget');
  });
});

describe('a name that is gone, and a name with no target', () => {
  it('strikes a removed name and takes its link away, whatever target it has', () => {
    const { handler } = hostOf();
    const { container } = render(
      <LinkProvider handler={handler}>
        <ResourceRef kind="Gadget" name="bolt" state="removed" target={{ resource: GADGET }} />
      </LinkProvider>,
    );

    expect(screen.queryByRole('link')).toBeNull();
    expect(refOf(container).getAttribute('data-ov-state')).toBe('removed');
    expect(refOf(container).textContent).toBe('Gadgetbolt');
  });

  it('is text with no target, and needs no provider for it', () => {
    const { container } = render(<ResourceRef kind="Gadget" name="bolt" mono />);
    expect(screen.queryByRole('link')).toBeNull();
    expect(refOf(container).hasAttribute('data-ov-state')).toBe(false);
    expect(container.querySelector('[data-ov-part="name"]')?.getAttribute('data-ov-mono')).toBe(
      'true',
    );
  });
});

describe('the mark', () => {
  const VISUALS = { 'type:gadgets': { icon: 'wrench' } };
  const source = {
    get: (key: string) => VISUALS[key as keyof typeof VISUALS],
    subscribe: () => () => undefined,
  };

  it("is the glyph the window's store holds for the type, else the fallback", () => {
    const { container } = render(
      <VisualSourceProvider source={source}>
        <ResourceRef kind="Gadget" name="bolt" type="type:gadgets" />
        <ResourceRef kind="Sprocket" name="cog" type="type:sprockets" fallback="package" />
      </VisualSourceProvider>,
    );

    const [typed, fallen] = container.querySelectorAll('[data-ov-part="resource-ref"]');
    expect(typed?.querySelector('svg')).not.toBeNull();
    expect(fallen?.querySelector('svg')).not.toBeNull();
    expect(typed?.querySelector('svg')?.innerHTML).not.toBe(
      fallen?.querySelector('svg')?.innerHTML,
    );
  });
});

describe('the examples', () => {
  it('draw every state in a provider', () => {
    for (const [name, Example] of Object.entries(examples)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelector('[data-ov-part="resource-ref"]'), name).not.toBeNull();
      unmount();
    }
  });
});
