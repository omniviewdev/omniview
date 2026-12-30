// Draws the nodes of a block. These are functions and not components: a component for every word would cost more than the word.
import type { Blockquote, Image, ImageReference, List, ListItem, Table, TableRow } from 'mdast';
import { Fragment, memo, useState, useSyncExternalStore, type ReactNode } from 'react';
import { Icon, type IconName } from '../../Icon';
import type { Columns } from '../engine/columns';
import { notePlace, type Block, type Note, type NotePlace } from '../engine/document';
import type { DocumentNode, HtmlElement, HtmlTag } from '../engine/html';
import { identifierOf, textOf } from '../engine/parse';
import { isClosed } from '../engine/parser';
import { isTurning } from '../engine/text';
import styles from '../Markdown.module.css';
import type { MarkdownAlertKind, MarkdownCode, MarkdownHeading } from '../types';
import { custom } from './Custom';
import { useReady } from './useReady';
import { CodeBlock, Written } from './Code';
import { DocumentLink, InnerLink } from './Links';
import { useSettings, type Settings } from './settings';
import { CellWords, longIn, labelOf, nameOf } from './words';

/** The ids that were given to nodes of the block beforehand, in reading order. */
export type Ids = ReadonlyMap<DocumentNode, string>;
export type Drawing = {
  readonly settings: Settings;
  readonly ids: Ids;
  /** What the names in the block stand for, as in `stampOf`. */
  readonly stamp?: string | undefined;
  /** A link in a link is its words. */
  readonly inLink?: boolean;
  /** In the cell of a table no word is broken but a very long one. */
  readonly inCell?: boolean;
  /** Draws the Markdown block that stands between two HTML tags. */
  readonly slot?: ((index: number) => ReactNode) | undefined;
  /** The list that the block begins with, when it is a part of a longer one. */
  readonly part?: Pick<Block, 'ordinal' | 'follows' | 'loose'> | undefined;
};

const ALERTS: Readonly<Record<MarkdownAlertKind, readonly [title: string, icon: IconName]>> = {
  note: ['Note', 'info'],
  tip: ['Tip', 'lightbulb'],
  important: ['Important', 'message-square'],
  warning: ['Warning', 'triangle-alert'],
  caution: ['Caution', 'octagon-x'],
};

export const NO_IDS: Ids = new Map();

export function drawAll(nodes: readonly DocumentNode[], drawing: Drawing): ReactNode[] {
  return nodes.map((node, at): ReactNode => draw(node, drawing, at));
}

function draw(node: DocumentNode, drawing: Drawing, key: number): ReactNode {
  const { settings } = drawing;
  switch (node.type) {
    case 'text': {
      return drawing.inCell === true ? <CellWords key={key} text={node.value} /> : node.value;
    }

    case 'inlineCode': {
      return (
        <code key={key}>
          {drawing.inCell === true ? <CellWords text={node.value} /> : node.value}
        </code>
      );
    }

    case 'emphasis': {
      return <em key={key}>{drawAll(node.children, drawing)}</em>;
    }

    case 'strong': {
      return <strong key={key}>{drawAll(node.children, drawing)}</strong>;
    }

    case 'delete': {
      return <del key={key}>{drawAll(node.children, drawing)}</del>;
    }

    case 'break': {
      return <br key={key} />;
    }

    case 'link': {
      return drawLink(node.children, node.url, drawing, key);
    }

    case 'linkReference': {
      const url = settings.document.linkOf(identifierOf(node.identifier)) ?? '';
      return drawLink(node.children, url, drawing, key);
    }

    case 'image':
    case 'imageReference': {
      return <Picture key={key} src={sourceOf(node, settings)} alt={node.alt ?? ''} />;
    }

    case 'footnoteReference': {
      const place = settings.document.numberOf(node);
      return place === undefined ? (
        `[^${node.label ?? node.identifier}]`
      ) : (
        <Reference key={key} place={place} />
      );
    }

    case 'paragraph': {
      const content = drawAll(node.children, drawing);
      return (
        <Fragment key={key}>
          {custom(settings.renderers?.paragraph, { content }, node, <p>{content}</p>)}
        </Fragment>
      );
    }

    case 'heading': {
      return drawHeading(node.depth, node, drawing, key);
    }

    case 'blockquote': {
      return drawQuote(node, drawing, key);
    }

    case 'code': {
      const { lang, meta, value: text } = node;
      const complete = isClosed(node);
      return (
        <Fragment key={key}>
          {drawCode({ language: lang ?? '', meta: meta ?? '', text, complete }, settings)}
        </Fragment>
      );
    }

    case 'list': {
      return drawList(node, drawing, key);
    }

    case 'table': {
      return <Fragment key={key}>{drawTable(node, undefined, drawing)}</Fragment>;
    }

    case 'thematicBreak': {
      return <hr key={key} />;
    }

    case 'element': {
      return drawElement(node, drawing, key);
    }

    case 'written': {
      return <Written key={key} text={node.value} />;
    }

    case 'slot': {
      return drawing.slot?.(node.index);
    }

    // What a definition holds is drawn where it is used, and the parts of a list or a table with it.
    case 'footnoteDefinition': {
      return settings.document.isListed(node) ? null : (
        <div key={key}>{drawAll(node.children, drawing)}</div>
      );
    }

    case 'definition':
    case 'html':
    case 'listItem':
    case 'tableCell':
    case 'tableRow':
    case 'yaml': {
      return null;
    }
  }
}

