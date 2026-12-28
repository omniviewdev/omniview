import { Button, Notice } from '@omniviewdev/kit';
import { useState } from 'react';

/** The default tone: information, plain content with no live region. */
export const ToneInfo = () => <Notice>Changes apply the next time the list refreshes.</Notice>;

export const ToneSuccess = () => <Notice tone="success">The group was saved.</Notice>;

export const ToneWarning = () => (
  <Notice tone="warning">Two members are not available any more.</Notice>
);

export const ToneError = () => <Notice tone="error">The group could not be saved.</Notice>;

/** A bold lead sentence before the message. */
export const WithTitle = () => (
  <Notice tone="warning" title="Members not available.">
    Two members were removed from their connection and are not counted.
  </Notice>
);

/** A command at the end: a compact button, a Tab stop of its own. */
export const WithRetry = () => (
  <Notice
    tone="error"
    actions={
      <Button variant="ghost" size="compact" icon="refresh">
        Retry
      </Button>
    }
  >
    The status could not be read.
  </Notice>
);

/** A problem that appears after an action is announced at once: `live="alert"`. */
export const LiveAlert = () => (
  <Notice tone="error" live="alert">
    The group could not be saved. Check the name and try again.
  </Notice>
);

/** A result is announced politely: `live="status"`. */
export const LiveStatus = () => (
  <Notice tone="success" live="status">
    The group was saved.
  </Notice>
);

/** A long message wraps, and the commands wrap below it when the line is too narrow. */
export const LongMessage = () => (
  <Notice
    tone="warning"
    title="Review needed."
    actions={
      <Button variant="ghost" size="compact">
        Review
      </Button>
    }
  >
    This group matches no members yet. Review the match rules and the connections they cover, then
    save the group again so that its members are counted in the list.
  </Notice>
);

/** One line with the rest behind a button: the notice stays a line until the person opens it. */
export const WithDetails = () => (
  <Notice
    details={{
      label: 'More',
      text: 'A resource that was joined to the centre only for a while between the two times is not here, and a change to it is not listed.',
    }}
  >
    Only what is around the centre at the two times is compared.
  </Notice>
);

/** The details can open to begin with, and the caller can own whether they are open: `open` and `onOpenChange`. */
export const DetailsOpen = () => {
  const [open, setOpen] = useState(true);
  return (
    <Notice
      tone="warning"
      details={{
        label: 'Why',
        text: 'Part of this window was not observed, so what changed in it is unknown, not absent.',
        open,
        onOpenChange: setOpen,
      }}
    >
      Some changes are not listed.
    </Notice>
  );
};

/** A close button after the commands. The notice does not go away by itself: the caller stops drawing it, and keeps that where it is not to come back. */
export const Dismissible = () => {
  const [shown, setShown] = useState(true);
  return shown ? (
    <Notice
      details={{
        label: 'More',
        text: 'The two times are the ends of the range on the axis below.',
      }}
      dismiss={{
        label: 'Dismiss',
        onDismiss: () => {
          setShown(false);
        },
      }}
    >
      Two times are compared.
    </Notice>
  ) : (
    <Button
      variant="ghost"
      size="compact"
      onClick={() => {
        setShown(true);
      }}
    >
      Show the note again
    </Button>
  );
};
