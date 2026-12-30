import { EmptyState } from '@omniviewdev/kit';

/** What a window with no plugin says, with a tab and without: the way to the first one. */
export function AddPlugin({ onBrowse }: { readonly onBrowse: () => void }) {
  return (
    <EmptyState
      icon="puzzle"
      title="Add a plugin"
      action={{ label: 'Browse plugins', onSelect: onBrowse }}
    />
  );
}
