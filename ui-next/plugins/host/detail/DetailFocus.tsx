import { Component, type ReactNode } from 'react';

type Props = { readonly id: string; readonly selected: string; readonly children: ReactNode };
type Focus = { readonly node: Element; readonly trigger?: Element; readonly inDialog?: boolean };

/** Capture the actual focused node before React removes it, including a popup belonging to the detail trigger. */
export class DetailFocus extends Component<Props> {
  getSnapshotBeforeUpdate(): Focus | null {
    const active = document.activeElement;
    if (!active || active === document.body || document.hidden) {
      return null;
    }

    const panel = document.getElementById(`${this.props.id}-panel`);
    const popup = active.closest('[role="menu"]');
    if (popup?.id) {
      const trigger = [
        ...(panel?.querySelectorAll('[aria-haspopup="menu"][aria-controls]') ?? []),
      ].find((t) => t.getAttribute('aria-controls') === popup.id);
      if (trigger) {
        return { node: active, trigger };
      }
    }

    // The page's layer (the sheets and dialogs its sections open) is outside the panel's box and is part of the page's focus.
    if (
      active.closest('[data-detail-layer]') !== null ||
      (panel &&
        (panel.contains(active) ||
          // Only the selected tab names the panel; the arrows may have the focus on the next one already.
          (active.getAttribute('role') === 'tab' && active.id.startsWith(`${this.props.id}-tab-`))))
    ) {
      return { node: active, inDialog: active.closest('dialog') !== null };
    }

    return null;
  }

  componentDidUpdate(before: Props, _state: unknown, focused: Focus | null): void {
    if (!focused) {
      return;
    }

    const restore = () => {
      const active = document.activeElement;
      const panel = `${this.props.id}-panel`;
      const lost =
        !focused.node.isConnected ||
        (before.selected !== this.props.selected && focused.node.id === panel);
      if (!lost || document.hidden || (active !== document.body && active?.id !== panel)) {
        return;
      }

      const target = document.getElementById(`${this.props.id}-tab-${this.props.selected}`);
      const slot = target?.closest<HTMLElement>('[data-page-slot]');
      if (slot?.style.display !== 'none') {
        target?.focus({ preventScroll: true });
      }
    };

    // Let Sheet restore its opener and MenuHost release its portal before falling back to the tab.
    if (
      focused.inDialog === true ||
      (focused.trigger && !focused.trigger.isConnected && focused.node.isConnected)
    ) {
      queueMicrotask(restore);
    } else {
      restore();
    }
  }

  render(): ReactNode {
    return this.props.children;
  }
}
