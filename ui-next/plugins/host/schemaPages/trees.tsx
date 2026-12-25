import { ObjectTree, SectionCard, Text, type ObjectCopy } from '@omniviewdev/kit';
import type { TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { useMemo } from 'react';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from '../../../page/sectionClip';
import { SECTION_LIMITS } from '../../../page/sectionLimits';
import { copyToClipboard } from '../../../shell';
import { useMaybeNotices } from '../../../shell/notices/context';
import { coveredJSON, type Covered } from './conceal';
import { treeFields } from './overview';
import { nameWords } from './words';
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

/** A member of a field is said in words; what lies deeper may be a key of a value, and is said as it is written. */
const memberWords = (path: ReadonlyArray<string | number>): string | undefined => (path.length === 1 && typeof path[0] === 'string' ? nameWords(path[0]) : undefined);

/**
 * One tree for each top-level field of the body that no section of cells draws, as many as a view draws sections. The values at `covered` are drawn as a mask until the person reveals one. `said` is the words the identity section has said of
 * the object.
 */
export function ObjectSections({ body, covered, incarnation, presentation, said }: {
  readonly body: Value;
  readonly covered: Covered;
  readonly incarnation: string;
  readonly presentation: TypePresentation | undefined;
  readonly said: readonly string[];
}) {
  const say = useMaybeNotices()?.announcer.polite.announce;
  const { fields, hidden } = useMemo(() => {
    const all = treeFields(body, presentation, covered, said);
    // The kit reads a value once for its identity, so each is made here once for the record.
    const shown = all.slice(0, SECTION_LIMITS.sections).map((field) => ({
      ...field,
      value: coveredJSON(field.value, field.at.length === 0 ? covered : covered.filter(([name]) => name === field.name), field.at.length, incarnation),
    }));
    return { fields: shown, hidden: all.length - shown.length };
  }, [body, covered, incarnation, presentation, said]);
  // A tree knows its field alone: the path a person copies is that of the object.
  const copy = (at: readonly string[], { kind, text, hidden: kept }: ObjectCopy): void => {
    // A covered value is not written to the clipboard unsaid: it is copied from its own row once it is shown.
    if (kept === 'all') {
      say?.('This value is hidden. Reveal it to copy it.');
      return;
    }

    const under = at.map((name) => `/${name.replaceAll('~', '~0').replaceAll('/', '~1')}`).join('');
    void copyToClipboard(kind === 'path' ? `${under}${text}` : text).then((copied) => {
      const done = kept === 'some' ? 'Copied to the clipboard. Hidden values were left as dots.' : 'Copied to the clipboard.';
      say?.(copied ? done : 'Couldn\'t copy. The clipboard isn\'t available here.');
    });
  };

  return (
    <>
      {fields.map(({ name, value, at, aside }) => {
        const title = clipText(nameWords(name), CELL_LIMITS.word);
        const rows = openRows(value);
        const tall = !aside && rows > TALL_ROWS;
        return (
          <SectionCard key={name} title={title} data-detail-section={`field:${clipText(name, CELL_LIMITS.word)}`}>
            <div className={tall ? styles.tall : undefined}>
              <ObjectTree label={title} value={value} labelOf={memberWords} expandDepth={aside ? 0 : 1} onCopy={(copied) => {
                copy(at, copied);
              }} search={!aside && rows > SEARCH_ROWS} height={tall ? 'fill' : 'content'} />
            </div>
          </SectionCard>
        );
      })}
      {hidden === 0 ? null : <Text tone="muted" variant="caption">{`${String(hidden)} more fields not shown`}</Text>}
    </>
  );
}
