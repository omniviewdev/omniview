import { ChooserPanel, PopoverPanel } from '@omniviewdev/kit';
import { useId, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import type { ShellSidebarViews } from './registration';

/** The list of a sidebar's trees: which are drawn, and in which order. It opens over the sidebar and gives the focus back to what had it. */
export default function SidebarViews({
  views,
  anchor,
}: {
  readonly views: ShellSidebarViews;
  readonly anchor: RefObject<HTMLElement | null>;
}) {
  const id = useId();
  // Under the first header, whichever pane that is now.
  const [top] = useState<RefObject<HTMLElement | null>>(() => ({
    get current() {
      return anchor.current?.querySelector<HTMLElement>('[data-ov-part="pane-header"]') ?? null;
    },
  }));
  const from = useRef<Element | null>(null);
  useLayoutEffect(() => {
    from.current = document.activeElement;
  }, []);
  return (
    <PopoverPanel
      id={id}
      label="Sidebar views"
      anchor={top}
      width={280}
      align="start"
      onClose={(restoreFocus) => {
        views.onClose();
        if (restoreFocus) {
          const target =
            from.current instanceof HTMLElement &&
            from.current.isConnected &&
            from.current !== document.body
              ? from.current
              : anchor.current?.querySelector<HTMLElement>('[data-shell-focus]');
          target?.focus({ preventScroll: true });
        }
      }}
    >
      <ChooserPanel
        label="Sidebar views"
        noun="views"
        columns={views.items}
        layout={views.layout}
        onLayoutChange={(next) => views.onChange?.(next)}
        disabledReason={
          views.onChange === undefined ? 'The choice cannot be saved now.' : undefined
        }
        hint="Drag a view, or press Alt with Up or Down, to move it."
        note={views.note}
        reset={{ label: 'Reset views', unchanged: 'Every view is shown, in the first order.' }}
      />
    </PopoverPanel>
  );
}
