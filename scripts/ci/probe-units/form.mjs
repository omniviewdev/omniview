// The form parts (FM2a: Field, TextInput, TextArea, NumberInput, Toggle, Select and SecretInput) and the gallery of cards (ChoiceCards) against the pinned mock reference (packages/kit/probes/mock-form.json, measured from the mock's own helpers by mock-form-measure.mjs):
// the face, the message lane in each kind, the label, the switch, the number field, the select and the secret, at rest and in each state with real focus and the pointer, in Void and in Light; every example in every state of
// the field model; a typed secret that is found nowhere in the page but the live input; the text area and the secret of several lines with a real paste of 64 KiB, the mask drawn by the engine; the keyboard paths; the paints of the parts in the nine themes; and axe, at 1440 x 900 and 1280 x 800 in both engines. It reads the
// ui-next build the shard makes.

export const units = [
  {
    id: 'form',
    name: 'Probe the form parts against the pinned mock reference',
    script: 'packages/kit/probes/form-probe.mjs',
    env: { DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/form-probe.json' },
    seconds: 50,
  },

  // The negative controls of the form probe: each plants one fault in the page after it loaded, and the fault trips the one assertion it is named for and no other (a text field at rest 4 px taller, a code-face field in the
  // interface face, a lane message 6 px lower, a switch track 4 px wider in the same place, padding in the number field, a label that is for no control, a read-only switch that is not exposed as unavailable, a stepper button
  // that is a tab stop, a locked select whose keydown is not refused, the typed secret copied into an attribute of its input, a text area that takes Enter for a commit, one that hides its size line, one that grows with its text, one that leaves a paste to the engine, one whose undo splices deleted text back in, one that lets a paste go past its limit, the typed key of a secret of several lines copied into an attribute, one whose accessibility tree holds the key, one that can be copied from, one that lets a paste go past its limit, one that applies a transposition as text) and, for the row layout (ST1), a lane glyph out of the gutter, a trailing slot that
// shrinks with its content, a description that is not clamped, a message that moves the row, a cut description with no tooltip, a title of the wrong weight, an unavailable row whose title is not muted, a Reset without
// its ring. A control passes (exit 0) when its assertion sees the fault; with that assertion removed
  // (ASSERTION_OFF=says) nothing at all is left (exit 1, NOT DETECTED), and a fault that trips another assertion is INVALID (exit 2). Chromium at 1440 x 900, the section of the fault only.
  // The negative controls of RichSelect, the select whose options carry marks, in the same way: one that is no Tab stop, a closed one that takes no typing, and an open list of one choice that takes none (each trips its own assertion
  // of the richselect section, which presses real keys in WebKit and Chromium). And those of ChoiceCards, the gallery of cards: every card a Tab stop, arrows that move nothing, an Enter that goes on with nothing, a chosen card with no ring of its own, a card the keys moved to with no focus ring, a chosen card that grows,
  // cards that are not as tall as the tallest of their row, and a card that cannot be chosen and is not exposed as unavailable (each trips its own assertion of the choicecards section).
  {
    id: 'form-controls',
    name: 'Probe that the form probe sees a form that is wrong',
    script: 'packages/kit/probes/form-probe.mjs',
    env: { DIST: '$PROBE_DIST' },
    controls: [
      'face-height', 'mono-font', 'lane-offset', 'track-width', 'stepper-pad', 'label-for', 'switch-pressable', 'step-tab-stop', 'select-unblocked', 'secret-attribute', 'area-enter', 'area-size', 'area-grows', 'area-paste', 'area-undo', 'area-refuse', 'secret-area-attribute', 'secret-ax-leak', 'secret-copyable', 'secret-refuse', 'secret-transpose',
      'row-glyph-gutter', 'row-slot-held', 'row-clamp', 'row-message-moves', 'row-tip-missing', 'row-title-weight', 'row-unavailable-title', 'row-reset-ring',
      'rich-tab-stop', 'rich-closed-typing', 'rich-open-typing',
      'cards-tab-stop', 'cards-arrows', 'cards-enter', 'cards-ring', 'cards-focus', 'cards-stay', 'cards-row', 'cards-unavailable', 'cards-unavailable-tip',
    ],
    plants: 'page',
    seconds: 120,
  },
];
