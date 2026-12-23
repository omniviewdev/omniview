import { ObjectTree, SectionCard, Text, type ObjectCopy } from '@omniviewdev/kit';
import { valueToJSON, type TypePresentation, type Value } from '@omniviewdev/runtime/ui/v2';
import { useMemo } from 'react';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from '../../../page/sectionClip';
import { SECTION_LIMITS } from '../../../page/sectionLimits';
import { copyToClipboard } from '../../../shell';
import { useMaybeNotices } from '../../../shell/notices/context';
import { pointerOf } from '../pointer';
import { treeFields } from './overview';
import styles from './trees.module.css';

/** A tree that opens with more rows than this has a height of its own and draws the rows in view. */
const TALL_ROWS = 30;
/** A tree that opens with fewer rows than this is read at a glance and has no search. */
const SEARCH_ROWS = 8;

const members = (value: unknown): readonly unknown[] => (typeof value === 'object' && value !== null ? Object.values(value) : []);

/** The rows a tree of a value opens with, counted until it is tall: the members of the value, and the members of each of those. */
function openRows(value: unknown): number {
  let rows = 0;
  for (const member of members(value)) {
    rows += 1 + members(member).length;
    if (rows > TALL_ROWS) {
      break;
    }
  }

  return rows;
}

/** One tree for each top-level field of the body that no section of cells draws, as many as a view draws sections. */
export function ObjectSections({ body, presentation }: { readonly body: Value; readonly presentation: TypePresentation | undefined }) {
  const say = useMaybeNotices()?.announcer.polite.announce;
  const { fields, hidden } = useMemo(() => {
    const all = treeFields(body, presentation);
    // The kit reads a value once for its identity, so each is made here once for the record.
    const shown = all.slice(0, SECTION_LIMITS.sections).map(([name, value]) => ({ name, value: valueToJSON(value) }));
    return { fields: shown, hidden: all.length - shown.length };
  }, [body, presentation]);
  // A tree knows its field alone: the path a person copies is that of the object.
  const copy = (field: string, { kind, text }: ObjectCopy): void => {
    void copyToClipboard(kind === 'path' ? `${pointerOf([field])}${text}` : text).then((copied) => {
      say?.(copied ? 'Copied to the clipboard.' : 'Couldn\'t copy. The clipboard isn\'t available here.');
    });
  };

  return (
    <>
      {fields.map(({ name, value }) => {
        const title = clipText(name, CELL_LIMITS.word);
        const rows = openRows(value);
        const tall = rows > TALL_ROWS;
        return (
          <SectionCard key={name} title={title} data-detail-section={`field:${title}`}>
            <div className={tall ? styles.tall : undefined}>
              <ObjectTree label={title} value={value} onCopy={(copied) => {
                copy(name, copied);
              }} search={rows > SEARCH_ROWS} height={tall ? 'fill' : 'content'} />
            </div>
          </SectionCard>
        );
      })}
      {hidden === 0 ? null : <Text tone="muted" variant="caption">{`${String(hidden)} more fields not shown`}</Text>}
    </>
  );
}
