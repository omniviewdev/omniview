import { Component, createContext, type ErrorInfo, type ReactNode } from 'react';

/**
 * Where the window counts what its boundaries catch, besides `onError` and the console: the host gives it the telemetry boundary record (ui-next/telemetry/boot.ts),
 * which keeps the error's class, a scrubbed one-line message, the plugin the boundary names and, on this machine only, the raw message and stacks. A report that throws
 * is ignored: counting a failure never changes what the boundary draws.
 */
export type PlacementReport = (error: unknown, info: ErrorInfo, plugin: string | undefined) => void;

export const PlacementReportContext = createContext<PlacementReport | undefined>(undefined);

type BoundaryProps = {
  /** Where the boundary sits, as the report says it: a placement's id (`detail-tab`), or a place the host draws for itself (`acme page widgets`, `terminal menu`). */
  readonly placement: string;
  /** What to draw instead of the children once one of them threw, and how to try them again. */
  readonly fallback: (retry: () => void, error: Error) => ReactNode;
  /** The boundary tries its children again when this changes, by identity, before it draws anything: the route moved to another page, a new visit began, the plugin gave another section. A failure belongs to the data that caused it, and is not carried to other data. */
  readonly resetKey?: unknown;
  /**
   * Told once of each failure, in the commit that draws the fallback. When it is given it is the report, and the boundary says nothing of its own: the host points it at `extensionDiagnostics.ts` for what a contributor draws, so the failure is
   * recorded under the contributor's name. Absent, the failure goes to the console.
   */
  readonly onError?: ((error: unknown, info: ErrorInfo) => void) | undefined;
  /** The plugin whose code the boundary holds, when its owner knows it: the report names it. */
  readonly plugin?: string | undefined;
  readonly children: ReactNode;
};

type BoundaryState = {
  readonly error: Error | undefined;
  /** The key `error` is about: when the props bring another, the boundary tries its children again (`getDerivedStateFromProps`). */
  readonly resetKey: unknown;
};

/**
 * The one error boundary for what a plugin gives the window to draw. A page, a section, a summary, a sidebar, a session, a menu or a contributed view that throws while it renders takes down what the boundary holds and nothing around it. It
 * catches render and lifecycle errors, as every boundary does; an error in an event handler or an async callback is the plugin's to handle. The error is reported (`onError`, else the console), never drawn: its words are the plugin's.
 *
 * It lives in the page package, which knows no plugin and imports none: what it needs of a plugin, the report and the look of the failure, its owner gives it. Retry draws the children again, and so does a new `resetKey`.
 */
export class PlacementBoundary extends Component<BoundaryProps, BoundaryState> {
  static contextType = PlacementReportContext;

  static getDerivedStateFromError(error: unknown): Partial<BoundaryState> {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  static getDerivedStateFromProps(
    props: BoundaryProps,
    state: BoundaryState,
  ): Partial<BoundaryState> | null {
    return props.resetKey === state.resetKey
      ? null
      : { resetKey: props.resetKey, error: undefined };
  }

  declare context: PlacementReport | undefined;

  state: BoundaryState = { error: undefined, resetKey: this.props.resetKey };

  componentDidCatch(error: unknown, info: ErrorInfo): void {
    const { placement, onError, plugin } = this.props;
    try {
      this.context?.(error, info, plugin);
    } catch {
      // The count is not the report: a failing one changes nothing the boundary does.
    }

    if (onError === undefined) {
      console.error(`[placements] ${placement} failed to render`, error, info.componentStack);
    } else {
      onError(error, info);
    }
  }

  retry = (): void => {
    this.setState({ error: undefined });
  };

  render(): ReactNode {
    return this.state.error === undefined
      ? this.props.children
      : this.props.fallback(this.retry, this.state.error);
  }
}
