import { Component, type ErrorInfo, type ReactNode } from 'react';

type Props = {
  /** The view threw while it drew (or in an effect of its own): the host counts it and decides what stands in. */
  readonly onCrash: (error: unknown) => void;
  /** What stands in while the boundary holds an error, until the host's state replaces it. */
  readonly fallback: ReactNode;
  readonly children: ReactNode;
};

type State = { readonly crashed: boolean };

/** One boundary around each view of a plugin: what the view throws stops here, and the row or page it was in keeps drawing (AGENTS rule 29: no plugin takes a window down). */
export class PluginSlotBoundary extends Component<Props, State> {
  static getDerivedStateFromError(): State {
    return { crashed: true };
  }

  override state: State = { crashed: false };

  override componentDidCatch(error: unknown, _info: ErrorInfo): void {
    this.props.onCrash(error);
  }

  override render(): ReactNode {
    return this.state.crashed ? this.props.fallback : this.props.children;
  }
}
