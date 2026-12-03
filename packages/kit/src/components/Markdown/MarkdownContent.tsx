import { createContext, useContext, useId, useState, type MouseEvent, type ReactNode } from 'react';
import ReactMarkdown, { type Components, type ExtraProps } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { Button } from '../Button';
import { tip } from '../TooltipHost';
import type { MarkdownProps } from './Markdown';
import styles from './Markdown.module.css';
import { disambiguateFootnotes, prepareMarkdownHtml } from './markdownPlugins';

type LinkContextValue = {
  readonly prefix: string;
  readonly onOpenLink: MarkdownProps['onOpenLink'];
};

const LinkContext = createContext<LinkContextValue>({ prefix: '', onOpenLink: undefined });

const remarkPlugins = [remarkGfm, disambiguateFootnotes];
const rehypePlugins = [prepareMarkdownHtml];

function webURL(value: string, key: string): string {
  if (key !== 'href') {
    return '';
  }

  if (value.startsWith('#')) {
    return value;
  }

  if (!/^https?:\/\//i.test(value)) {
    return '';
  }

  try {
    const url = new URL(value);
    return url.username || url.password ? '' : url.href;
  } catch {
    return '';
  }
}

type DocumentLinkProps = ExtraProps & {
  readonly children?: ReactNode;
  readonly href?: string | undefined;
  readonly id?: string | undefined;
  readonly title?: string | undefined;
  readonly 'aria-describedby'?: string | undefined;
  readonly 'aria-label'?: string | undefined;
};

function hasLinkText(child: NonNullable<ExtraProps['node']>['children'][number]): boolean {
  if (child.type === 'text') {
    return /\S/.test(child.value);
  }

  if (child.type === 'element') {
    return child.tagName === 'img'
      ? typeof child.properties.alt === 'string' && /\S/.test(child.properties.alt)
      : child.children.some(hasLinkText);
  }

  return false;
}

function DocumentLink({ href, children, node, id, title, 'aria-describedby': describedBy, 'aria-label': label }: DocumentLinkProps) {
  const { prefix, onOpenLink } = useContext(LinkContext);
  if (!href) {
    return <>{children}</>;
  }

  if (href.startsWith('#')) {
    if (node?.properties.dataFootnoteRef === undefined && node?.properties.dataFootnoteBackref === undefined) {
      return <>{children}</>;
    }

    const follow = (event: MouseEvent<HTMLButtonElement>) => {
      const target = event.currentTarget.ownerDocument.getElementById(href.slice(1));
      target?.focus({ preventScroll: true });
      target?.scrollIntoView({ block: 'nearest' });
    };

    return (
      <button
        id={id}
        type="button"
        role="link"
        tabIndex={0}
        className={styles.inlineLink}
        aria-describedby={describedBy === 'footnote-label' ? `${prefix}label` : describedBy}
        aria-label={label}
        onClick={follow}
      >{children}</button>
    );
  }

  const text = node?.children.some(hasLinkText) ? children : href;
  const titleTip = tip(title)['data-ov-tip'];
  if (onOpenLink === undefined) {
    return <a href={href} tabIndex={0} data-ov-tip={titleTip} target="_blank" rel="noopener noreferrer">{text}</a>;
  }

  // A native destination would let the browser's link context menu bypass the host's opener.
  const open = (event: MouseEvent<HTMLButtonElement>) => {
    if (event.defaultPrevented || event.button !== (event.type === 'auxclick' ? 1 : 0)) {
      return;
    }

    event.preventDefault();
    onOpenLink(href);
  };

  return <button type="button" role="link" tabIndex={0} className={styles.inlineLink} data-ov-tip={titleTip} onClick={open} onAuxClick={open}>{text}</button>;
}

function DocumentHeading({ id, children }: { readonly id?: string | undefined; readonly children?: ReactNode }) {
  const { prefix } = useContext(LinkContext);
  return <h2 id={id === 'footnote-label' ? `${prefix}label` : id}>{children}</h2>;
}

function CopyCode({ text }: { readonly text: string }) {
  const [state, setState] = useState<'idle' | 'copying' | 'copied' | 'failed'>('idle');
  const copy = async () => {
    if (state === 'copying') {
      return;
    }

    setState('copying');
    try {
      // The Markdown converter appends one newline, including when the source has extra blank lines.
      await navigator.clipboard.writeText(text.slice(0, -1));
      setState('copied');
    } catch {
      setState('failed');
    }
  };

  return (
    <div className={styles.codeBar}>
      <Button variant="ghost" size="compact" icon="copy" busy={state === 'copying'} onClick={copy}>Copy code</Button>
      <span role="status">{state === 'copied' ? 'Code copied' : state === 'failed' ? 'Could not copy code. Select the code to copy it manually.' : null}</span>
    </div>
  );
}

function CodeBlock({ children, node }: ExtraProps & { readonly children?: ReactNode }) {
  const code = node?.children[0];
  const text = code?.type === 'element' ? code.children[0] : undefined;
  return (
    <div className={styles.codeBlock}>
      {text?.type === 'text' ? <CopyCode key={text.value} text={text.value} /> : null}
      <pre tabIndex={0}>{children}</pre>
    </div>
  );
}

const components: Components = {
  a: DocumentLink,
  h2: DocumentHeading,
  img: ({ alt }) => alt ?? null,
  input: ({ checked, 'aria-label': label }) => <input type="checkbox" checked={checked} disabled aria-label={label} />,
  li: ({ children, id }) => <li id={id} tabIndex={id === undefined ? undefined : -1}>{children}</li>,
  pre: CodeBlock,
  table: ({ children }) => (
    <div className={styles.tableScroll} tabIndex={0}>
      <table>{children}</table>
    </div>
  ),
};

export default function MarkdownContent({ source, onOpenLink }: Pick<MarkdownProps, 'source' | 'onOpenLink'>) {
  const prefix = `ov-md-${useId()}-`;
  return (
    <LinkContext.Provider value={{ prefix, onOpenLink }}>
      <ReactMarkdown
        skipHtml
        urlTransform={webURL}
        remarkPlugins={remarkPlugins}
        remarkRehypeOptions={{ clobberPrefix: prefix }}
        rehypePlugins={rehypePlugins}
        components={components}
      >
        {source}
      </ReactMarkdown>
    </LinkContext.Provider>
  );
}
