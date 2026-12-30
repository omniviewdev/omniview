import { Badge, CodeEditor } from '@omniviewdev/kit';
import { useId, useMemo } from 'react';
import { STATEMENT } from '../words';
import styles from './Page.module.css';

const PREVIEW = 400_000;

/** The envelope as the host sent it, never the table's resolved references. Only the preview is cut, not Copy JSON. */
export default function Raw({ envelope }: { readonly envelope: unknown }) {
  const id = useId();
  const preview = useMemo(() => {
    const json = JSON.stringify(envelope, null, 2);
    if (json.length <= PREVIEW) {
      return { text: json, cut: false };
    }

    const last = json.charCodeAt(PREVIEW - 1);
    const end = last >= 0xd800 && last <= 0xdbff ? PREVIEW - 1 : PREVIEW;
    return { text: json.slice(0, end), cut: true };
  }, [envelope]);

  return (
    <>
      {preview.cut ? (
        <div className={styles.answerMarks}>
          <Badge icon="triangle-alert" tone="warning" label={STATEMENT.previewCut} />
        </div>
      ) : null}
      <CodeEditor
        uri={`raw-${id.replaceAll(/[^A-Za-z0-9_-]/gu, '')}.json`}
        language="json"
        accessibleLabel={STATEMENT.raw}
        readOnly
        diagnostics={false}
        value={preview.text}
      />
    </>
  );
}
