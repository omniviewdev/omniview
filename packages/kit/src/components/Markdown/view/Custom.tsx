import { Component, createElement, Suspense, type ReactNode } from 'react';
import type { MarkdownRenderer } from '../types';

type BoundaryProps = {
  /** What is drawn, and with what. Another one is tried again. */
  readonly of: unknown;
  readonly renderer: unknown;
  readonly standard: ReactNode;
  readonly children: ReactNode;
};
type BoundaryState = Pick<BoundaryProps, 'of' | 'renderer'> & { readonly hasFailed: boolean };

/** Draws the standard in place of a caller's renderer that fails, so that one block never takes the document with it. */
class Boundary extends Component<BoundaryProps, BoundaryState> {
  static getDerivedStateFromError() {
    return { hasFailed: true };
  }

  static getDerivedStateFromProps({ of, renderer }: BoundaryProps, state: BoundaryState) {
    return of === state.of && renderer === state.renderer
      ? null
      : { of, renderer, hasFailed: false };
  }

  override state: BoundaryState = {
    of: this.props.of,
    renderer: this.props.renderer,
    hasFailed: false,
  };

  override render(): ReactNode {
    return this.state.hasFailed ? this.props.standard : this.props.children;
  }
}

/** What a caller draws in place of the standard. It is a component of its own, so it may use hooks. */
export function custom<Data extends Record<string, unknown>>(
  renderer: MarkdownRenderer<Data> | undefined,
  data: Data,
  of: unknown,
  standard: ReactNode,
): ReactNode {
  return renderer === undefined ? (
    standard
  ) : (
    <Boundary of={of} renderer={renderer} standard={standard}>
      {/* A component that is still loading keeps its own place, and not that of the whole document. */}
      <Suspense fallback={standard}>{createElement(renderer, { ...data, standard })}</Suspense>
    </Boundary>
  );
}
