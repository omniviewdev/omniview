import type { ReactNode, Ref } from 'react';
import type { PreviewLayout } from '../scripts/exampleSources';
import './stage.css';

/** The surface an example is shown on, in the frames of the page and in Storybook. How the example sits on it is its layout. */
export function Stage({ layout, stageRef, children }: { layout: PreviewLayout; stageRef?: Ref<HTMLDivElement>; children: ReactNode }) {
  return (
    <main className="canvas-content" data-layout={layout}>
      <div className="canvas-stage" ref={stageRef}>{children}</div>
    </main>
  );
}
