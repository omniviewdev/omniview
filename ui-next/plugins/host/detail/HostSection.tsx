import { ErrorBody, SectionCard } from '@omniviewdev/kit';
import { Suspense, useEffect, useRef, useState, type ReactNode } from 'react';
import { SectionPlace } from '../../../page/lateSections';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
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
  /** A section that answers at once and stands above what else comes late, which the page waits for (`page/lateSections`). */
  readonly awaited?: boolean | undefined;
  /** The section's lazy component. */
  readonly children: ReactNode;
};

function AfterDetailPaint({ children }: { readonly children: ReactNode }) {
  const [ready, setReady] = useState(false);
  useEffect(
    () =>
      afterFrames(() => {
        setReady(true);
      }),
    [],
  );
  return ready ? <Suspense fallback={null}>{children}</Suspense> : null;
}

export function HostSection({ id, title, identity, awaited, children }: HostSectionProps) {
  'use no memo';

  const place = useRef<HTMLDivElement>(null);
  return (
    <div ref={place} data-late="" data-awaited={awaited ? '' : undefined}>
      <PlacementBoundary
        placement={id}
        resetKey={identity}
        fallback={(retry) => (
          <SectionCard title={title} data-detail-section={id}>
            <ErrorBody title={`${title} failed to display.`} onRetry={retry} />
          </SectionCard>
        )}
      >
        <SectionPlace value={place}>
          <AfterDetailPaint key={identity}>{children}</AfterDetailPaint>
        </SectionPlace>
      </PlacementBoundary>
    </div>
  );
}
