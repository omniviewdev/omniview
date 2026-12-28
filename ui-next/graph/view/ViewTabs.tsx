import { Tabs, type TabsItem } from '@omniviewdev/kit';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { VIEWS } from '../words';

// The strip that chooses between the views of the page. Choosing one is a call on the model, which writes it into the route: a link opens on a view, and Back returns to the one before.

const TABS: readonly TabsItem[] = [
  { id: 'explore', label: VIEWS.explore },
  { id: 'history', label: VIEWS.history },
  { id: 'query', label: VIEWS.query },
];

/** `id` is the strip's base id, the one the panel that it switches has too: it is made for each page, since several tabs of the page may be mounted at once. */
export function ViewTabs({
  id,
  model,
  state,
}: {
  readonly id: string;
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
}) {
  return (
    <Tabs
      id={id}
      label={VIEWS.label}
      tabs={TABS}
      selected={state.request.view}
      onSelect={(chosen) => {
        if (chosen === 'explore' || chosen === 'history' || chosen === 'query') {
          model.setView(chosen);
        }
      }}
    />
  );
}
