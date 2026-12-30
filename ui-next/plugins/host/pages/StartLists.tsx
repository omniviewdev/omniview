import {
  Icon,
  ListRows,
  SearchField,
  SectionCard,
  SectionGrid,
  Stack,
  Text,
  type ListRow,
} from '@omniviewdev/kit';
import { useEffect, useRef, useState } from 'react';
import type { ModifierEvent } from '../../../shell/core/tabs';
import { countText } from '../../../shell/core/count';
import { SubjectGlyph } from '../../../shell/SubjectGlyph';
import styles from './StartLists.module.css';
import type { StartPlace } from './startPlace';

/** The field and the two lists of an empty tab, and what Enter in the field does: the first row, else the search of the window. */
export function useStartLists(start: StartPlace | undefined, focus = false) {
  const [query, setQuery] = useState('');
  const field = useRef<HTMLDivElement>(null);
  // The keys that were held on the press: a row says that it was pressed, and nothing of how.
  const pressed = useRef<ModifierEvent>(undefined);
  useEffect(() => {
    if (focus) {
      field.current?.querySelector('input')?.focus({ preventScroll: true });
    }
  }, [focus]);
  if (start === undefined) {
    return { field: null, lists: null };
  }

  const text = query.trim();
  const has = (words: string) => words.toLowerCase().includes(text.toLowerCase());
  const pages: ListRow[] = start.pages
    .filter((page) => has(page.label))
    .map((page) => ({
      id: `${page.pane ?? ''}/${page.id}`,
      title: page.label,
      icon: <SubjectGlyph icon={page.icon} subject={page.subject} />,
      meta: countText(page.count)?.text,
      onActivate: () => {
        start.onPage(page, pressed.current);
      },
    }));
  const seen: ListRow[] = start.seen
    .filter((object) => has(object.name) || has(object.kind))
    .map((object) => ({
      id: object.key,
      title: object.name,
      icon: <SubjectGlyph icon={object.icon ?? 'box'} subject={object.subject} />,
      meta: object.kind,
      onActivate: () => {
        start.onSeen(object.route, pressed.current);
      },
    }));
  const search = () => {
    start.onSearch(text);
  };

  const first = pages[0] ?? seen[0];
  const none = (words: string) => (
    <Text variant="caption" tone="muted">
      {words}
    </Text>
  );
  return {
    field: (
      <div ref={field} className={styles.field}>
        <SearchField
          label={`Go to a page or object of ${start.name}`}
          value={query}
          onValueChange={setQuery}
          onSubmit={() => {
            pressed.current = undefined;
            if (text !== '') {
              (first?.onActivate ?? search)();
            }
          }}
        />
      </div>
    ),
    lists: (
      <div
        onClickCapture={(event) => {
          pressed.current = event;
        }}
      >
        <Stack gap={12}>
          <SectionGrid
            sections={[
              {
                id: 'pages',
                content: (
                  <SectionCard title={`Pages of ${start.name}`} pad={pages.length === 0}>
                    {pages.length === 0 ? (
                      none(text === '' ? 'No pages' : 'No page by that name')
                    ) : (
                      <ListRows label={`Pages of ${start.name}`} rows={pages} />
                    )}
                  </SectionCard>
                ),
              },
              {
                id: 'seen',
                content: (
                  <SectionCard title="Seen here lately" pad={seen.length === 0}>
                    {seen.length === 0 ? (
                      none(text === '' ? 'Nothing so far' : 'No object by that name')
                    ) : (
                      <ListRows label="Seen here lately" rows={seen} />
                    )}
                  </SectionCard>
                ),
              },
            ]}
          />
          {text === '' ? null : (
            <ListRows
              label="Search"
              rows={[
                {
                  id: 'search',
                  title: `Search ${start.name} for “${text}”`,
                  icon: <Icon name="search" />,
                  onActivate: search,
                },
              ]}
            />
          )}
        </Stack>
      </div>
    ),
  };
}
