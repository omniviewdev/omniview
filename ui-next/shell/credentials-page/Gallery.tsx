import {
  BrandMark,
  ChoiceCards,
  EmptyState,
  SearchField,
  isIconName,
  type ChoiceCardGroup,
  type ChoiceCardOption,
} from '@omniviewdev/kit';
import { brandOf } from './core/brands';
import { groupsOf, type Card } from './core/gallery';
import { GALLERY } from './core/words';
import { NO_MARK, useMarks } from './marks';

// The first step of a new credential: what to keep, chosen before anything is asked. The kit's `ChoiceCards` in the SDK's categories, with a search that every word of must be found in a card. A kind of the catalog is drawn by its brand's mark where it has one (`brandOf`), else
// by its category's glyph on a tint; a type or an issuer that a plugin declares is drawn by the glyph it declares where the kit has it, else by the mark of the plugin. A card that cannot be chosen says why in place of its line.

type GalleryProps = {
  readonly cards: readonly Card[];
  readonly query: string;
  readonly onQuery: (query: string) => void;
  /** The value of the chosen card, or empty. */
  readonly value: string;
  readonly onValue: (value: string) => void;
  /** A card is gone on with: Enter on it, or a double click. */
  readonly onGo: (value: string) => void;
};

export function Gallery({ cards, query, onQuery, value, onValue, onGo }: GalleryProps) {
  const marks = useMarks();
  const optionOf = (card: Card): ChoiceCardOption => {
    const own = {
      value: card.value,
      title: card.title,
      description: card.description,
      disabledReason: card.unavailable,
    };
    if (card.kind !== undefined) {
      return {
        ...own,
        lead: (
          <BrandMark
            brand={brandOf(card.kind.id)}
            icon={card.tile.icon}
            tone={card.tile.tone}
            size={24}
          />
        ),
      };
    }

    // A type or an issuer of a plugin that is one brand's product (its manifest's icon names the brand) is drawn by the brand's mark, ahead of the glyph the type or the issuer declares.
    const mark = marks.get(card.owner) ?? NO_MARK;
    if (mark.brand !== undefined) {
      return {
        ...own,
        visual: {
          icon: isIconName(card.declaredIcon) ? card.declaredIcon : mark.icon,
          tone: card.tile.tone,
          brand: mark.brand,
        },
      };
    }

    return {
      ...own,
      visual: isIconName(card.declaredIcon)
        ? { icon: card.declaredIcon, tone: card.tile.tone }
        : { icon: mark.icon, tone: mark.tone, image: mark.image },
    };
  };

  const groups: ChoiceCardGroup[] = groupsOf(cards, query).map((group) => ({
    id: group.id,
    title: group.title,
    meta: `${group.cards.length}`,
    visual: group.tile,
    options: group.cards.map(optionOf),
  }));

  return (
    <>
      <SearchField label={GALLERY.search} value={query} onValueChange={onQuery} />
      {groups.length === 0 ? (
        <EmptyState icon="search" title={GALLERY.none.title} hint={GALLERY.none.hint} />
      ) : (
        <ChoiceCards
          label={GALLERY.label}
          groups={groups}
          value={value}
          onValueChange={onValue}
          onActivate={onGo}
        />
      )}
    </>
  );
}
