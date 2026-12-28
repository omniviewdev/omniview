import { Component, createElement, type ReactNode } from 'react';
import type { MarkdownRenderer } from '../types';

type BoundaryProps = {
  /** What is drawn. Another one is tried again. */
  readonly of: unknown;
  readonly standard: ReactNode;
  readonly children: ReactNode;
};
type BoundaryState = { readonly of: unknown; readonly hasFailed: boolean };

/** Draws the standard in place of a caller's renderer that fails, so that one block never takes the document with it. */
class Boundary extends Component<BoundaryProps, BoundaryState> {
  static getDerivedStateFromError() {
    return { hasFailed: true };
  }

  static getDerivedStateFromProps({ of }: BoundaryProps, state: BoundaryState) {
    return of === state.of ? null : { of, hasFailed: false };
  }

  override state: BoundaryState = { of: this.props.of, hasFailed: false };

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
    <Boundary of={of} standard={standard}>
      {createElement(renderer, { ...data, standard })}
    </Boundary>
  );
}
