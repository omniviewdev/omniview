import { Button, ChoiceCards, FormActions, Notice, Sheet, Stack, Text } from '@omniviewdev/kit';
import { useId, useState } from 'react';
import { CHOICES, type ConsentChoice } from './consentHost';
import type { ConsentReason, Sends } from './consentRules';

// The first-run consent sheet (plan 01 §2.2): the plan's words, its choices of equal weight, only what this build can send, and no choice made for the person beyond the level they have now.

export const CONSENT_TITLE = 'Help make Omniview faster';

type Option = {
  readonly value: ConsentChoice;
  readonly title: string;
  readonly description?: string;
};

/** The choices, as the plan words them, of what this build can send. Each is one level; none is the default, the one that is chosen is the level in effect. */
function optionsOf({ telemetry, reports }: Sends): readonly Option[] {
  const shared = (rest: string) => (reports ? `Share crash reports${rest}` : undefined);
  return [
    { value: 'local', title: 'Keep it on this computer' },
    ...(reports ? [{ value: 'crash', title: 'Share crash reports' } as const] : []),
    ...(telemetry
      ? [
          { value: 'error', title: shared(' and errors') ?? 'Share errors' } as const,
          {
            value: 'all',
            title: shared(', errors and performance data') ?? 'Share errors and performance data',
            description: 'Helps us find what is slow on machines like yours.',
          } as const,
        ]
      : []),
  ];
}

export type ConsentSheetProps = {
  readonly reason: ConsentReason;
  /** What this build can send: there is no card for the rest. */
  readonly sends: Sends;
  /** The level in effect: the card that starts chosen when it is one of the four. */
  readonly level: string;
  /** What changed since the person answered, for a sheet that comes back because the catalogue changed. */
  readonly changed: string;
  /** Saving is in flight, or failed. */
  readonly busy: boolean;
  readonly failed: boolean;
  readonly onSave: (level: ConsentChoice) => void;
  readonly onNotNow: () => void;
  readonly onCatalog: () => void;
};

const isChoice = (level: string): level is ConsentChoice =>
  (CHOICES as readonly string[]).includes(level);

export function ConsentSheet({
  reason,
  sends,
  level,
  changed,
  busy,
  failed,
  onSave,
  onNotNow,
  onCatalog,
}: ConsentSheetProps) {
  const options = optionsOf(sends);
  const [chosen, setChosen] = useState<string>(
    options.some((option) => option.value === level) ? level : '',
  );
  const aboutId = useId();
  const saveReason = chosen === '' ? 'Choose what Omniview shares.' : undefined;
  return (
    <Sheet
      title={CONSENT_TITLE}
      size="narrow"
      icon="activity"
      onClose={onNotNow}
      closeDisabledReason={busy ? 'Wait for the choice to be saved.' : undefined}
      describedBy={aboutId}
      data-consent-part="sheet"
      footer={
        <FormActions
          autoFocus="cancel"
          primary={{
            label: 'Save',
            busy,
            disabledReason: saveReason ?? (busy ? 'Wait for the choice to be saved.' : undefined),
            onSelect: () => {
              if (isChoice(chosen)) {
                onSave(chosen);
              }
            },
          }}
          cancel={{ label: 'Not now', onSelect: busy ? () => undefined : onNotNow }}
          lead={<Text tone="muted">You can change this any time in Settings › Privacy.</Text>}
        />
      }
    >
      <Stack gap={12}>
        <Stack gap={8}>
          {reason === 'changed' && changed !== '' ? (
            <Notice tone="info" title="What changed">
              {changed}
            </Notice>
          ) : null}
          <div id={aboutId}>
            <Stack gap={8}>
              <Text>
                Omniview keeps a record of its own performance and errors on this computer, so you
                and the tools you run can see what is slow. You choose whether any of it is shared
                with the Omniview team.
              </Text>
              <Text>
                Shared data is technical only: app and OS version, a rough hardware class (for
                example “4 cores, 16 GB”), timings, error types and crash stacks. It never includes
                the names of your connections, clusters, scopes or resources, file contents, log
                text, credentials or anything you type. Our server sees your IP address to accept
                the connection and does not store it.
              </Text>
            </Stack>
          </div>
        </Stack>
        <ChoiceCards
          label="What Omniview shares"
          groups={[{ id: 'levels', title: 'What Omniview shares', options }]}
          value={chosen}
          onValueChange={setChosen}
        />
        {failed ? (
          <Notice tone="error" live="alert">
            Couldn’t save your choice. Try again.
          </Notice>
        ) : null}
        <div>
          <Button variant="secondary" onClick={onCatalog}>
            What exactly is collected?
          </Button>
        </div>
      </Stack>
    </Sheet>
  );
}