function hasWords(nodes: readonly DocumentNode[], settings: Settings): boolean {
  const isWord = (text: string | null | undefined) => /\S/.test(text ?? '');
  return nodes.some((node) => {
    if (node.type === 'text' || node.type === 'inlineCode') {
      return isWord(node.value);
    }

    if (node.type === 'image' || node.type === 'imageReference') {
      return (
        isWord(node.alt) ||
        settings.addresses.picture(sourceOf(node, settings), node.alt ?? '') !== ''
      );
    }

    if (node.type === 'element' && node.tag === 'img') {
      const { alt = '', src = '' } = node.attributes;
      return isWord(alt) || settings.addresses.picture(src, alt) !== '';
    }

    return 'children' in node && hasWords(node.children, settings);
  });
}

/** The address of a picture as the author wrote it, here or in a definition. */
const sourceOf = (node: Image | ImageReference, { document }: Settings) =>
  node.type === 'image' ? node.url : (document.linkOf(identifierOf(node.identifier)) ?? '');

const holdsNote = (nodes: readonly DocumentNode[]): boolean =>
  nodes.some(
    (node) => node.type === 'footnoteReference' || ('children' in node && holdsNote(node.children)),
  );

/** The nodes without the references to notes in them, and those references: a link cannot stand in a link. */
function withoutNotes(
  nodes: readonly DocumentNode[],
  notes: DocumentNode[],
): readonly DocumentNode[] {
  return nodes.flatMap((node): DocumentNode[] => {
    if (node.type === 'footnoteReference') {
      notes.push(node);
      return [];
    }

    if (!('children' in node)) {
      return [node];
    }

    const copy = { ...node };
    copy.children = withoutNotes(node.children, notes) as typeof copy.children;
    return [copy];
  });
}

function drawLink(
  children: readonly DocumentNode[],
  href: string,
  drawing: Drawing,
  key: number,
): ReactNode {
  if (drawing.inLink === true) {
    return <Fragment key={key}>{drawAll(children, drawing)}</Fragment>;
  }

  const { settings } = drawing;
  const notes: DocumentNode[] = [];
  const words = holdsNote(children) ? withoutNotes(children, notes) : children;
  const address = href.startsWith('#') ? '' : settings.addresses.link(href);
  const isNamed = hasWords(words, settings);
  const [first] = words;
  // What the author wrote before an address does not turn it round.
  const isAddress =
    !isNamed || (words.length === 1 && first?.type === 'text' && first.value === href);
  return (
    <Fragment key={key}>
      <DocumentLink href={href} isAddress={isAddress}>
        {isNamed ? drawAll(words, { ...drawing, inLink: true }) : address === '' ? null : address}
      </DocumentLink>
      {drawAll(notes, drawing)}
    </Fragment>
  );
}

