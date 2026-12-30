import { Component, type ErrorInfo, type ReactNode } from 'react';

type RootBoundaryProps = {
  /** Told once of each failure, in the commit that draws the fallback: the telemetry boundary record (`source` root_boundary). */
  readonly report?:
    | ((error: unknown, info: { componentStack?: string | null }) => void)
    | undefined;
  /** What the window draws once its content threw. */
  readonly fallback: ReactNode;
  readonly children: ReactNode;
};

type RootBoundaryState = { readonly failed: boolean };

/**
 * The window's last boundary: a render or lifecycle error that no placement's boundary caught takes down the content, and the window draws `fallback` (a way to
 * reload) instead of a blank page. The failure goes to the console as well as to `report`; a report that throws changes nothing.
 */
export class RootBoundary extends Component<RootBoundaryProps, RootBoundaryState> {
  static getDerivedStateFromError(): RootBoundaryState {
    return { failed: true };
  }

  state: RootBoundaryState = { failed: false };

  componentDidCatch(error: unknown, info: ErrorInfo): void {
    console.error('[window] the window failed to render', error, info.componentStack);
    try {
      this.props.report?.(error, info);
    } catch {
      // Counting the failure never changes what the window draws.
    }
  }

  render(): ReactNode {
    return this.state.failed ? this.props.fallback : this.props.children;
  }
}
