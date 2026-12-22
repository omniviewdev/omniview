import { Notice, Sheet, Text } from '@omniviewdev/kit';
import { nest, type TreeNode } from '../model';
import type { PreviewState } from '../useReport';
import type { PreviewFile } from '../types';
import { Highlight } from './Highlight';
import styles from './Report.module.css';

function Tree({ nodes }: { readonly nodes: readonly TreeNode[] }) {
  return (
    <ul className={styles.tree}>
      {nodes.map((node, index) => (
        <li key={index}>
          <Highlight text={node.row.label} />
          {node.row.detail === '' ? null : <span className={styles.treeDetail}>{node.row.detail}</span>}
          {node.children.length > 0 ? <Tree nodes={node.children} /> : null}
        </li>
      ))}
    </ul>
  );
}

function Counted({ file }: { readonly file: PreviewFile }) {
  const shown = file.kind === 'table' ? file.rows.length : file.tree.length;
  return file.truncated ? <Text variant="caption" tone="muted">{`Showing the first ${shown} of ${file.total} records. The whole file is in the bundle.`}</Text> : null;
}

function FileBody({ file }: { readonly file: PreviewFile }) {
  if (file.kind === 'table') {
    return (
      <div className={styles.tableWrap}>
        <table className={styles.table}>
          <thead>
            <tr>
              {file.columns.map((column) => (
                <th key={column} scope="col">
                  {column}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {file.rows.map((row, index) => (
              <tr key={index}>
                {row.map((value, column) => (
                  <td key={column}>
                    <Highlight text={value} />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  }

  if (file.kind === 'tree') {
    return <Tree nodes={nest(file.tree)} />;
  }

  return (
    <pre className={styles.text} role="region" aria-label={`${file.name} contents`} tabIndex={0} data-ov-scroll-region="">
      <Highlight text={file.text} />
    </pre>
  );
}

/** What an item holds, as it will be sent: logs and events as a table, traces as a tree, the rest as JSON. The replacements are highlighted. */
export function PreviewSheet({ state, onClose }: { readonly state: PreviewState; readonly onClose: () => void }) {
  const { preview, error } = state;
  return (
    <Sheet title={state.title} meta="Exactly what the bundle holds. Replaced text is highlighted." size="wide" onClose={onClose}>
      {error === undefined ? null : <Notice tone="error" live="alert">{error}</Notice>}
      {preview === undefined && error === undefined ? <Text tone="muted">Loading…</Text> : null}
      {preview?.files.length === 0 ? <Text tone="muted">{preview.note === '' ? 'This item holds nothing.' : preview.note}</Text> : null}
      {preview?.files.map((file) => (
        <section key={file.name} className={styles.previewFile} aria-label={file.name}>
          <Text variant="caption" tone="muted">{file.name}</Text>
          <FileBody file={file} />
          <Counted file={file} />
        </section>
      ))}
    </Sheet>
  );
}
