import { CodeEditor, type EditorSchema } from '@omniviewdev/kit';
import type { ResourceAddress, Value } from '@omniviewdev/runtime/ui/v2';
import { useMemo } from 'react';
import { yamlTextOf } from './editDraft';
import { useVouchedSchema } from './schema';

// The Raw tab of the host's page of one object: the whole body as YAML, to read. The schema of the type is read for what the editor says of a field under the pointer.

export type RawProps = {
  readonly plugin: string;
  readonly connection: string;
  readonly address: ResourceAddress;
  readonly body: Value;
};

export function Raw({ plugin, connection, address, body }: RawProps) {
  const help = useVouchedSchema(plugin, connection, address.type).document as
    | EditorSchema
    | undefined;
  const text = useMemo(() => yamlTextOf(body), [body]);
  const uri = `file:///omniview-schema-object/${encodeURIComponent(JSON.stringify([plugin, connection, address]))}.yaml`;
  return (
    <CodeEditor
      uri={uri}
      language="yaml"
      value={text}
      readOnly
      accessibleLabel="Raw object"
      diagnostics={false}
      schema={help}
    />
  );
}
