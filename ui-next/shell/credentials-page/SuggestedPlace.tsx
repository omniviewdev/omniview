import { SectionCard } from '@omniviewdev/kit';
import { SLOTS } from './core/words';

/** The place of the suggestions in a slot's detail while there is none to list: one line under their title. */
export function SuggestedPlace({ line }: { readonly line: string }) {
  return (
    <SectionCard title={SLOTS.suggested.title} level={3} pad data-cu-part="suggested">
      <p>{line}</p>
    </SectionCard>
  );
}
