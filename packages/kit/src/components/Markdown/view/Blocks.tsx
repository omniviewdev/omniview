import { memo, useSyncExternalStore, type ReactNode } from 'react';
import { codeOf, isTooMuch, type Block, type Group, type Region } from '../engine/document';
import type { BlockKind } from '../engine/blocks';
import { weave, type DocumentNode } from '../engine/html';
import { walk } from '../engine/parse';
import { isTangled } from '../engine/tangle';
import styles from '../Markdown.module.css';
import { Written } from './Code';
import { drawAll, drawCode, drawTable, NO_IDS, NoteItem, type Ids } from './nodes';
import { useSettings, type Settings } from './settings';
import { useReady } from './useReady';

/** Names the parts of a block that keep something: its headings, and what a person can open. */
function idsOf(nodes: readonly DocumentNode[], slugs: readonly string[], place: number): Ids {
  const ids = new Map<DocumentNode, string>();
  let headings = 0;
  for (const node of walk(nodes)) {
    if (node.type === 'heading' || (node.type === 'element' && /^h[1-6]$/.test(node.tag))) {
      ids.set(node, slugs[headings] ?? '');
      headings += 1;
    } else if (node.type === 'element' && node.tag === 'details') {
      ids.set(node, `${place} ${ids.size}`);
    }
  }

  return ids;
}

function drawBlock(block: Block, settings: Settings, stamp = ''): ReactNode {
  if (block.plain) {
    return <Written text={block.head + block.text} />;
  }

  if (block.kind === 'fence' || block.kind === 'indented') {
    const { language, meta, value, closed } = codeOf(block);
    return drawCode({ language, meta, text: value, complete: closed }, settings);
  }

  const nodes = settings.document.nodesOf(block);
  const [first] = nodes;
  if (block.kind === 'table' && first?.type === 'table') {
    const table = drawTable(first, block.split, { settings, stamp });
    return nodes.length === 1 ? (
      table
    ) : (
      <>
        {table}
        {drawAll(nodes.slice(1), { settings, stamp, ids: NO_IDS })}
      </>
    );
  }

  return drawAll(nodes, {
    settings,
    stamp,
    ids:
      block.slugs.length > 0 || block.text.includes('<')
        ? idsOf(nodes, block.slugs, block.id)
        : NO_IDS,
    part: block.kind === 'list' ? block : undefined,
  });
}

function StandingBlock({ block }: { readonly block: Block }): ReactNode {
  'use no memo'; // As `StampedBlock`.
  const settings = useSettings();
  useReady(settings.document, block);
  return drawBlock(block, settings);
}

/** A block that names links or notes is drawn again when one of them is defined or changes, wherever that is written. */
function LinkedBlock({ block }: { readonly block: Block }) {
  const settings = useSettings();
  const { document } = settings;
  const stamp = () => document.stampOf(block);
  return (
    <StampedBlock block={block} stamp={useSyncExternalStore(document.subscribe, stamp, stamp)} />
  );
}

function StampedBlock({
  block,
  stamp,
}: {
  readonly block: Block;
  readonly stamp: string;
}): ReactNode {
  'use no memo'; // The document answers by what is defined now, which the stamp stands for and the compiler cannot see.
  const settings = useSettings();
  useReady(settings.document, block);
  return drawBlock(block, settings, stamp);
}

const CODE: ReadonlySet<BlockKind> = new Set(['fence', 'indented', 'rule']);

/** A block that turns the direction more often than a browser can follow. */
const Tangled = ({ children }: { readonly children: ReactNode }) => (
  <div className={styles.tangled} data-ov-tangled="">
    {children}
  </div>
);

const BlockView = memo(function BlockView({ block }: { readonly block: Block }) {
  const drawn =
    block.names.length === 0 ? <StandingBlock block={block} /> : <LinkedBlock block={block} />;
  // Code and what is drawn as it is written see to it themselves.
  return !block.plain && !CODE.has(block.kind) && isTangled(block.head + block.text) ? (
    <Tangled>{drawn}</Tangled>
  ) : (
    drawn
  );
});

/** Blocks between HTML tags: the tags are drawn around them, and each block as it is anywhere else. */
function RegionView({ region }: { readonly region: Region }): ReactNode {
  const settings = useSettings();
  const { members } = region;
  const nodes = weave(
    members.map((member, index): DocumentNode =>
      member.kind === 'html' ? { type: 'html', value: member.text } : { type: 'slot', index },
    ),
    false,
  );
  const slugs = members.flatMap((member) => (member.kind === 'html' ? member.slugs : []));
  const written = members.map((member) => (member.kind === 'html' ? member.text : '')).join('\n');
  if (isTooMuch(written, nodes)) {
    return members.map((member) => <BlockView key={member.id} block={member} />);
  }

  const drawn = drawAll(nodes, {
    settings,
    ids: idsOf(nodes, slugs, region.id),
    slot: (index) => {
      const member = members[index];
      return member === undefined ? null : <BlockView key={`block ${member.id}`} block={member} />;
    },
  });
  return isTangled(written) ? <Tangled>{drawn}</Tangled> : drawn;
}

/** Blocks that are mounted together. Its place is on the element, which is how the window measures it. */
export const GroupView = memo(function GroupView({
  group: { items, notes },
  index,
  measure,
}: {
  readonly group: Group;
  readonly index: number;
  readonly measure: ((element: Element | null) => void) | undefined;
}) {
  const { document, prefix } = useSettings();
  document.prepare(items);
  const isFirst = notes?.[0]?.number === 1;
  return (
    <div ref={measure} className={styles.group} data-index={index}>
      {items.map((item) =>
        item.kind === 'region' ? (
          <RegionView key={item.id} region={item} />
        ) : (
          <BlockView key={item.id} block={item} />
        ),
      )}
      {notes === undefined ? null : (
        <section aria-label="Footnotes" className={styles.notes}>
          {isFirst ? <h2 id={`${prefix}notes`}>Footnotes</h2> : null}
          <ol start={notes[0]?.number}>
            {notes.map((note) => (
              <NoteItem key={note.identifier} note={note} />
            ))}
          </ol>
        </section>
      )}
    </div>
  );
});
