// The Credentials page in the real window: the product's own shell and plugin host with the page registered over the credential service in memory (ui-next/shell/probes/credentials-fixture.tsx), opened by its address, in WebKit and
// Chromium at 1440 x 900 and 1280 x 800, in six scenes (no plugin offers credentials, an empty store, a locked store, a build with no keychain, a damaged store, and a store of entered and issued credentials with each state of a lease,
// bindings, a binding whose credential is gone and a connection's damaged record of bindings), and in the reset of the store (a damaged store, a build with no keychain, a reset the host refuses, and the states where it is not offered), the forms that enter a credential and
// the ones that enter a key and a certificate (fields of several lines, pasted with the keys), the sheets that bind a credential to a slot of a connection and clear one (how the change applies, and how each ends in the main area), the connections' side (the slots of each connection), and the sheet that makes an issued credential and Ask again. The list is the host's list page and a state with no list to draw is one centred panel in the main area. No mock draws this page, so there is no
// reference: the boxes are the page's own structure (a 360 px detail beside the list, the height of the page, rows of one height, a panel in the middle of its island, nothing wider than the window), the words are read from the page and are
// few (the header is the page's name, a panel is a title and one short line), axe-core finds nothing, Tab reaches its controls in order, and an idle page, or one that is off the screen, asks the service for nothing (a window shown again after it was hidden reads once). It builds its own
// fixture into the shard's shared BUILD_CACHE, so it does not read PROBE_DIST.
//
// THE SECONDS ARE ESTIMATES, from a laptop at a load of 4 to 30 (task local:probes: the probe 73 s with the build shared, the controls of the boxes and words a few seconds each and the five of the page 20 s, two pages side by side) rounded up
// for the runner, which loads pages and presses keys more slowly. Nothing here has run on the runner yet: the summary of the first shard that runs a unit prints the real seconds.