function Picture({
  src,
  alt,
  width,
  height,
}: {
  readonly src: string;
  readonly alt: string;
  readonly width?: number | undefined;
  readonly height?: number | undefined;
}): ReactNode {
  const address = useSettings().addresses.picture(src, alt);
  return address === '' ? (
    labelOf(alt)
  ) : (
    <img
      src={address}
      alt={labelOf(alt)}
      width={width}
      height={height}
      loading="lazy"
      decoding="async"
      referrerPolicy="no-referrer"
    />
  );
}

const noteKey = (number: number) => `note-${number}`;
const referenceKey = (number: number, occurrence: number) =>
  occurrence > 1 ? `ref-${number}-${occurrence}` : `ref-${number}`;

function Reference({ place: { number, occurrence } }: { readonly place: NotePlace }) {
  const { prefix, follow } = useSettings();
  return (
    <sup>
      <InnerLink
        id={prefix + referenceKey(number, occurrence)}
        describedBy={`${prefix}notes`}
        onFollow={() => {
          follow({ key: noteKey(number), block: notePlace(number) });
        }}
      >
        {number}
      </InnerLink>
    </sup>
  );
}

function drawHeading(
  level: MarkdownHeading['level'],
  node: Extract<DocumentNode, { type: 'heading' }> | HtmlElement,
  drawing: Drawing,
  key: number,
): ReactNode {
  const { settings } = drawing;
  const Tag = `h${level}` as const;
  const id = drawing.ids.get(node) ?? '';
  const content = drawAll(node.children, drawing);
  const align = node.type === 'element' ? node.attributes.align : undefined;
  const elementId = id === '' ? undefined : `${settings.prefix}h-${id}`;
  return (
    <Fragment key={key}>
      {custom(
        settings.renderers?.heading,
        { id, elementId, level, text: textOf(node.children).trim(), content },
        node,
        <Tag id={elementId} data-ov-align={align}>
          {content}
        </Tag>,
      )}
    </Fragment>
  );
}

/** The kind of an alert and what follows its mark, which stands alone on the first line of a quote. */
function alertOf({
  children,
}: Blockquote):
  | { readonly kind: MarkdownAlertKind; readonly children: DocumentNode[] }
  | undefined {
  const [first, ...rest] = children;
  const text = first?.type === 'paragraph' ? first.children[0] : undefined;
  if (first?.type !== 'paragraph' || text?.type !== 'text') {
    return undefined;
  }

  const mark = /^\[!(note|tip|important|warning|caution)\][ \t]*(?:\n|$)/i.exec(text.value);
  if (
    mark === null ||
    (mark[0].length === text.value.length && first.children[1]?.type === 'text')
  ) {
    return undefined;
  }

  const value = text.value.slice(mark[0].length);
  const words = [...(value === '' ? [] : [{ ...text, value }]), ...first.children.slice(1)];
  if (words[0]?.type === 'break') {
    words.shift();
  }

  return {
    kind: mark[1]!.toLowerCase() as MarkdownAlertKind,
    children: words.length === 0 ? rest : [{ ...first, children: words }, ...rest],
  };
}

function drawQuote(node: Blockquote, drawing: Drawing, key: number): ReactNode {
  const { renderers } = drawing.settings;
  const alert = alertOf(node);
  if (alert === undefined) {
    const content = drawAll(node.children, drawing);
    return (
      <Fragment key={key}>
        {custom(renderers?.quote, { content }, node, <blockquote>{content}</blockquote>)}
      </Fragment>
    );
  }

  const { kind } = alert;
  const [title, icon] = ALERTS[kind];
  const content = drawAll(alert.children, drawing);
  return (
    <Fragment key={key}>
      {custom(
        renderers?.alert,
        { kind, content },
        node,
        <div className={styles.alert} data-ov-alert={kind} role="note" aria-label={title}>
          <p className={styles.alertTitle}>
            <Icon name={icon} size={16} />
            {title}
          </p>
          {content}
        </div>,
      )}
    </Fragment>
  );
}

