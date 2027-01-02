import { FieldChanges } from '@omniviewdev/kit';

/** An edit: what each line was, struck, and what it will be. */
export const Edit = () => (
  <div data-example-wide="">
    <FieldChanges
      label="What changes"
      rows={[
        { label: 'TTL', before: '300', after: '60' },
        {
          label: 'Values',
          before: ['192.0.2.1', '192.0.2.2'],
          after: ['192.0.2.1', '192.0.2.3', '192.0.2.4'],
          mono: true,
        },
        { label: 'Health check', before: '', after: 'web-primary' },
      ]}
    />
  </div>
);

/** A thing that is made: what it says, alone. A long value wraps anywhere. */
export const Made = () => (
  <div data-example-wide="">
    <FieldChanges
      label="What is made"
      rows={[
        { label: 'Name', after: 'mail.example.net', mono: true },
        {
          label: 'Value',
          after: `"v=DKIM1; k=rsa; p=${'MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQ'.repeat(4)}"`,
          mono: true,
        },
      ]}
    />
  </div>
);

/** A thing that is removed. */
export const Removed = () => (
  <div data-example-wide="">
    <FieldChanges
      label="What is removed"
      rows={[
        { label: 'Name', before: 'old.example.net' },
        { label: 'Type', before: 'CNAME' },
      ]}
    />
  </div>
);
