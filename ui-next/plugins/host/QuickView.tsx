import { InspectorPanel } from '@omniviewdev/kit';
import { copyToClipboard } from '../../shell';
import { useMaybeNotices } from '../../shell/notices/context';
import type { QuickViewHeld } from './inspectors';

const COPIED = 'Copied to the clipboard.';
const COPY_FAILED = 'Couldn\'t copy. The clipboard isn\'t available here.';

/**
 * The quick view a custom page showed (LH4c), on the kit's `InspectorPanel`: the content of the shell's right region. The record is data the host admitted (`inspectRecord.ts`); the page's own callbacks are held to the quick view on screen, so a press that finds it replaced or dropped
 * calls nothing. A row's Copy control copies through the host's one clipboard function and says whether it did, in the window's polite live region, as the other copy controls do.
 */
export function QuickView({ view: { record, close, live } }: { readonly view: QuickViewHeld }) {
  const say = useMaybeNotices()?.announcer.polite.announce;
  const { primary } = record;
  return (
    <InspectorPanel
      title={record.title}
      icon={record.icon}
      meta={record.meta}
      status={record.status}
      rows={record.rows}
      notice={record.notice}
      primary={primary === undefined ? undefined : {
        label: primary.label,
        disabledReason: primary.disabledReason,
        busy: primary.busy,
        onSelect: () => {
          if (live()) {
            primary.onSelect();
          }
        },
      }}
      menu={record.menu}
      onClose={close}
      onCopy={(value) => {
        void copyToClipboard(value).then((copied) => {
          say?.(copied ? COPIED : COPY_FAILED);
        });
      }}
    />
  );
}
