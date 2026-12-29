import { Component, type ReactNode } from 'react';

type Props = {
  /** Told once, so that the caller can show something else. */
  readonly onFail: () => void;
  readonly children: ReactNode;
};

/** Around notes that a newer Omniview wrote. Whatever they hold, the update that they are about stays on offer: the window could not be repaired without it. */
export class NewsBoundary extends Component<Props, { readonly failed: boolean }> {
  static getDerivedStateFromError(): { readonly failed: boolean } {
    return { failed: true };
  }

  override state = { failed: false };

  override componentDidCatch(error: unknown): void {
    console.warn('[updates] the release notes could not be drawn', error);
    this.props.onFail();
  }

  override render(): ReactNode {
    return this.state.failed ? null : this.props.children;
  }
}
