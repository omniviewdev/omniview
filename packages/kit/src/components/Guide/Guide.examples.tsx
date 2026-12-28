import { Badge, Guide, GuideHeading, GuideNote, GuideRow, Icon, Stack } from '@omniviewdev/kit';

/** The small `i` at the end of a toolbar. Closed it is a quiet glyph with a name; open it holds the rows the page does not carry. */
export const Default = () => (
  <Stack direction="row" justify="end">
    <Guide label="About this view">
      <GuideHeading>Time</GuideHeading>
      <GuideRow mark={<Icon name="eye-off" />}>
        Not observed: what changed then is unknown, not absent.
      </GuideRow>
      <GuideRow mark={<Icon name="history" />}>
        History starts here. Nothing earlier was recorded.
      </GuideRow>
      <GuideHeading>Recording</GuideHeading>
      <GuideRow mark={<Icon name="lock" />}>
        Recorded by name only: the value of the label is not kept.
      </GuideRow>
      <GuideRow mark={<Icon name="shield" />}>
        Sensitive: only identity and relationships are recorded.
      </GuideRow>
      <GuideNote>A count with a plus is a lower bound: more exist than are shown.</GuideNote>
    </Guide>
  </Stack>
);

/** A mark may be a Badge when it is not a Tab stop: the row hides it from assistive technology, since the sentence beside it says the same. */
export const WithBadges = () => (
  <Stack direction="row" justify="end">
    <Guide label="About this list" width="standard">
      <GuideRow mark={<Badge count={250} atLeast tone="warning" label="Shown" focusable={false} />}>
        More exist than are shown.
      </GuideRow>
      <GuideRow mark={<Badge icon="dot" pulse tone="success" label="Live" focusable={false} />}>
        Following now; updated when the history changes.
      </GuideRow>
    </Guide>
  </Stack>
);

/** A narrow panel that lines up with the start of its button. */
export const Narrow = () => (
  <Stack direction="row">
    <Guide label="About this view" width="narrow" align="start">
      <GuideRow mark={<Icon name="circle-dashed" />}>
        Named by a relationship, and not recorded.
      </GuideRow>
    </Guide>
  </Stack>
);
