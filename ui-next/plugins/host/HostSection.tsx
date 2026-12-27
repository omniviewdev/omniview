import { ErrorBody, SectionCard } from '@omniviewdev/kit';
import { createRef, Suspense, useEffect, useState, type ReactNode } from 'react';
import { heightKey, heights, SectionPlace } from '../../page/lateSections';
import { PlacementBoundary } from '../../page/PlacementBoundary';
import { afterFrames } from './afterFrames';

// What a detail page is given to draw a section of the host's own with: the section in a boundary of its own, so that what it does while it draws is its failure and no other part of the page's, and read after the page's
// first paint, so that the entry of the window does not carry it and its reads are no part of the page's first commit. A resolved lazy import mounts at once on later visits, which the wait for the paint holds back too.
//
// The slots are not memoized by the compiler: the page that gives them their props makes their elements again only when those change, and what the compiler would add is carried by the entry of the window.

type HostSectionProps = {
  /** The name a host section is told apart by, as a plugin's section is by its `id`. */
  readonly id: string;
  readonly title: string;
  /** What the section is for: another is another section, which reads once when it is drawn and carries no failure over. */
  readonly identity: string;
  /**
   * Given by a section that takes long and that nearly every object has, which keeps its place; without it the section is waited for. Its height is remembered by `kind` (the section and the type of what the page shows) and by the `layout` it is drawn in,
   * beside the object (`identity`).
   */
  readonly keeps?: { readonly kind: string; readonly layout: string } | undefined;
  /** The section's lazy component. */
  readonly children: ReactNode;
};

function AfterDetailPaint({ children }: { readonly children: ReactNode }) {
  const [ready, setReady] = useState(false);
  useEffect(() => afterFrames(() => {
    setReady(true);
  }), []);
  return ready ? <Suspense fallback={null}>{children}</Suspense> : null;
}

export function HostSection({ id, title, identity, keeps, children }: HostSectionProps) {
  'use no memo';

  // As the page is made: what the window knows then holds until the page is left.
  const [own] = useState(() => {
    const last = keeps && (heights.get(heightKey(keeps.kind, keeps.layout, identity)) ?? heights.get(heightKey(keeps.kind, keeps.layout)));
    return { ref: createRef<HTMLDivElement>(), expected: keeps !== undefined && last !== 0, awaited: !keeps || last === undefined, last };
  });
  return (
    <div
      ref={own.ref}
      data-late=""
      data-kind={keeps?.kind}
      data-identity={keeps && identity}
      data-layout={keeps?.layout}
      data-awaited={own.awaited ? '' : undefined}
      data-guess={own.expected && own.awaited ? '' : undefined}
      data-held={own.expected ? '' : undefined}
      style={{ '--_held': own.last ? `${String(own.last)}px` : undefined }}
    >
      {own.expected ? <SectionCard title={title} data-placeholder="" /> : null}
      <SectionPlace value={own}>
        <PlacementBoundary
          placement={id}
          resetKey={identity}
          fallback={(retry) => (
            <SectionCard title={title} data-detail-section={id}>
              <ErrorBody title={`${title} failed to display.`} onRetry={retry} />
            </SectionCard>
          )}
        >
          <AfterDetailPaint key={identity}>{children}</AfterDetailPaint>
        </PlacementBoundary>
      </SectionPlace>
    </div>
  );
}
