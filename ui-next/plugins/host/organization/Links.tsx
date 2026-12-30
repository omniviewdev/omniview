import { Button, IconButton, SectionCard, Stack, Text, TextInput, tip } from '@omniviewdev/kit';
import { useRef } from 'react';
import type { SaidCard } from '../../../shell/organization/types';
import { linksIn, withLink, withoutLink, type CardDraft } from './cardDraft';
import { saidBy } from './cardWords';

/** The links of a connection or a folder, on its sheet. */
export function Links({
  card,
  draft,
  fixed,
  held,
  now,
  onDraft,
  linkId,
}: {
  readonly card: Pick<SaidCard, 'links'>;
  readonly draft: CardDraft;
  /** Nothing can be changed now: the sheet says why. */
  readonly fixed: boolean;
  /** The fields keep what they have: nothing can be changed, or a change is being saved. */
  readonly held: boolean;
  readonly now: Date;
  readonly onDraft: (draft: CardDraft) => void;
  readonly linkId: () => string;
}) {
  const links = linksIn(card, draft);
  const add = useRef<HTMLDivElement>(null);
  return (
    <SectionCard title="Links" level={3} pad>
      <Stack gap={8}>
        {links.map((link, index) => {
          const stored = card.links.find(({ id }) => id === link.id);
          return (
            <div
              key={link.id}
              role="group"
              aria-label={`Link ${String(index + 1)}`}
              {...(stored === undefined ? {} : tip(saidBy({ ...stored, set: true }, now)))}
            >
              <Stack direction="row" gap={8} align="center">
                <TextInput
                  label="Title"
                  placeholder="Title"
                  width="normal"
                  value={link.title}
                  readOnly={held}
                  autoFocus={stored === undefined}
                  onValueChange={(title) => {
                    onDraft(withLink(card, draft, { ...link, title }));
                  }}
                />
                <TextInput
                  label="Address"
                  placeholder="https://"
                  width="fill"
                  value={link.address}
                  readOnly={held}
                  onValueChange={(address) => {
                    onDraft(withLink(card, draft, { ...link, address }));
                  }}
                />
                {fixed ? null : (
                  <IconButton
                    icon="close"
                    label={`Remove link ${String(index + 1)}`}
                    onClick={() => {
                      onDraft(withoutLink(card, draft, link.id));
                      add.current?.querySelector('button')?.focus();
                    }}
                  />
                )}
              </Stack>
            </div>
          );
        })}
        {fixed ? (
          links.length === 0 ? (
            <Text tone="muted">None</Text>
          ) : null
        ) : (
          <div ref={add}>
            <Button
              size="compact"
              icon="plus"
              onClick={() => {
                onDraft(withLink(card, draft, { id: linkId(), title: '', address: '' }));
              }}
            >
              Add link
            </Button>
          </div>
        )}
      </Stack>
    </SectionCard>
  );
}