export function drawCode(code: MarkdownCode, { renderers, fences }: Settings): ReactNode {
  const name = code.language.toLowerCase();
  const fence = fences !== undefined && Object.hasOwn(fences, name) ? fences[name] : undefined;
  return custom(
    fence ?? renderers?.code,
    code,
    `${String(code.complete)}\n${code.text}`,
    <CodeBlock code={code} />,
  );
}

/** The words a task is named by: those of its first paragraph, with the address of a link that has none. */
function taskText(nodes: readonly DocumentNode[], settings: Settings): string {
  let text = '';
  for (const node of nodes) {
    if (node.type === 'text' || node.type === 'inlineCode') {
      text += node.value;
    } else if (node.type === 'image' || node.type === 'imageReference') {
      text += node.alt ?? '';
    } else if (node.type === 'break') {
      text += ' ';
    } else if (node.type === 'element' && node.tag === 'img') {
      text += node.attributes.alt ?? '';
    } else if ('children' in node) {
      const href =
        node.type === 'link'
          ? node.url
          : node.type === 'linkReference'
            ? settings.document.linkOf(identifierOf(node.identifier))
            : undefined;
      text +=
        href === undefined || href.startsWith('#') || hasWords(node.children, settings)
          ? taskText(node.children, settings)
          : settings.addresses.link(href);
    }
  }

  return text;
}

function drawItem(item: ListItem, loose: boolean, drawing: Drawing, key: number): ReactNode {
  const [first] = item.children;
  const checkbox =
    item.checked === undefined || item.checked === null ? null : (
      <input
        type="checkbox"
        checked={item.checked}
        disabled
        aria-label={labelOf(
          (first?.type === 'paragraph' ? taskText(first.children, drawing.settings) : '')
            .replaceAll(/\s+/g, ' ')
            .trim() || 'Task',
        )}
      />
    );
  const content = item.children.map((child, at) => {
    const mark = at === 0 && checkbox !== null ? <>{checkbox} </> : null;
    if (child.type !== 'paragraph' || (loose && mark === null)) {
      return (
        <Fragment key={at}>
          {mark}
          {draw(child, drawing, at)}
        </Fragment>
      );
    }

    return loose ? (
      <p key={at}>
        {mark}
        {drawAll(child.children, drawing)}
      </p>
    ) : (
      <Fragment key={at}>
        {mark}
        {drawAll(child.children, drawing)}
      </Fragment>
    );
  });
  return (
    <li key={key} data-ov-task={checkbox === null ? undefined : ''}>
      {content.length === 0 ? checkbox : content}
    </li>
  );
}

function drawList(node: List, drawing: Drawing, key: number): ReactNode {
  // Only the first list of a block goes on from another block.
  const part = key === 0 ? drawing.part : undefined;
  const loose =
    part?.loose === true ||
    node.spread === true ||
    node.children.some(({ spread }) => spread === true);
  const start = part?.ordinal ?? node.start ?? undefined;
  const inner = drawing.part === undefined ? drawing : { ...drawing, part: undefined };
  const content = node.children.map((item, at): ReactNode => drawItem(item, loose, inner, at));
  const ordered = node.ordered === true;
  const follows = part?.follows === true ? (loose ? 'loose' : 'tight') : undefined;
  return (
    <Fragment key={key}>
      {custom(
        drawing.settings.renderers?.list,
        { ordered, content },
        node,
        ordered ? (
          <ol start={start} data-ov-follows={follows}>
            {content}
          </ol>
        ) : (
          <ul data-ov-follows={follows}>{content}</ul>
        ),
      )}
    </Fragment>
  );
}

