import { EmptyBody, ErrorBody } from '@omniviewdev/kit';
import type { DetailTabContent } from '@omniviewdev/runtime/ui/pages/v1';
import type { ReactNode } from 'react';
import styles from './DetailPage.module.css';
import { graphAskOf, type GraphAsk } from './detailView';
import { PlacementBoundary } from './PlacementBoundary';

/** A tab of kind `graph`: the graph the host draws of the page's object, and the plugin's own content at its end, under it where the page is narrow. The page reads no data layer, so it is given the drawing; a page that is given none says so. */
export function GraphTab({
  content,
  name,
  draw,
}: {
  readonly content: Extract<DetailTabContent, { readonly kind: 'graph' }>;
  readonly name: string;
  readonly draw: ((asked: GraphAsk) => ReactNode) | undefined;
}) {
  const { beside } = content;
  const placed = beside !== undefined && beside !== null && typeof beside !== 'boolean';
  return (
    <div className={styles.graphTab} data-detail-part="graph">
      <div className={styles.graphPlaces} data-detail-beside={placed ? '' : undefined}>
        <div className={styles.graphMain}>
          {draw === undefined ? (
            <EmptyBody
              title="The graph can’t be drawn here"
              hint="This page names no resource whose relationships can be read."
            />
          ) : (
            draw(graphAskOf(content, name))
          )}
        </div>
        {placed ? (
          <div
            className={styles.graphBeside}
            role="region"
            aria-label="Beside the graph"
            tabIndex={0}
            data-ov-scroll-region=""
          >
            <PlacementBoundary
              placement="beside the graph"
              resetKey={beside}
              fallback={(retry) => (
                <ErrorBody title="This part failed to display." onRetry={retry} />
              )}
            >
              {beside}
            </PlacementBoundary>
          </div>
        ) : null}
      </div>
    </div>
  );
}
