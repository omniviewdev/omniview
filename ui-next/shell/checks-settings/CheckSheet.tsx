import {
  Field,
  FormActions,
  Markdown,
  Notice,
  SchemaForm,
  Select,
  Stack,
  Text,
  type SchemaFormObject,
} from '@omniviewdev/kit';
import { ConnectionSheet, type ConnectionKey } from '../organization/environment';
import type { Schema } from '@omniviewdev/runtime/ui/v2';
import { useMemo, useState } from 'react';
import type { Check } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import { schemaFields } from '../core/actions/schemaModel';
import { chosenParams, describedParams, draftParams, paramsSchema } from './params';
import { useHeldDraft } from '../useHeldDraft';

const SEVERITIES = ['info', 'warning', 'error', 'fatal'];
const NO_ERRORS: Readonly<Record<string, string>> = {};

/** One check of a connection, with the severity and the values a person may set for it. */
export function CheckSheet({
  of,
  check,
  running,
  refused,
  onSave,
  onClose,
  openLink,
}: {
  /** The connection whose check it is. */
  readonly of: ConnectionKey | undefined;
  readonly check: Check;
  readonly running: boolean;
  readonly refused: string | undefined;
  /** `severity` is empty for the one the check declares. */
  readonly onSave: (
    params: Readonly<Record<string, unknown>>,
    severity: string,
  ) => Promise<boolean>;
  readonly onClose: () => void;
  readonly openLink: (url: string) => void;
}) {
  const schema = useMemo(
    () =>
      check.paramsSchema === undefined ? undefined : paramsSchema(check.paramsSchema as Schema),
    [check.paramsSchema],
  );
  const fields = useMemo(
    () =>
      schema === undefined
        ? []
        : schemaFields(describedParams(schema, check.defaults ?? {}), false),
    [schema, check.defaults],
  );
  // A page of a browser is told no value, and a change replaces what was set: it can change nothing of such a check here.
  const hidden = schema !== undefined && check.params === undefined;
  const [draft, setDraft] = useState<SchemaFormObject>(() =>
    schema === undefined ? {} : draftParams(schema, check.params ?? {}),
  );
  const [severity, setSeverity] = useState(check.severity);
  const [errors, setErrors] = useState(NO_ERRORS);
  const [opened] = useState(() => JSON.stringify(draft));
  useHeldDraft(
    severity === check.severity && JSON.stringify(draft) === opened ? undefined : check.title,
  );

  const save = async (): Promise<void> => {
    const chosen =
      schema === undefined ? { params: {} } : chosenParams(schema, draft, check.defaults ?? {});
    if ('errors' in chosen) {
      setErrors(chosen.errors);
      return;
    }

    setErrors(NO_ERRORS);
    if (await onSave(chosen.params, severity === check.declaredSeverity ? '' : severity)) {
      onClose();
    }
  };

  return (
    <ConnectionSheet
      of={of}
      title={check.title}
      meta={check.id}
      onClose={onClose}
      footer={
        <FormActions
          cancel={{ label: 'Cancel', onSelect: onClose }}
          primary={{
            label: 'Save changes',
            busy: running,
            disabledReason: hidden ? 'The values of this check are not shown here.' : undefined,
            onSelect: () => {
              void save();
            },
          }}
        />
      }
    >
      <Stack gap={12}>
        {refused === undefined ? null : (
          <Notice tone="error" live="alert">
            {refused}
          </Notice>
        )}
        {check.description === undefined || check.description === '' ? null : (
          <Text as="p">{check.description}</Text>
        )}
        {hidden ? (
          <Text as="p">
            The values of this check are not shown to a browser page, so it cannot be changed here.
          </Text>
        ) : (
          <>
            <Field label="Severity">
              <Select
                value={severity}
                options={SEVERITIES.map((value) => ({
                  value,
                  label: value === check.declaredSeverity ? `${value} (the check’s own)` : value,
                }))}
                onValueChange={setSeverity}
              />
            </Field>
            {schema === undefined ? null : (
              <SchemaForm
                label="Values"
                unsetLabel="Default"
                fields={fields}
                value={draft}
                errors={errors}
                onValueChange={setDraft}
                onSubmit={() => {
                  void save();
                }}
              />
            )}
          </>
        )}
        {check.docs === undefined || check.docs === '' ? null : (
          <Markdown source={check.docs} label="Check documentation" onOpenLink={openLink} />
        )}
      </Stack>
    </ConnectionSheet>
  );
}