const Row = memo(function Row({
  row,
  align,
  heading,
}: {
  /** What the names in the table stand for now. It is no part of the row, which stays the same when they change. */
  readonly stamp: string;
  readonly row: TableRow;
  readonly align: Table['align'];
  readonly heading: boolean;
}) {
  'use no memo'; // As `StampedBlock`.
  const settings = useSettings();
  const Cell = heading ? 'th' : 'td';
  const drawing: Drawing = { settings, ids: NO_IDS, inCell: true };
  // A row that names more cells than the heading keeps them. For those it does not name one is enough, however many they are.
  const missing = (align?.length ?? 0) - row.children.length;
  return (
    <tr>
      {row.children.map((cell, at) => (
        <Cell
          key={at}
          data-ov-align={align?.[at] ?? undefined}
          data-ov-long={longIn(cell.children)}
        >
          {drawAll(cell.children, drawing)}
        </Cell>
      ))}
      {missing > 0 ? <Cell colSpan={missing} /> : null}
    </tr>
  );
});

function Scroller({ children }: { readonly children: ReactNode }) {
  return (
    <div
      className={styles.tableScroll}
      tabIndex={0}
      role="group"
      aria-label="Table"
      data-ov-scroll-region=""
    >
      {children}
    </div>
  );
}

const cellsOf = ({ children }: TableRow) => children.map((cell) => textOf(cell.children));

/** A part of a longer table: its columns meet those of the other parts, also when a row that is added to one of them needs more room. */
function PartOfTable({
  columns,
  children,
}: {
  readonly columns: Columns;
  readonly children: ReactNode;
}) {
  const { document } = useSettings();
  const widths = useSyncExternalStore(document.subscribe, columns.widths, columns.widths);
  const { widest } = columns;
  return (
    <table
      data-ov-split=""
      style={{
        '--_columns': widths.length,
        '--_characters': widths.reduce((sum, width) => sum + width, 0),
      }}
    >
      <colgroup>
        {widths.map((width, at) => (
          <col
            key={at}
            style={{ '--_characters': at === widest ? undefined : width }}
            data-ov-rest={at === widest ? '' : undefined}
          />
        ))}
      </colgroup>
      {children}
    </table>
  );
}

/** `columns`: the table is a part of a longer one. */
export function drawTable(
  node: Table,
  columns: Columns | undefined,
  { settings, stamp = '' }: Pick<Drawing, 'settings' | 'stamp'>,
): ReactNode {
  const { align, children } = node;
  const [head, ...rows] = children;
  if (head === undefined) {
    return null;
  }

  const content = (
    <>
      <thead>
        <Row row={head} align={align} heading stamp={stamp} />
      </thead>
      {rows.length === 0 ? null : (
        <tbody>
          {rows.map((row, at) => (
            <Row key={at} row={row} align={align} heading={false} stamp={stamp} />
          ))}
        </tbody>
      )}
    </>
  );
  const standard = (
    <Scroller>
      {columns === undefined ? (
        <table>{content}</table>
      ) : (
        <PartOfTable columns={columns}>{content}</PartOfTable>
      )}
    </Scroller>
  );
  const { renderers } = settings;
  return renderers?.table === undefined
    ? standard
    : custom(renderers.table, { head: cellsOf(head), rows: rows.map(cellsOf) }, node, standard);
}

function Details({
  id,
  name,
  open,
  children,
}: {
  readonly id: string;
  readonly name: string | undefined;
  readonly open: boolean;
  readonly children: ReactNode;
}) {
  const { opened } = useSettings();
  const [shown, show] = useState(() => opened.get(id) ?? open);
  return (
    <details
      id={name}
      open={shown}
      onToggle={(event) => {
        // The event of a `<details>` in this one does not come here, but React's does.
        if (event.target === event.currentTarget) {
          opened.set(id, event.currentTarget.open);
          show(event.currentTarget.open);
        }
      }}
    >
      {children}
    </details>
  );
}

