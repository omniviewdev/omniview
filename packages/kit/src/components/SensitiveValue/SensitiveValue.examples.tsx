import {
  Button,
  DataTable,
  SensitiveValue,
  Stack,
  Text,
  type DataTableColumn,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import styles from './SensitiveValue.examples.module.css';

/** A moment that passes, as a real read takes one; it ends early, rejecting as an aborted call does, when the signal is aborted. */
const delay = async (ms: number, signal?: AbortSignal) => {
  await new Promise<void>((resolve, reject) => {
    const timer = setTimeout(resolve, ms);
    signal?.addEventListener('abort', () => {
      clearTimeout(timer);
      reject(new DOMException('The read was aborted.', 'AbortError'));
    });
  });
};

/** A read that takes a moment, as a real one does: the value is made when the person asks, and nowhere before. It honours the signal it is handed, which is aborted when the value is covered again, as the read of a call does. */
const later =
  (value: string, ms = 400) =>
  async (signal: AbortSignal) => {
    await delay(ms, signal);
    return value;
  };

type RowProps = { readonly name: string; readonly children: ReactNode };

const Row = ({ name, children }: RowProps) => (
  <div className={styles.row}>
    <Text variant="body">{name}</Text>
    {children}
  </div>
);

/** A stored value that the page does not hold: a fixed mask that does not tell how long the value is, and its size. Reveal asks for the value, once; Hide, or a new key, covers it again. Copy is offered only while the value is shown. */
export const Default = () => (
  <div className={styles.frame}>
    <SensitiveValue
      label="DB_PASSWORD"
      size={28}
      reveal={later('correct-horse-battery-staple')}
      resetKey="v1"
    />
  </div>
);

/** An identifier or a token: the code face, for the mask and for the value. */
export const Mono = () => (
  <div className={styles.frame}>
    <SensitiveValue
      label="API_TOKEN"
      size={14}
      code
      reveal={later('tok_0f3a9c71d2b6')}
      resetKey="v1"
    />
  </div>
);

/** Nothing to reveal it with: the mask and the size, and no button. */
export const MaskOnly = () => (
  <div className={styles.frame}>
    <SensitiveValue label="DB_PASSWORD" size={28} resetKey="v1" />
  </div>
);

/** No access: Reveal stays where it is, focusable, with a lock for its glyph and the reason as its tip, and does nothing. */
export const Unavailable = () => (
  <div className={styles.frame}>
    <SensitiveValue
      label="DB_PASSWORD"
      size={28}
      reveal={later('never asked')}
      unavailable="No access to this value"
      resetKey="v1"
    />
  </div>
);

/** A read that fails says so and never why: the glyph and its tip, and Reveal is there to try again. */
export const Failing = () => (
  <div className={styles.frame}>
    <SensitiveValue
      label="DB_PASSWORD"
      size={28}
      reveal={async (signal) => {
        await delay(300, signal);
        throw new Error('refused');
      }}
      resetKey="v1"
    />
  </div>
);

const DOCUMENT = [
  '-----BEGIN CERTIFICATE-----',
  'MIIBszCCAVmgAwIBAgIUFmV0ZXN0IGNlcnRpZmljYXRlIDEwMjQwMA0GCSqGSIb3',
  'DQEBCwUAMBExDzANBgNVBAMMBnRlc3QxMB4XDTI2MDEwMTAwMDAwMFoXDTM2MDEw',
  'MTAwMDAwMFowETEPMA0GA1UEAwwGdGVzdDEwXDANBgkqhkiG9w0BAQEFAANLADBI',
  'AkEAu8x3m1pYvQ0Zk9n7Jc6tqWb0m1u2fVxqB2Z4oK9d7c5Yt3nHk8sLw2Jr6VfM',
  'jQ1XJgYxk0c2m4pT7aVr9u5nB3dEw1sKzQIDAQABo1MwUTAdBgNVHQ4EFgQUk9c2',
  '-----END CERTIFICATE-----',
].join('\n');

/** A value of many lines is held whole in a field that has a bound, and scrolls past it; it is read as one value, and what Copy writes is all of it. */
export const Document = () => (
  <div className={styles.frame}>
    <SensitiveValue
      label="TLS_CERTIFICATE"
      size={DOCUMENT.length}
      code
      reveal={later(DOCUMENT)}
      resetKey="v1"
    />
  </div>
);

/** A value that is given as base64 and is not text is not shown: the part says its size, and Copy writes the base64 text it was given. */
export const Binary = () => (
  <div className={styles.frame}>
    <SensitiveValue
      label="KEY_BLOB"
      size={6}
      encoding="base64"
      reveal={later(btoa(String.fromCharCode(0xff, 0x00, 0xfe, 0x80, 0x07, 0x1b)))}
      resetKey="v1"
    />
  </div>
);

/** A value that is given as base64 and is text is shown as the text. */
export const Encoded = () => (
  <div className={styles.frame}>
    <SensitiveValue
      label="DB_PASSWORD"
      size={28}
      encoding="base64"
      reveal={later(btoa('correct-horse-battery-staple'))}
      resetKey="v1"
    />
  </div>
);

/** A new key covers a value that is shown, in the render that carries the key: a value is only ever shown for the version it was read for. */
export const NewVersion = () => {
  const [version, setVersion] = useState(1);
  return (
    <Stack gap={8} align="start">
      <SensitiveValue
        label="DB_PASSWORD"
        size={28}
        reveal={later(`password-of-version-${String(version)}`)}
        resetKey={`v${String(version)}`}
      />
      <Button
        size="compact"
        onClick={() => {
          setVersion((current) => current + 1);
        }}
      >
        New version
      </Button>
    </Stack>
  );
};

/** Values in a column of rows, each after the name it belongs to: the masks of the rows start at one place, and the sizes are the only thing that differs. */
export const InRows = () => (
  <div className={styles.frame}>
    <Row name="DB_USER">
      <SensitiveValue label="DB_USER" size={12} reveal={later('shop_service')} resetKey="v1" />
    </Row>
    <Row name="DB_PASSWORD">
      <SensitiveValue
        label="DB_PASSWORD"
        size={28}
        reveal={later('correct-horse-battery-staple')}
        resetKey="v1"
      />
    </Row>
    <Row name="TLS_KEY">
      <SensitiveValue
        label="TLS_KEY"
        size={1536}
        reveal={later('-----BEGIN KEY-----\n…\n-----END KEY-----')}
        resetKey="v1"
      />
    </Row>
    <Row name="OLD_TOKEN">
      <SensitiveValue
        label="OLD_TOKEN"
        size={40}
        unavailable="No access to this value"
        resetKey="v1"
      />
    </Row>
  </div>
);

type Entry = { readonly key: string; readonly name: string };

const ENTRIES: readonly Entry[] = Array.from({ length: 30 }, (_, index) => ({
  key: `entry-${String(index)}`,
  name: `SECRET_${String(index).padStart(2, '0')}`,
}));
const getEntryKey = (entry: Entry) => entry.key;
/** Some of the values are one long line, some are of several: a table shows either as one line, cut at the end of its column. */
const valueOf = (entry: Entry) =>
  Number(entry.key.slice(6)) % 2 === 0
    ? `${entry.name}-${'0123456789abcdef'.repeat(12)}`
    : `${entry.name}\n-----BEGIN KEY-----\n${'MIIBszCCAVmgAwIBAgIU'.repeat(4)}\n-----END KEY-----`;

// A column list keeps its identity: it is built once, outside the component.
const entryColumns: ReadonlyArray<DataTableColumn<Entry>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    text: (entry) => entry.name,
    cell: (entry) => entry.name,
  },
  {
    id: 'value',
    header: 'Value',
    fit: 'flex',
    text: () => '••••••••  32 B',
    cell: (entry) => (
      <SensitiveValue
        label={entry.name}
        size={32}
        code
        reveal={later(valueOf(entry), 50)}
        resetKey={entry.key}
      />
    ),
  },
];

/** Values in the rows of a table of thirty rows that scrolls: a covered value and a shown one are as high as the row (24 px), so that the rows stay where the table puts them, and a shown value is one line cut at the end of its column, whatever it holds (Copy has all of it). */
export const InTable = () => (
  <div className={styles.table}>
    <DataTable
      label="Secrets"
      rows={ENTRIES}
      getRowKey={getEntryKey}
      columns={entryColumns}
      maxHeight={240}
    />
  </div>
);
