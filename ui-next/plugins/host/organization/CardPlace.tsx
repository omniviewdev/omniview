import { lazy, Suspense, useCallback, useEffect, useState, useSyncExternalStore } from 'react';
import type { Cards } from '../../../shell/organization/contracts';
import type { CardSheetProps } from './CardSheet';
import type { OrganizationStore } from '../../../shell/organization/contracts';

// Where the window draws the card that is open. The sheet is loaded with the first one: most windows edit none.

type SheetProps = CardSheetProps & { readonly onLost: () => void };

function Lost({ onLost }: Pick<SheetProps, 'onLost'>) {
  useEffect(() => {
    onLost();
  }, [onLost]);
  return null;
}

const sheet = () =>
  lazy<(props: SheetProps) => React.ReactNode>(async () =>
    import('./CardSheet').then(
      ({ CardSheet }) => ({
        default: ({ onLost: _, ...props }: SheetProps) => <CardSheet {...props} />,
      }),
      () => ({ default: Lost }),
    ),
  );

/** One that cannot be loaded is said, and the next press loads it anew. */
export function CardPlace({
  cards,
  organization,
  onUnloaded,
}: {
  readonly cards: Cards;
  readonly organization: OrganizationStore;
  readonly onUnloaded: () => void;
}) {
  const target = useSyncExternalStore(cards.subscribe, cards.getSnapshot);
  const { home } = useSyncExternalStore(organization.subscribe, organization.getSnapshot);
  const [Card, setCard] = useState(sheet);
  const serial = target?.serial ?? 0;
  const close = useCallback(() => {
    cards.close(serial);
  }, [cards, serial]);
  const lost = useCallback(() => {
    close();
    setCard(sheet);
    onUnloaded();
  }, [close, onUnloaded]);
  return target === undefined ? null : (
    <Suspense fallback={null}>
      <Card
        key={target.serial}
        target={target}
        organization={organization}
        folders={home?.folders
          .filter(({ rows }) =>
            rows.some(
              (row) =>
                home.rows[row]?.plugin === target.plugin && home.rows[row].key === target.key,
            ),
          )
          .map(({ name }) => name)}
        onSaved={cards.saved}
        onUnsaved={cards.unsaved}
        onClose={close}
        onLost={lost}
      />
    </Suspense>
  );
}