function drawElement(node: HtmlElement, drawing: Drawing, key: number): ReactNode {
  const { tag, attributes } = node;
  const { align } = attributes;
  const name = nameOf(attributes.name);
  const id = name === undefined ? undefined : `${drawing.settings.prefix}n-${name}`;
  if (tag === 'a') {
    const link =
      attributes.href === undefined
        ? drawAll(node.children, drawing)
        : drawLink(node.children, attributes.href, drawing, 0);
    return id === undefined ? (
      <Fragment key={key}>{link}</Fragment>
    ) : (
      <span key={key} id={id}>
        {link}
      </span>
    );
  }

  if (tag === 'img') {
    const { src = '', alt = '', width, height } = attributes;
    return <Picture key={key} src={src} alt={alt} width={width} height={height} />;
  }

  if (tag === 'br' || tag === 'hr') {
    const Tag = tag;
    return <Tag key={key} />;
  }

  if (isHeading(tag)) {
    const heading = drawHeading(Number(tag[1]) as MarkdownHeading['level'], node, drawing, key);
    return id === undefined ? (
      heading
    ) : (
      <div key={key} id={id}>
        {heading}
      </div>
    );
  }

  const isCell = tag === 'td' || tag === 'th';
  const content = drawAll(
    node.children,
    isCell || tag === 'pre' ? { ...drawing, inCell: isCell } : drawing,
  );
  if (tag === 'details') {
    const opened = drawing.ids.get(node) ?? '';
    return (
      <Details key={key} id={opened} name={id} open={attributes.open === true}>
        {content}
      </Details>
    );
  }

  if (tag === 'table') {
    return (
      <Scroller key={key}>
        <table id={id}>{content}</table>
      </Scroller>
    );
  }

  if (tag === 'pre') {
    return (
      <div key={key} className={styles.codeBlock}>
        <pre id={id} tabIndex={0} role="group" aria-label="Code" data-ov-scroll-region="">
          {content}
        </pre>
      </div>
    );
  }

  if (tag === 'ol') {
    return (
      <ol key={key} id={id} start={attributes.start}>
        {content}
      </ol>
    );
  }

  if (isCell) {
    const Cell = tag;
    const { colSpan, rowSpan } = attributes;
    return (
      <Cell
        key={key}
        id={id}
        colSpan={colSpan}
        rowSpan={rowSpan}
        data-ov-align={align}
        data-ov-long={longIn(node.children)}
      >
        {content}
      </Cell>
    );
  }

  const Tag = tag === 'center' ? 'div' : tag;
  return (
    <Tag key={key} id={id} data-ov-align={tag === 'center' ? tag : align}>
      {content}
    </Tag>
  );
}

const isHeading = (tag: HtmlTag): tag is `h${MarkdownHeading['level']}` => /^h[1-6]$/.test(tag);

/** The ways back from a note to where it is named. More of them find nobody who follows them. */
const MOST_BACK = 20;

/** The notes of the document, each with a way back to every place that refers to it. */
export const NoteItem = memo(function NoteItem({
  note: { identifier, number, references, block, stamp },
}: {
  readonly note: Note;
}) {
  'use no memo'; // As `StampedBlock`.
  const settings = useSettings();
  const { document, prefix, follow } = settings;
  useReady(document, block);
  const content = document.contentOf({ identifier, block });
  const back = Array.from({ length: Math.min(references, MOST_BACK) }, (_, at) => (
    <Fragment key={at}>
      {' '}
      <InnerLink
        label={`Back to reference ${number}${at === 0 ? '' : `-${at + 1}`}`}
        onFollow={() => {
          follow(document.referencePlace(identifier, at + 1, referenceKey(number, at + 1)));
        }}
      >
        ↩{at === 0 ? null : <sup>{at + 1}</sup>}
      </InnerLink>
    </Fragment>
  ));
  if (references > MOST_BACK) {
    back.push(<Fragment key="more">{` and ${references - MOST_BACK} more`}</Fragment>);
  }

  const drawing: Drawing = { settings, ids: NO_IDS, stamp };
  const last = content.at(-1);
  return (
    <li
      id={prefix + noteKey(number)}
      tabIndex={-1}
      data-ov-turning={isTurning(block.text) ? '' : undefined}
    >
      {drawAll(last?.type === 'paragraph' ? content.slice(0, -1) : content, drawing)}
      {last?.type === 'paragraph' ? (
        <p>
          {drawAll(last.children, drawing)}
          {back}
        </p>
      ) : (
        back
      )}
    </li>
  );
});