export const units = [
  {
    id: 'credentials-webkit',
    name: 'Probe the Credentials page in the real window (WebKit)',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: {
      ENGINES: 'webkit',
      FONT_DELAY_MS: '40',
      REPORT: '$RUNNER_TEMP/credentials-webkit-probe.json',
    },
    seconds: 285,
  },
  {
    id: 'credentials-chromium',
    name: 'Probe the Credentials page in the real window (Chromium)',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: {
      ENGINES: 'chromium',
      FONT_DELAY_MS: '40',
      REPORT: '$RUNNER_TEMP/credentials-chromium-probe.json',
    },
    seconds: 255,
  },

  // The negative controls of the page's boxes and words, each a change to the loaded page right before it is read, run in Chromium with the clean page and the perturbed one side by side, passing only when the assertion it is named for holds
  // without it and fails with it and nothing else does but what follows from it: a detail of 420 px (`layout.detail`), a part of the list wider than the list (`layout.overflow`), a countdown that makes its row taller (`layout.rows`), a
  // locked store's panel that is not drawn (`scene.locked`), one that is off the middle of its island (`layout.centre`), one with a paragraph under its line (`text.short`), Kind words and the state lines of the detail that are cut
  // (`layout.cut`), an Id that wraps over lines (`layout.id`), a detail without the credentials an issued credential reads (`scene.chain`), a secret field of the entry form drawn as plain text (`scene.entry`), the covered field of a key that holds the
  // key's text (`scene.multiline`), the sheet that enters a key drawn 440 px wide (`scene.multiline`), a sheet that draws no warning where Now is chosen (`scene.bind`), one that offers Now for a connection that does not run (`scene.bind`), one that does not say what the slot it replaces holds (`scene.bind`), one whose button reads Change (`scene.bind`), one that does not say that another window changed the slot it was opened on (`scene.bind`), a slot's detail without the button that chooses a credential for it (`scene.connections`), a connection's key in an attribute of the page (`scene.connections`), an issuer the host does not serve that can be chosen (`scene.issued`), a list of candidates that is not drawn (`scene.issued`), a setting the host would refuse that is refused without a word (`scene.issued`), a result that takes the main area again and hides the list (`confirm.stays`), a result whose confirmation is not drawn (`confirm.toast`) and a connection that uses a credential whose lease ended and says Connected (`scene.used`). With ASSERTION_OFF=<its assertion> the fault must pass undetected.
  {
    id: 'credentials-controls-boxes',
    name: 'Probe that the Credentials page probe sees a page whose boxes and words are wrong',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: [
      'new-hidden',
      'detail-wide',
      'list-overflow',
      'tall-row',
      'state-hidden',
      'off-centre',
      'chatty',
      'kind-cut',
      'line-cut',
      'id-wrap',
      'chain-hidden',
      'refusal-hidden',
      'delete-hidden',
      'secret-shown',
      'replace-stale',
      'key-shown',
      'key-narrow',
      'now-silent',
      'now-open',
      'holds-silent',
      'change-named',
      'moved-silent',
      'choose-hidden',
      'key-drawn',
      'unserved-open',
      'candidates-hidden',
      'invalid-silent',
      'result-covers',
      'toast-silent',
      'ask-silent',
      'used-connected',
      'used-bare',
      'used-invented',
    ],
    plants: 'page',
    seconds: 290,
  },

  // The negative controls of the names, the keys and the cost: a button with no name (axe), a cell that is a Tab stop, a page that asks the service for the status every 250 ms, one that reads when the window gets focus or becomes hidden (`idle.focus`), one that does not read when the window is shown again
  // after it was hidden (`idle.visible`: the ruling beside the no-read-on-focus rule), and one that leaves a listener of the service's events behind when it goes off the screen.
  {
    id: 'credentials-controls-page',
    name: 'Probe that the Credentials page probe sees a page whose names, keys and cost are wrong',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: [
      'no-name',
      'extra-stop',
      'poll',
      'focus-read',
      'hidden-listener',
      'hidden-reads',
      'visible-silent',
    ],
    plants: 'page',
    seconds: 85,
  },

  // The negative controls of the reset: a Reset store button in a state a reset does not end (`reset.offer`), a dialog 700 px wide (`reset.dialog`), a Tab that moves the focus out of the dialog (`reset.tab`), a Reset command that asks the host
  // whatever was typed (`reset.gate`) or twice (`reset.call`), a panel of the result that is not drawn (`reset.result`) and one with a paragraph under its line (`reset.short`).
  {
    id: 'credentials-controls-reset',
    name: 'Probe that the Credentials page probe sees a reset that is offered, laid out, gated or said wrongly',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: [
      'reset-everywhere',
      'dialog-wide',
      'tab-escape',
      'gate-open',
      'reset-twice',
      'result-hidden',
      'reset-chatty',
    ],
    plants: 'page',
    seconds: 80,
  },

  // The negative controls of the rail's entry for the page (CU7): a bottom group that follows the last plugin entry (`rail.pinned`), a cell 32 px wide (`rail.cell`), one with no tip (`rail.tip`) or not marked current (`rail.current`), one that is no Tab stop
  // (`rail.keys`) and one that does nothing when it is pressed (`rail.open`).
  {
    id: 'credentials-controls-rail',
    name: 'Probe that the Credentials page probe sees a rail entry that is misplaced, mis-sized, unnamed, unmarked, out of the Tab order or dead',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: [
      'rail-floating',
      'rail-narrow',
      'rail-no-tip',
      'rail-no-current',
      'rail-no-stop',
      'rail-dead',
      'rail-stays',
    ],
    plants: 'page',
    seconds: 80,
  },

  // The negative controls of what a person sees of the plugins, the types and the fields: plugin marks that are not drawn (`scene.marks`), a detail whose action buttons touch, or whose Delete is left alone on a line of its own (`layout.actions`), a type said by its
  // id (`scene.titles`), a field labelled by its name (`scene.titles`), the word secret beside a secret's lock (`scene.titles`), and plugin and type fields a row taller than the fields under them (`layout.form`).
  {
    id: 'credentials-controls-polish',
    name: 'Probe that the Credentials page probe sees plugins without marks, actions that touch or strand Delete, an id for a title, a name for a label and a form out of rhythm',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: [
      'marks-hidden',
      'actions-touch',
      'actions-lonely',
      'raw-type',
      'raw-label',
      'secret-word',
      'rows-uneven',
    ],
    plants: 'page',
    seconds: 85,
  },
  // The negative controls of what a person sees of a plugin's own declarations: the rows of the Type list that do not say whose each type is, so that a plugin's type titled like the SDK's reads exactly like it (`scene.presented`), the Slot column that says a slot by its name where its plugin declares a title (`presented.slots`), and the issuer that is said by its id (`presented.issuer`).
  {
    id: 'credentials-controls-presented',
    name: 'Probe that the Credentials page probe sees a type list that does not say whose each type is, a slot said by its name and an issuer said by its id',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['origin-hidden', 'slot-raw', 'issuer-raw'],
    plants: 'page',
    seconds: 85,
  },
  // The negative control of a label that is one long word (`longwords.issued`): with the label's wrap taken away, the sheet that makes an issued credential scrolls sideways.
  {
    id: 'credentials-controls-longwords',
    name: 'Probe that the Credentials page probe sees a sheet that scrolls sideways for a label of one long word',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['label-nowrap'],
    plants: 'page',
    seconds: 50,
  },
  // The negative control of what the entry form says of a value that is not the shape its field says: a key that is not one, said nothing of under its field (`entry.format`).
  {
    id: 'credentials-controls-format',
    name: 'Probe that the Credentials page probe sees a form that says nothing of a value that is not the shape of its field',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['format-silent'],
    plants: 'page',
    seconds: 75,
  },
  // The negative controls of the gallery of kinds (`entry.gallery`): a kind that no plugin takes says nothing of why, and the cards are not in categories.
  {
    id: 'credentials-controls-gallery',
    name: 'Probe that the Credentials page probe sees a gallery whose unavailable kind says nothing of why, and whose cards are in no category',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['reason-hidden', 'groups-hidden', 'issued-misfiled', 'plugin-asked'],
    plants: 'page',
    seconds: 110,
  },
  // The negative controls of what the page says of the leases of the issuers that revoke: a revocation that is not known drawn with the healthy glyph, and a lease that cannot be revoked that says nothing of until when it stays valid (`revocations.card`), the notice over
  // the list that is not drawn (`revocations.notice`) or that covers the page's own header (`layout.revocations`), the sheet that does not say that a lease belongs to a credential that was deleted (`revocations.sheet`), and the delete dialog that says nothing of what cannot
  // be revoked once the credential is gone (`revocations.dialogs`).
  {
    id: 'credentials-controls-revocations',
    name: 'Probe that the Credentials page probe sees leases that are revoked and said wrongly: a revocation not known drawn as settled, no time a lease stays valid until, no notice, a notice over the header, a deleted credential not named, a delete that says nothing',
    script: 'ui-next/shell/probes/credentials-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: [
      'revoke-green',
      'until-hidden',
      'notice-hidden',
      'notice-over',
      'orphan-unnamed',
      'delete-silent',
    ],
    plants: 'page',
    seconds: 115,
  },
];
