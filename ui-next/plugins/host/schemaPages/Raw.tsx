import { CodeEditor, type EditorSchema } from '@omniviewdev/kit';
import { useBinding, valueToJSON, type ResourceAddress, type Value } from '@omniviewdev/runtime/ui/v2';
import { useMemo } from 'react';
import { stringify } from 'yaml';

// The Raw tab of the host's page of one object: the whole body as YAML, to read. The schema of the type is read here and nowhere else on the page, for what the editor says of a field under the pointer.

export type RawProps = {
  readonly plugin: string;
  readonly connection: string;
  readonly address: ResourceAddress;
  readonly body: Value;
};

export function Raw({ plugin, connection, address, body }: RawProps) {
  const { data } = useBinding({ source: 'schema', plugin, connection, type: address.type });
  // A string of the record stays on its line: a fold would read as a break the value does not have.
  const text = useMemo(() => stringify(valueToJSON(body), { lineWidth: 0, aliasDuplicateObjects: false }), [body]);
  const uri = `file:///omniview-schema-object/${encodeURIComponent(JSON.stringify([plugin, connection, address]))}.yaml`;
  return (
    <CodeEditor uri={uri} language="yaml" value={text} readOnly accessibleLabel="Raw object" diagnostics={false}
      schema={data?.status === 'available' ? (data.document?.schema as EditorSchema | undefined) : undefined} />
  );
}
