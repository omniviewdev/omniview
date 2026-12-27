import { sharedClient } from './shared';
import { SourceGap, type SourceGapProps } from './SourceGap';

/** The gap over the window's signals service: the chunk that a page with a chart that needs a source loads. */
export default function WindowSourceGap(props: Omit<SourceGapProps, 'client'>) {
  return <SourceGap {...props} client={sharedClient} />;
}
