// Probes the Credentials page in the real window (credentials-fixture.tsx): the product's own shell and plugin host with the page registered over the credential service in memory (`credential-page/testing.ts`), opened by its address
// (#/host/credentials), in WebKit and Chromium at 1440 x 900 and 1280 x 800, in six scenes: no plugin offers credentials, an empty store, a locked store, a build with no keychain, a damaged store, and a store with entered and issued
// credentials (each state of a lease, bindings, a binding whose credential is gone and a connection's damaged record of bindings). The list is the host's list page (the plugins' resource lists are drawn by it: its header, search and filter bar,
// sortable table and count), and a state with no list to draw is ONE centred panel in the main area. No mock of the design lab draws this page, so there is NO REFERENCE to compare boxes with: the geometry is the page's own structure (a 360 px
// detail beside the list, both the height of the page, rows of one height, a panel in the middle of its island, nothing wider than the window), and the rest is what a person would see, read from the page, and what it costs when nobody does anything.
//
//   node ui-next/shell/probes/credentials-probe.mjs     builds the fixture into a temp dir (or BUILD_CACHE), serves it, probes it
//
//   FIXTURE_DIST=<dir>        probe an existing build                FONT_DELAY_MS=40   as a runner serves fonts      ENGINES=webkit,chromium      VIEWPORTS=1440x900,1280x800      REPORT=<file>   the report as JSON
//   SECTIONS=<list>           scenes, a11y, keyboard, idle, live, reset, refusal, delete, entry, multiline, bind, connections, issued, rail (default: all; keyboard, idle and live run at the first viewport only: they do not depend on it; reset runs its five flows at the first viewport and the one of a damaged store at the others)
//   SHOTS=<dir>               writes a screenshot of every scene in every engine and viewport the run draws, as <scene>-<engine>-<viewport>.png, and of the reset's dialog, of the store once reset and of a reset that failed (reset-dialog, reset-done, reset-failed), of the entry forms (entry-form, entry-replace, entry-rename), of a key and a certificate entered (entry-ssh-key, entry-certificate) and of binding (bind-sheet, bind-replace, bind-replaced, bind-moved, bind-now, bind-done, bind-failed, bind-clear) and of the connections' side (connections-list, connections-choose) and of issued credentials (issued-sheet, issued-invalid, issued-created, issued-failed, issued-again)
//   DUMP=1                    prints what the probe read of each scene
//   NEGATIVE_CONTROL=<name>   perturbs the loaded page right before the probe reads it and runs ONE section in Chromium, twice: without the perturbation (the assertion the control is named for must hold) and with it (it must fail,
//                             and nothing else but what follows from it); "detected" and exit 0 when it did, "NOT DETECTED" and exit 1 when it did not. Each perturbation is the fault ONE assertion is there to see:
//                               detail-wide      the detail column is 420 px                                                                  -> layout.detail
//                               list-overflow    a part of the list is wider than the list                                                    -> layout.overflow
//                               tall-row         the countdown beside a lease's state is large, and its row is taller than the others          -> layout.rows
//                               state-hidden     the locked store's panel is not drawn                                                        -> scene.locked
//                               off-centre       the locked store's panel is pushed 140 px to the right of the middle of its island            -> layout.centre
//                               chatty           the locked store's panel has a paragraph of explanation under its line                       -> text.short
//                               no-name          the button that shows a credential's details has no name                                     -> a11y.axe
//                               extra-stop       a cell of a row is a Tab stop                                                                -> keyboard.order
//                               poll             the page asks the service for the status every 250 ms                                        -> idle.calls
//                               focus-read       the page reads the service when the window gets focus                                        -> idle.focus
//                               hidden-listener  a listener of the service's events is never removed when the page goes off the screen         -> idle.hidden (and idle.shown: it is there twice)
//                               hidden-reads     the page reads the service when the window becomes hidden                                    -> idle.focus
//                               visible-silent   the page does not read the service when the window is shown again after it was hidden        -> idle.visible
//                               ask-silent       the host's refusal of Ask again is not drawn in the detail, only a toast says it             -> scene.issued
//                               reset-everywhere the locked store's panel has a Reset store button, a state a reset does not end               -> reset.offer
//                               dialog-wide      the reset dialog is 700 px wide, not 440                                                       -> reset.dialog
//                               tab-escape       Tab in the reset dialog moves the focus out of it                                              -> reset.tab
//                               gate-open        the dialog's Reset command asks the host to reset whatever has been typed                      -> reset.gate
//                               reset-twice      the dialog's Reset command asks the host to reset twice                                        -> reset.call
//                               result-hidden    the panel that says the store was reset is not drawn                                           -> reset.result
//                               reset-chatty     the panel that says the store was reset has a paragraph of explanation under its line        -> reset.short
//                               kind-cut         the Kind column's words are 24 px wide                                                         -> layout.cut
//                               line-cut         the state lines of the detail's lists are 60 px wide                                           -> layout.cut
//                               id-wrap          the Id of a credential is a long text that wraps over several lines                            -> layout.id
//                               chain-hidden     the section of the credentials an issued credential reads is not drawn                         -> scene.chain
//                               refusal-hidden   the notice of a refused connection under the credential's Used by is not drawn                -> scene.refusal
//                               delete-hidden    the delete dialog is not drawn when Delete is pressed                                          -> scene.delete
//                               secret-shown     a secret field of the entry form is drawn as plain text                                         -> scene.entry
//                               replace-stale    the form that replaces a credential says every required field is entered again                  -> scene.entry
//                               key-shown        the covered field of a key holds the key's text, not bullets                                    -> scene.multiline
//                               key-narrow       the sheet that enters a key is 440 px wide, not 640                                             -> scene.multiline
//                               now-silent       the warning that Now restarts the connection is not drawn                                       -> scene.bind
//                               holds-silent     the sheet does not say, beside its button, what a bind replaces                                  -> scene.bind
//                               change-named     the sheet that Choose and the pencil open names its button Change, not Bind                          -> scene.bind
//                               moved-silent     the sheet does not say that another window changed the slot it was opened on                   -> scene.bind
//                               now-open         Now is offered for a connection that does not run                                               -> scene.bind
//                               result-covers    a result takes the main area again: the list is not drawn once a change ended                    -> confirm.stays
//                               toast-silent     the window's confirmations are not drawn                                                       -> confirm.toast
//                               choose-hidden    the Choose… button of a slot's detail is not drawn                                              -> scene.connections
//                               key-drawn        a connection's key is in an attribute of the connections' list                                  -> scene.connections
//                               unserved-open    an issuer the host does not serve can be chosen                                                 -> scene.issued
//                               candidates-hidden the list of an issuer's candidates is not drawn                                                -> scene.issued
//                               invalid-silent   a setting the host would refuse (a no-break space) is refused without a word at its field       -> scene.issued
//                               rail-floating    the rail's bottom group follows the last plugin entry instead of standing at the track's end -> rail.pinned
//                               rail-narrow      the bottom group's cell is 32 px wide, not the track's 40                                      -> rail.cell
//                               rail-no-tip      the bottom group's cell has no tip                                                             -> rail.tip
//                               rail-no-current  the bottom group's cell is not marked current while the page is on screen                       -> rail.current
//                               rail-no-stop     the bottom group's cell is not a Tab stop                                                      -> rail.keys
//                               rail-dead        the bottom group's cell does nothing when it is pressed                                        -> rail.open
//                               rail-stays       the bottom group's cell does nothing while the page is on its Connections side                 -> rail.back
//                               used-connected   a connection that uses a credential the host cannot serve says Connected                           -> scene.used
//                               used-bare        a connection under a recipe whose lease ended or was never made does not say so                 -> scene.used
//                               used-invented    a connection under a recipe whose lease ended says it cannot authenticate, which no host said   -> scene.used
//                               marks-hidden     the plugin marks of the Plugin column, the detail's header and its facts are not drawn                -> scene.marks
//                               actions-touch    the detail's action buttons touch each other (no gap between them)                                       -> layout.actions
//                               actions-lonely   the detail's Delete is left alone on a line of its own (one action to a line)                          -> layout.actions
//                               raw-type         a type is said by its id (core.bearer/v1) where a person reads its title (Bearer token)               -> scene.titles
//                               raw-label        a field is labelled by its name (access_key_id) where a person reads its label (Access key ID)        -> scene.titles
//                               secret-word      the word secret stands beside the label of a secret field, where its lock should be alone             -> scene.titles
//                               rows-uneven      the secret fields of the form are a row taller than the fields over them                        -> layout.form
//                               origin-hidden    the rows of the Type list do not say whose each type is: the words of the SDK's types are gone         -> scene.presented
//                               revoke-green     a revocation that is not known is drawn with the healthy glyph                                -> revocations.card
//                               until-hidden     a lease that cannot be revoked does not say until when it stays valid                         -> revocations.card
//                               notice-hidden    the notice over the list of what is not revoked yet is not drawn                              -> revocations.notice
//                               notice-over      the notice is taken out of the flow and covers the list's own header                          -> layout.revocations
//                               orphan-unnamed   the sheet does not say that a lease belongs to a credential that was deleted                  -> revocations.sheet
//                               delete-silent    the delete dialog says nothing of what cannot be revoked once the login is gone             -> revocations.dialogs
//   ASSERTION_OFF=<regex>     drops the failures whose line matches, as if the assertion that says them were not there: the control's own is removed with it, and the control must then print NOT DETECTED
//
// Assertions (the name starts each line of a failure):
//   page.error        no script error, no request that failed
//   layout.detail     the detail is 360 px wide (the column the page asks for), where there is a list
//   layout.panes      the list is left of the detail, with the 5 px between them, and the two are as tall as the page and not shorter than 300 px
//   layout.rows       every row of the table is as tall as the others (a countdown beside a state does not make its row taller)
//   layout.overflow   nothing is wider than its pane, and the window does not scroll sideways
//   layout.cut        no word of the Kind and State columns, and no state line of the detail's lists, is cut with an ellipsis (a long name may be)
//   layout.id         the Id of a credential is one line of the detail, cut in its middle where it is long, never wrapped
//   layout.panel      a state with no list to draw has no table, no search field and no detail: the panel takes the place of the list
//   layout.centre     that panel is in the middle of its island, across and in the middle third down
//   text.short        the page's header is its name and nothing more, and a panel is a title and one short line (80 characters at most), whatever the state
//   scene.<name>      what a person reads in the scene: in a state with no list, the panel's glyph, title, one line, its tone and its action (only where trying again can help); in the filled store every credential
//                     (read by scrolling the table through) with its plugin, type, kind, state and the connections that use it, the count under the table, and the first one in the detail
//   scene.chain       the chain, in the filled store: an issued credential shows the credential it reads (its name and state, the input it fills), a credential shows the issued credentials that read it, and a failure of an input names it and says what helps; no word says Unknown
//   scene.refusal     a connection the host refused to start on a credential: the credential's detail says why, in one notice inside the detail that names the connection and holds the page's words for the host's code
//   scene.delete      Delete in the detail of a credential asks first, in a dialog that names it and is inside the window; one nothing uses is confirmed in one press, one that connections use asks for its name before Delete works; Cancel asks the host nothing, and the confirmed deletion reaches the host once and takes the credential off the list
//   scene.entry       the forms that enter a credential, replace what one holds and rename it: each opens in a sheet inside the window; the sheet of a new credential chooses no plugin for the person (Create is off saying so, and nothing is read for a plugin that is not chosen), then lists every declared type (one with fields of several lines too), draws a secret field masked and the others as text, never has the secret anywhere in the page, and sends the host the material once; replacing says every required field is entered again; renaming starts from the credential's own name
//   scene.multiline   a key and a certificate, which have fields of several lines: the sheet is the 640 px one and inside the window; a field of several lines fills the sheet and shows six lines and the size line under it; a key pasted with the keys (the engine's own paste) is covered (the field holds bullets and line breaks, never the key, which is in no field or markup of the page), the size line says its lines and bytes against the host's 65,536, and Create sends the host what was pasted (LF line endings), once; a certificate chain is a text area that keeps what is typed; Escape in the covered field empties it and the form with it, and leaves the sheet open; a paste past the limit is refused whole, with its words, and nothing goes in
//   scene.bind        a credential bound to a slot of a connection, one that replaces another, and a slot cleared: the sheet is inside the window, offers the connections of the plugin by name (no key of one anywhere in the page) and only the slots that take the credential's type; a slot that holds a credential is said before it is replaced ("Now: ci-token. Binding replaces it.") and the button says Replace; it applies at the next start, and Now is off for a connection that does not run and on for one that does, where choosing it says in a warning that it restarts the connection; the host is asked once with what was chosen; a Change that another window made stale says so, is off, and asks the host nothing; each change ends as a short confirmation, a toast of the window's notices (bound, replaced with both names, saved but not started with why, cleared), while the list, the detail and the header stay (confirm.stays, confirm.toast); a binding whose credential is gone is cleared from the line of its connection, and leaves the list
//   scene.connections the connections' side (the header's Connections command): the slots of each connection by name, with what is bound to each and a state (Not bound where nothing is, Missing, Damaged), the page's title and a command back to the credentials, a 360 px detail of the first slot, no key of a connection in the markup; choosing a credential for a slot nothing is bound to opens the sheet that binds (the connection and the slot read, only what the slot takes offered), asks the host once, says it in a short confirmation while the side stays on screen, and the slot is bound
//   scene.issued      an issued credential: New issued credential opens a 640 px sheet inside the window that lists the issuers of the plugins that run, the two the host does not serve with why and off; choosing an issuer asks it for its candidates, listed in the order a person reads them (tier, provenance, claims), and offers only the plugin that has a slot for what it makes; the issuer's own settings and the credential it reads are drawn from what it declares; Create makes the recipe once with exactly what was chosen and typed, the sheet goes and a short confirmation says that nothing is issued yet while the list stays, and the credential that was made is the one in the detail, with Bind; a setting with a character the host does not keep (a no-break space) is refused at its field in the page's words and the host is asked nothing, and one with spaces at its ends is sent as it was typed (the host does not trim); an issuer that does not answer is said in the host's words with no list and Create off, and Try again asks it again; Ask again, for a credential the host stopped asking for, asks the host once and a short confirmation says so
//   confirm.stays     a change that ended (bound, replaced, cleared, an issued credential made, Ask again) leaves the list, the header and, where a credential is shown, the detail on screen: no panel takes the main area
//   confirm.toast     and a short confirmation, a toast of the window's notices, says how it ended, in words
//   scene.used        what the connections that use a credential say: a lease that ended or was never made is said beside the connection's own state in the host's meaning (Connected, Lease ended), and makes no state of the two; where the host cannot serve at all (a credential its service rejected) the connection says Can't authenticate, and none says Connected
//   scene.marks       the plugins are told apart by marks, the rail's own (the image the host serves for a plugin, else the glyph it names): in the Plugin column (16 to 24 px, beside the name), in the header and the facts of the detail (the same mark as the column's), in the options of the Plugin filter and in the rows of the plugin picker of a new credential
//   scene.titles      no id of a type and no name of a field is read by a person: the list says a type by its title (Bearer token, Login), the type picker lists titles each with a mark (AWS credentials among them), the form of AWS credentials labels its fields as words (Access key ID, Secret access key, Session token) in the groups Credential, Values and Optional, and a secret has a lock beside its label and no word secret
//   layout.actions    the detail's actions (Bind, Replace values, Rename credential, Delete) are one group named Actions whose buttons are 8 px apart or more, on a line or between lines, inside the detail, with Delete last and at the end, on a line that holds another action too (it does not wrap onto a line of its own)
//   revocations.notice the notice over the list says how many leases are not revoked yet and how they stand ("4 leases are not revoked yet. 2 waiting, 2 could not be revoked."), as a warning where the host gave up on one, with the command Show
//   layout.revocations that notice is inside the list's island and over its own header, with the panes beside it as tall as the page, the detail 360 px wide and nothing wider than the window
//   revocations.card  the leases of an issued credential, in each state: the word and the glyph's role (only a revocation that was confirmed is healthy), the rows of that state (Valid until where it cannot be revoked), the leases not drawn in full by their words, inside the detail and uncut; none for a credential that was entered or made no lease
//   revocations.sheet the sheet the notice opens is inside the window and lists each lease under its credential, a lease of a deleted one by its label and that it is gone
//   revocations.dialogs the delete dialog of a login that issuers sign in with, and of an issued credential, and the reset dialog of a store that went bad, say what the host does first (ends the leases in use and waiting, and asks the issuers to revoke them) and what cannot be revoked after, and until when each lease stays valid
//   layout.form       the fields of the form of a new credential are one rhythm: the distance from a field to the next in its group is the same for every field, whatever its control (a message lane stays under each one)
//   rail.entry        the rail's bottom group (CU7) is a group named Pages after the plugins' group, with one entry, Credentials
//   rail.cell         that entry is a whole cell as the plugins' are: as wide as the track (40 px) and 40 px high, from the track's left edge, with a 24 px glyph in the middle of it
//   rail.pinned       the group stands at the end of the track, under every plugin entry with room between them, and a plugin entry is current only while a plugin's page is
//   rail.current      with the page on screen the entry is aria-current and has the fill of what is chosen, and no plugin entry is current
//   rail.tip          the entry is named by a tip that opens at once
//   rail.keys         Tab from the plugins' tab stop reaches the entry (it is a Tab stop of its own, one), and Shift+Tab goes back to the plugins
//   rail.open         from another page the entry opens the Credentials page in the tab, and pressed again it opens no second tab; the pointer over the entry fills it with the hover fill, and the keyboard focus draws the ring
//   rail.back         the same key, pressed while the page is on its Connections side, takes the page back to the credentials (the tab does not move, so the page is told through its memory)
//   a11y.axe          axe-core finds no violation in the page, in every scene, nor with the sheet that binds a credential open, with the confirmation that it is bound, on the connections' side, and with the sheet that makes an issued credential open
//   keyboard.order    from Refresh, Tab reaches the search, Add filter, the table, the headers that sort and then the control of the first row, in that order; Enter on a row's control puts that credential in the detail
//   idle.listeners    while the page is on screen the service has two listeners of its events and of the connection coming back (the page's and the rail badge's) and one of the inventory (the page's)
//   idle.calls        the service is asked nothing in 3 s of an idle page
//   idle.focus        nor when the window gets and loses focus, becomes hidden or comes online (THE RULE: the page reads when somebody has a reason, and a focus is none: a window takes it as often as a person moves between windows)
//   idle.hidden       a page that is off the screen holds no listener but the rail badge's and reads nothing of what the host tells meanwhile (the badge's own reads are not the page's)
//   idle.shown        shown again, it listens again and reads
//   idle.visible      but the window shown again after it was hidden is a reason (the ruling beside the rule above: a hidden webview may be told nothing, and what the host said meanwhile is not replayed): one read, the status once and each plugin's credentials once, with their bindings, however many times the window says it; visibility is not focus
//   live.lease        the host says a lease moved: the credential says it in the next second, with one read of that plugin's credentials and nothing else; 20 events in a burst are one read
//   reset.offer       the reset is offered, as the panel's one button, in a damaged store and in a build with no keychain, and in no other state: not in a locked store, nor in one that can be used
//   reset.dialog      the dialog is open in the window, 440 px wide, with the title and the one line of what it erases, the phrase field has the focus and is empty, and Reset is off
//   reset.tab         Tab goes round the dialog's controls and comes back to where it began, Shift+Tab goes the other way, and the focus never leaves the dialog
//   reset.focus       Escape closes the dialog, with no call to the host, and the focus is back on the button that opened it; opened again, the field is empty
//   reset.gate        a wrong phrase leaves Reset off, and neither Reset nor Enter calls the host; the phrase turns it on
//   reset.call        confirming calls the host once, shows the dialog busy while it runs, and reads the status afterwards
//   reset.result      the dialog is gone and the main area says the store was reset (a build with no keychain too, until Refresh shows its state again), one centred panel with no list, no detail and no action
//   reset.failed      a reset the host refused is a panel in the main area with Try again, the status is read afterwards, Try again opens the dialog with the field empty, and a second reset ends it
//   reset.short       those panels are a title and one short line (80 characters at most), and the header is still the page's name
//   live.waiting      a read that waits on the keychain is a panel after a moment, and "Stop waiting" ends it: nothing pending, nothing read after, and a panel that says it stopped
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { sharedBuild } from '../../../packages/kit/probes/build-cache.mjs';
import { awaitFonts, ENGINES, launch } from '../../../packages/kit/probes/probe-lib.mjs';
import { AXE, NATIVE_VIEWPORTS, open, serveFixtures, sleep } from './harness.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');
const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewportNames = (process.env.VIEWPORTS ?? Object.keys(NATIVE_VIEWPORTS).join(',')).split(',');
const SECTIONS = (
  process.env.SECTIONS ??
  'scenes,a11y,keyboard,idle,live,reset,refusal,delete,entry,polish,presented,longwords,multiline,bind,connections,issued,revocations,rail'
).split(',');
const wants = (name) => SECTIONS.includes(name);
const SHOTS = process.env.SHOTS ?? '';
const DUMP = process.env.DUMP === '1';
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
const OFF =
  process.env.ASSERTION_OFF === undefined ? undefined : new RegExp(process.env.ASSERTION_OFF);
const SCENES = ['none', 'empty', 'locked', 'nokeychain', 'damaged', 'filled'];
/** The flows of the reset section: where it is not offered (locked, filled), a build with no keychain, a damaged store, and a damaged store whose first reset the host refuses. */
const RESET_FLOWS = ['locked', 'filled', 'nokeychain', 'damaged', 'damaged-failed'];
const PHRASE = 'erase credentials';
const DIALOG = 'dialog[data-cu-part="reset-dialog"]';
const IDLE_MS = 3000;
const TAB = (engine) => (engine === 'webkit' && process.platform === 'darwin' ? 'Alt+Tab' : 'Tab');

/** The faults, each: the section it runs, the scenes it draws, the assertion it is named for, the failures a perturbed run may have (the named one, and what follows from it), and the change to the loaded page. */
const style = (content) => async (page) => page.addStyleTag({ content });
/** The change that says `to` wherever the page says `from`, as it draws it and as it draws it again. */
const reword = (from, to) => async (page) =>
  page.evaluate(
    ([was, now]) => {
      const rewrite = () => {
        const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
        for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
          if (node.nodeValue?.includes(was)) node.nodeValue = node.nodeValue.replace(was, now);
        }
      };
      new MutationObserver(rewrite).observe(document.body, {
        childList: true,
        subtree: true,
        characterData: true,
      });
      rewrite();
    },
    [from, to],
  );
const CONTROLS = {
  // A stored credential is the host's and no plugin keeps it: a form that asks which plugin keeps it (here a field put into the sheet) is the fault.
  'plugin-asked': {
    section: 'entry',
    named: 'entry.plugin',
    allowed: ['entry.plugin', 'entry.gallery'],
    plant: async (page) =>
      page.evaluate(() => {
        const ask = () => {
          const sheet = document.querySelector('dialog[data-cu-part="entry"]');
          if (sheet !== null && sheet.querySelector('[data-probe-plugin]') === null)
            sheet.insertAdjacentHTML(
              'beforeend',
              '<label data-probe-plugin>Keep for <select><option>Atlas Deploy</option></select></label>',
            );
        };
        new MutationObserver(ask).observe(document.body, { childList: true, subtree: true });
        ask();
      }),
  },
  'detail-wide': {
    section: 'scenes',
    scenes: ['filled'],
    named: 'layout.detail',
    allowed: ['layout.detail'],
    plant: style('[data-cu-page] { grid-template-columns: minmax(0, 1fr) 420px !important; }'),
  },
  'list-overflow': {
    section: 'scenes',
    scenes: ['filled'],
    named: 'layout.overflow',
    allowed: ['layout.overflow'],
    plant: async (page) =>
      page.evaluate(() =>
        document
          .querySelector('[data-cu-part="list"]')
          .insertAdjacentHTML(
            'beforeend',
            '<div style="inline-size: 3000px; block-size: 1px"></div>',
          ),
      ),
  },
  // A countdown this large is also cut in its column: `layout.cut` follows from the same fault.
  'tall-row': {
    section: 'scenes',
    scenes: ['filled'],
    named: 'layout.rows',
    allowed: ['layout.rows', 'layout.cut'],
    plant: style(
      '[data-cu-part="countdown"] { font-size: 30px !important; line-height: 40px !important; }',
    ),
  },
  'state-hidden': {
    section: 'scenes',
    scenes: ['locked'],
    named: 'scene.locked',
    allowed: ['scene.locked', 'text.short'],
    plant: style('[data-cu-part="state"] { display: none !important; }'),
  },
  'off-centre': {
    section: 'scenes',
    scenes: ['locked'],
    named: 'layout.centre',
    allowed: ['layout.centre'],
    plant: style('[data-cu-part="state"] { position: relative; inset-inline-start: 140px; }'),
  },
  chatty: {
    section: 'scenes',
    scenes: ['locked'],
    named: 'text.short',
    allowed: ['text.short'],
    plant: async (page) =>
      page.evaluate(() =>
        document
          .querySelector('[data-cu-part="state"]')
          .insertAdjacentHTML(
            'beforeend',
            '<p>The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again, and if it keeps failing restart.</p>',
          ),
      ),
  },
  'no-name': {
    section: 'a11y',
    scenes: ['filled'],
    named: 'a11y.axe',
    allowed: ['a11y.axe'],
    plant: async (page) =>
      page.evaluate(() =>
        document
          .querySelector('button[aria-label^="Show details of"]')
          .removeAttribute('aria-label'),
      ),
  },
  'extra-stop': {
    section: 'keyboard',
    scenes: ['filled'],
    named: 'keyboard.order',
    allowed: ['keyboard.order'],
    plant: async (page) =>
      page.evaluate(() =>
        document.querySelector('[data-cu-part="list"] tr td').setAttribute('tabindex', '0'),
      ),
  },
  poll: {
    section: 'idle',
    scenes: ['filled'],
    named: 'idle.calls',
    allowed: ['idle.calls', 'idle.focus', 'idle.hidden', 'idle.visible'],
    plant: async (page) =>
      page.evaluate(() =>
        setInterval(() => void window.__twin.client.status(new AbortController().signal), 250),
      ),
  },
  'hidden-reads': {
    section: 'idle',
    scenes: ['filled'],
    named: 'idle.focus',
    allowed: ['idle.focus'],
    plant: async (page) =>
      page.evaluate(() =>
        document.addEventListener('visibilitychange', () => {
          if (document.visibilityState === 'hidden')
            void window.__twin.client.status(new AbortController().signal);
        }),
      ),
  },
  // A window that is shown again reads once: one that does not hear it (here, an event stopped before the page's listener) shows a lease as it was when it renewed while the window was hidden.
  'visible-silent': {
    section: 'idle',
    scenes: ['filled'],
    named: 'idle.visible',
    allowed: ['idle.visible'],
    plant: async (page) =>
      page.evaluate(() =>
        window.addEventListener(
          'visibilitychange',
          (event) => event.stopImmediatePropagation(),
          true,
        ),
      ),
  },
  // The host's refusal of Ask again is said where it was pressed: a detail that draws none leaves a person with a toast that goes, and nothing on the screen they acted on.
  'ask-silent': {
    section: 'issued',
    scenes: ['filled'],
    named: 'scene.issued',
    allowed: ['scene.issued'],
    plant: style('[data-cu-part="ask-refused"] { display: none !important; }'),
  },
  'focus-read': {
    section: 'idle',
    scenes: ['filled'],
    named: 'idle.focus',
    allowed: ['idle.focus'],
    plant: async (page) =>
      page.evaluate(() =>
        window.addEventListener(
          'focus',
          () => void window.__twin.client.status(new AbortController().signal),
        ),
      ),
  },
  'hidden-listener': {
    section: 'idle',
    scenes: ['filled'],
    named: 'idle.hidden',
    allowed: ['idle.hidden', 'idle.shown'],
    plant: async (page) => page.evaluate(() => window.__twin.client.onEvent(() => undefined)),
  },
};
const stray = (page, selector, html) =>
  page.evaluate(
    ([where, markup]) => document.querySelector(where).insertAdjacentHTML('beforeend', markup),
    [selector, html],
  );
Object.assign(CONTROLS, {
  'reset-everywhere': {
    section: 'reset',
    stage: 'offer',
    scenes: ['locked'],
    named: 'reset.offer',
    allowed: ['reset.offer'],
    plant: async (page) =>
      stray(page, '[data-cu-part="state"]', '<button type="button">Reset store</button>'),
  },
  'dialog-wide': {
    section: 'reset',
    stage: 'dialog',
    scenes: ['damaged'],
    named: 'reset.dialog',
    allowed: ['reset.dialog'],
    plant: style(
      `${DIALOG} [data-ov-part="frame"] { inline-size: 700px !important; max-inline-size: none !important; }`,
    ),
  },
  'tab-escape': {
    section: 'reset',
    stage: 'dialog',
    scenes: ['damaged'],
    named: 'reset.tab',
    allowed: ['reset.tab'],
    plant: async (page) =>
      page.evaluate(() =>
        document.addEventListener(
          'keydown',
          (event) => {
            if (event.key === 'Tab') {
              event.preventDefault();
              event.stopImmediatePropagation();
              document.activeElement.blur();
            }
          },
          true,
        ),
      ),
  },
  'gate-open': {
    section: 'reset',
    stage: 'typing',
    scenes: ['damaged'],
    named: 'reset.gate',
    allowed: ['reset.gate', 'reset.call', 'reset.result'],
    plant: async (page) =>
      page.evaluate(
        (dialog) =>
          document
            .querySelector(dialog)
            .querySelector('[data-ov-part="primary"]')
            .addEventListener('click', () => void window.__twin.client.reset(), true),
        DIALOG,
      ),
  },
  'reset-twice': {
    section: 'reset',
    stage: 'typing',
    scenes: ['damaged'],
    named: 'reset.call',
    allowed: ['reset.call'],
    plant: async (page) =>
      page.evaluate((dialog) => {
        const confirm = document.querySelector(dialog).querySelector('[data-ov-part="primary"]');
        confirm.addEventListener(
          'click',
          () => {
            if (confirm.getAttribute('aria-disabled') !== 'true') void window.__twin.client.reset();
          },
          true,
        );
      }, DIALOG),
  },
  'result-hidden': {
    section: 'reset',
    stage: 'result',
    scenes: ['damaged'],
    named: 'reset.result',
    allowed: ['reset.result'],
    plant: style('[data-cu-state="reset"] { display: none !important; }'),
  },
  'reset-chatty': {
    section: 'reset',
    stage: 'result',
    scenes: ['damaged'],
    named: 'reset.short',
    allowed: ['reset.short'],
    plant: async (page) =>
      stray(
        page,
        '[data-cu-state="reset"]',
        '<p>Every stored credential and binding of every plugin on this installation was erased, and you can enter them again where this installation has a keychain.</p>',
      ),
  },
});
Object.assign(CONTROLS, {
  'kind-cut': {
    section: 'scenes',
    scenes: ['filled'],
    named: 'layout.cut',
    allowed: ['layout.cut'],
    plant: style(
      '[data-cu-part="list"] td:nth-child(3) * { max-inline-size: 24px !important; overflow: hidden !important; display: inline-block !important; }',
    ),
  },
  'line-cut': {
    section: 'scenes',
    scenes: ['filled'],
    named: 'layout.cut',
    allowed: ['layout.cut'],
    plant: style(
      '[data-cu-part="detail"] [data-ov-part="list-rows"] [data-ov-part="detail"] { max-inline-size: 60px !important; }',
    ),
  },
  'id-wrap': {
    section: 'scenes',
    scenes: ['filled'],
    named: 'layout.id',
    allowed: ['layout.id'],
    plant: style(
      '[data-cu-part="detail"] dd [data-ov-shape] { display: none !important; } [data-cu-part="detail"] dd::after { content: "issue-ABCDEFGHIJABCDEFGHIJABCDEFGHIJABCDEFGHIJABCDEFGHIJABCDEFGHIJ"; overflow-wrap: anywhere; font-family: monospace; }',
    ),
  },
  'chain-hidden': {
    section: 'scenes',
    scenes: ['filled'],
    named: 'scene.chain',
    allowed: ['scene.chain'],
    plant: style('[data-cu-part="inputs"] { display: none !important; }'),
  },
  'refusal-hidden': {
    section: 'refusal',
    scenes: ['filled'],
    named: 'scene.refusal',
    allowed: ['scene.refusal'],
    plant: style('[data-cu-part="refusal"] { display: none !important; }'),
  },
  'delete-hidden': {
    section: 'delete',
    scenes: ['filled'],
    named: 'scene.delete',
    allowed: ['scene.delete'],
    plant: style('dialog[data-cu-part="delete-dialog"] { display: none !important; }'),
  },
  // The form that replaces a credential says what it asks for: a note that says every required field is entered again, where the fields that are no secret start from what the credential holds, has the person retype what is there.
  'replace-stale': {
    section: 'entry',
    scenes: ['filled'],
    named: 'scene.entry',
    allowed: ['scene.entry'],
    plant: async (page) =>
      page.evaluate(() => {
        const rewrite = () => {
          const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
          for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
            if (node.nodeValue?.includes('Enter the secrets again'))
              node.nodeValue = node.nodeValue.replace(
                'Enter the secrets again',
                'Enter every required field again',
              );
          }
        };
        new MutationObserver(rewrite).observe(document.body, {
          childList: true,
          subtree: true,
          characterData: true,
        });
      }),
  },
  'secret-shown': {
    section: 'entry',
    scenes: ['filled'],
    named: 'scene.entry',
    allowed: ['scene.entry'],
    plant: async (page) =>
      page.evaluate(() => {
        for (const input of document.querySelectorAll(
          'dialog[data-cu-part="entry"] input[type="password"]',
        ))
          input.type = 'text';
      }),
  },
  // The covered field of a key is the part's and holds bullets: one that holds the key's text has put the key in the page.
  'key-shown': {
    section: 'multiline',
    scenes: ['filled'],
    named: 'scene.multiline',
    allowed: ['scene.multiline'],
    plant: async (page) =>
      page.evaluate((text) => {
        const area = document.querySelector(
          'dialog[data-cu-part="entry"] textarea[data-ov-masked]',
        );
        if (area !== null) area.value = text;
      }, MULTILINE_KEY),
  },
  'key-narrow': {
    section: 'multiline',
    scenes: ['filled'],
    named: 'scene.multiline',
    allowed: ['scene.multiline'],
    plant: style(
      'dialog[data-cu-part="entry"] [data-ov-part="frame"] { inline-size: 440px !important; }',
    ),
  },
  // The sheet that Choose and the pencil open has the one name of Bind, as the action has one: a sheet that calls its button Change for a slot that holds a credential has two words for one thing.
  'change-named': {
    section: 'bind',
    scenes: ['filled'],
    named: 'scene.bind',
    allowed: ['scene.bind'],
    plant: async (page) =>
      page.evaluate(() => {
        const rewrite = () => {
          for (const dialog of document.querySelectorAll('dialog[data-cu-part="bind"]')) {
            const chooses = [...dialog.querySelectorAll('select')].some((select) =>
              /^Credential/.test((select.labels?.[0]?.textContent ?? '').trim()),
            );
            const primary = dialog.querySelector('[data-ov-part="primary"]');
            if (chooses && primary !== null && primary.textContent === 'Bind')
              primary.textContent = 'Change';
          }
        };
        new MutationObserver(rewrite).observe(document.body, {
          childList: true,
          subtree: true,
          characterData: true,
        });
      }),
  },
  // A bind that takes a slot off its credential says so before it does: a sheet that does not say what the slot holds has made the replacement silent.
  'holds-silent': {
    section: 'bind',
    scenes: ['filled'],
    named: 'scene.bind',
    allowed: ['scene.bind'],
    plant: style('[data-cu-part="holds"] { display: none !important; }'),
  },
  // A change that another window made under an open sheet is said and not made over: a sheet that does not say it has let the person revert it unknowing.
  'moved-silent': {
    section: 'bind',
    scenes: ['filled'],
    named: 'scene.bind',
    allowed: ['scene.bind'],
    plant: style('[data-cu-part="moved"] { display: none !important; }'),
  },
  // Now restarts the connection, and the sheet says so where it is chosen: one that draws no warning has hidden the cost.
  'now-silent': {
    section: 'bind',
    scenes: ['filled'],
    named: 'scene.bind',
    allowed: ['scene.bind'],
    plant: style('[data-cu-part="apply-warning"] { display: none !important; }'),
  },
  // A result that ends in a short confirmation leaves the list where it is: a window that takes the main area again has put back the panel that hid the list and the detail until the person pressed Done. The panel is planted when the first confirmation is drawn.
  'result-covers': {
    section: 'bind',
    scenes: ['filled'],
    named: 'confirm.stays',
    allowed: ['confirm.stays', 'scene.bind'],
    plant: async (page) =>
      page.evaluate(() => {
        new MutationObserver(() => {
          if (
            document.querySelector('[data-notices-part="toast"]') !== null &&
            document.querySelector('[data-cu-state="changed"]') === null
          ) {
            document
              .querySelector('[data-cu-part="list"]')
              ?.insertAdjacentHTML(
                'beforeend',
                '<div data-cu-part="state" data-cu-state="changed" data-cu-tone="info"><p>Bound</p></div>',
              );
          }
        }).observe(document.body, { childList: true, subtree: true });
      }),
  },
  // A result says how it ended in a toast of the window's notices: a window that draws none leaves a person with no word of what the host did.
  'toast-silent': {
    section: 'bind',
    scenes: ['filled'],
    named: 'confirm.toast',
    allowed: ['confirm.toast'],
    plant: style('[data-notices-part="toast"] { display: none !important; }'),
  },
  // An issuer the host does not serve is listed with why and cannot be chosen: a sheet that lets one be chosen has promised what the host will refuse.
  'unserved-open': {
    section: 'issued',
    scenes: ['filled'],
    named: 'scene.issued',
    allowed: ['scene.issued'],
    plant: async (page) =>
      page.evaluate(() => {
        const open = () => {
          for (const option of document.querySelectorAll(
            'dialog[data-cu-part="issued"] option[disabled]',
          ))
            option.removeAttribute('disabled');
        };
        new MutationObserver(open).observe(document.body, {
          subtree: true,
          childList: true,
          attributes: true,
          attributeFilter: ['disabled'],
        });
      }),
  },
  // What an issuer offers is what the recipe is made of: a sheet that does not draw it leaves the person nothing to choose.
  'candidates-hidden': {
    section: 'issued',
    scenes: ['filled'],
    named: 'scene.issued',
    allowed: ['scene.issued'],
    plant: style(
      'dialog[data-cu-part="issued"] [aria-label="Candidates"] { display: none !important; }',
    ),
  },
  // What the host would refuse is said here, before anything is sent, by the field it is in: a sheet that does not say it leaves the person to learn it from the host, by the name of a setting, for a character that cannot be seen.
  'invalid-silent': {
    section: 'issued',
    scenes: ['filled'],
    named: 'scene.issued',
    allowed: ['scene.issued'],
    plant: style(
      'dialog[data-cu-part="issued"] [data-ov-part="message"] { display: none !important; }',
    ),
  },
  // A slot nothing is bound to is chosen for from its detail: a detail with no Choose… leaves the person nowhere.
  'choose-hidden': {
    section: 'connections',
    scenes: ['filled'],
    named: 'scene.connections',
    allowed: ['scene.connections'],
    plant: style(
      '[data-cu-part="detail"] [data-cu-part="actions"] button { display: none !important; }',
    ),
  },
  // A connection's key is what the host is asked by and is drawn nowhere: one in an attribute is in the page.
  'key-drawn': {
    section: 'connections',
    scenes: ['filled'],
    named: 'scene.connections',
    allowed: ['scene.connections'],
    plant: async (page) =>
      page.evaluate(() =>
        document.querySelector('[data-cu-part="list"]').setAttribute('data-connection', 'staging'),
      ),
  },
  // Now is offered only for a connection that runs: the sheet that offers it for one that does not has made the restart a trap.
  'now-open': {
    section: 'bind',
    scenes: ['filled'],
    named: 'scene.bind',
    allowed: ['scene.bind'],
    plant: async (page) =>
      page.evaluate(() => {
        const open = () => {
          for (const radio of document.querySelectorAll(
            'dialog[data-cu-part="bind"] [role="radio"][aria-disabled="true"]',
          ))
            radio.removeAttribute('aria-disabled');
        };
        new MutationObserver(open).observe(document.body, {
          subtree: true,
          childList: true,
          attributes: true,
          attributeFilter: ['aria-disabled'],
        });
      }),
  },
});
const FOOTER_CELL = '[data-shell-part="railFooter"]';
Object.assign(CONTROLS, {
  'rail-floating': {
    section: 'rail',
    scenes: ['filled'],
    named: 'rail.pinned',
    allowed: ['rail.pinned'],
    plant: style('[data-shell-part="rail"] > :first-child { flex: 0 0 auto !important; }'),
  },
  'rail-narrow': {
    section: 'rail',
    scenes: ['filled'],
    named: 'rail.cell',
    allowed: ['rail.cell'],
    plant: style(`${FOOTER_CELL} { inline-size: 32px !important; }`),
  },
  'rail-no-tip': {
    section: 'rail',
    scenes: ['filled'],
    named: 'rail.tip',
    allowed: ['rail.tip'],
    plant: async (page) =>
      page.evaluate(
        (cell) => document.querySelector(cell).removeAttribute('data-ov-tip'),
        FOOTER_CELL,
      ),
  },
  'rail-no-current': {
    section: 'rail',
    scenes: ['filled'],
    named: 'rail.current',
    allowed: ['rail.current'],
    plant: async (page) =>
      page.evaluate(
        (cell) => document.querySelector(cell).removeAttribute('aria-current'),
        FOOTER_CELL,
      ),
  },
  'rail-no-stop': {
    section: 'rail',
    scenes: ['filled'],
    named: 'rail.keys',
    allowed: ['rail.keys'],
    plant: async (page) =>
      page.evaluate((cell) => {
        // The entry is drawn again once its count is there: the fault stays.
        const keep = () => {
          const entry = document.querySelector(cell);
          if (entry !== null && entry.tabIndex !== -1) entry.tabIndex = -1;
        };
        keep();
        new MutationObserver(keep).observe(document.body, {
          subtree: true,
          childList: true,
          attributes: true,
        });
      }, FOOTER_CELL),
  },
  // A rail entry that does nothing opens no tab, and it cannot take the page back to the credentials from the Connections side either: `rail.open` is what it is named for and `rail.back` follows from the same fault.
  'rail-dead': {
    section: 'rail',
    scenes: ['filled'],
    named: 'rail.open',
    allowed: ['rail.open', 'rail.back'],
    plant: async (page) =>
      page.evaluate(
        (cell) =>
          document
            .querySelector(cell)
            .addEventListener('click', (event) => event.stopImmediatePropagation(), true),
        FOOTER_CELL,
      ),
  },
  // The key that names the page takes it back to the credentials from the Connections side: one that does nothing there leaves the person on the side they went to.
  'rail-stays': {
    section: 'rail',
    scenes: ['filled'],
    named: 'rail.back',
    allowed: ['rail.back'],
    plant: async (page) =>
      page.evaluate(
        (cell) =>
          document.querySelector(cell).addEventListener(
            'click',
            (event) => {
              if (document.querySelector('[role="region"][aria-label="Connections"]') !== null)
                event.stopImmediatePropagation();
            },
            true,
          ),
        FOOTER_CELL,
      ),
  },
  // Where the host cannot serve a credential at all, the connections that use it say so: a page that leaves what they last said (Connected) has the person trust a credential that does not work.
  'used-connected': {
    section: 'issued',
    scenes: ['filled'],
    named: 'scene.used',
    allowed: ['scene.used'],
    plant: async (page) =>
      page.evaluate(() => {
        const rewrite = () => {
          const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
          for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
            if (node.nodeValue?.includes("Can't authenticate"))
              node.nodeValue = node.nodeValue.replace("Can't authenticate", 'Connected');
          }
        };
        new MutationObserver(rewrite).observe(document.body, {
          childList: true,
          subtree: true,
          characterData: true,
        });
      }),
  },
  // The lease's own state is said beside the connection's: a line that says only Connected under a recipe with no lease has the person believe the credential is in use.
  'used-bare': {
    section: 'issued',
    scenes: ['filled'],
    named: 'scene.used',
    allowed: ['scene.used'],
    plant: async (page) =>
      page.evaluate(() => {
        const rewrite = () => {
          const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
          for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
            if (node.nodeValue !== null && /Lease ended|No lease/.test(node.nodeValue))
              node.nodeValue = node.nodeValue.replace(/Lease ended|No lease/, '');
          }
        };
        new MutationObserver(rewrite).observe(document.body, {
          childList: true,
          subtree: true,
          characterData: true,
        });
      }),
  },
  // A lease that ended is not a credential that cannot authenticate: the issuer is asked again when the connection next needs one, and a page that says otherwise has made up a state the host never said.
  'used-invented': {
    section: 'issued',
    scenes: ['filled'],
    named: 'scene.used',
    allowed: ['scene.used'],
    plant: async (page) =>
      page.evaluate(() => {
        const rewrite = () => {
          const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
          for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
            if (node.nodeValue?.includes('Lease ended'))
              node.nodeValue = node.nodeValue.replace('Lease ended', "Can't authenticate");
          }
        };
        new MutationObserver(rewrite).observe(document.body, {
          childList: true,
          subtree: true,
          characterData: true,
        });
      }),
  },
  // The marks are what tells the plugins apart: with none drawn the Plugin column, the header of the detail and its facts are plain words again.
  'marks-hidden': {
    section: 'polish',
    named: 'scene.marks',
    allowed: ['scene.marks'],
    plant: style('[data-cu-part="plugin-mark"] { display: none !important; }'),
  },
  // The owner's screenshot: four buttons in a row with no space between them.
  'actions-touch': {
    section: 'polish',
    named: 'layout.actions',
    allowed: ['layout.actions'],
    plant: style('[data-cu-part="actions"] { gap: 0 !important; }'),
  },
  // Four buttons that do not fit one line, one to each line: Delete is left alone on its own, as a reviewer saw it.
  'actions-lonely': {
    section: 'polish',
    named: 'layout.actions',
    allowed: ['layout.actions'],
    plant: style('[data-cu-part="actions"] { grid-template-columns: minmax(0, 1fr) !important; }'),
  },
  // A page that says core.bearer/v1 where a person reads Bearer token, in the list, the detail and the type picker alike.
  'raw-type': {
    section: 'polish',
    named: 'scene.titles',
    allowed: ['scene.titles'],
    plant: reword('Bearer token', 'core.bearer/v1'),
  },
  'raw-label': {
    section: 'polish',
    named: 'scene.titles',
    allowed: ['scene.titles'],
    plant: reword('Access key ID', 'access_key_id'),
  },
  'secret-word': {
    section: 'polish',
    named: 'scene.titles',
    allowed: ['scene.titles'],
    plant: async (page) =>
      page.evaluate(() => {
        const add = () => {
          for (const title of document.querySelectorAll('[data-ov-part="title"]')) {
            if (
              title.querySelector('[role="img"]') !== null &&
              title.querySelector('[data-probe-word]') === null
            )
              title.insertAdjacentHTML('beforeend', '<span data-probe-word>secret</span>');
          }
        };
        new MutationObserver(add).observe(document.body, { childList: true, subtree: true });
        add();
      }),
  },
  // The plugin and type fields with no lane under them were 22 px shorter than the fields under them: the rows of the form did not keep one rhythm.
  'rows-uneven': {
    section: 'polish',
    named: 'layout.form',
    allowed: ['layout.form'],
    plant: style(
      'dialog[data-cu-part="entry"] [data-ov-layout]:has(input[type="password"]) { padding-bottom: 14px !important; }',
    ),
  },
  // A plugin may title its own type as it likes: with the words of the SDK's types gone from the rows of the Type list, its type titled AWS credentials reads exactly like the SDK's.
  'origin-hidden': {
    section: 'presented',
    named: 'scene.presented',
    allowed: ['scene.presented'],
    plant: reword('From Atlas Deploy', ''),
  },
  // A plugin says its slots by a title and a line: with the title gone from the Slot column, a person reads the name the host is asked by.
  'slot-raw': {
    section: 'presented',
    named: 'presented.slots',
    allowed: ['presented.slots'],
    plant: reword('API access', 'api'),
  },
  // An issuer says itself and its settings by the words its plugin declares: with its title gone from the list of issuers, a person reads its id.
  'issuer-raw': {
    section: 'presented',
    named: 'presented.issuer',
    allowed: ['presented.issuer'],
    plant: reword('Short-lived tokens', 'tokens'),
  },
  // A label is the words of a plugin and may be one long word: with the label's wrap taken away (what it was before the kit's label broke a long word), it runs out of its track and the sheet scrolls sideways.
  'label-nowrap': {
    section: 'longwords',
    named: 'longwords.issued',
    allowed: ['longwords.issued'],
    plant: style(
      'dialog[data-cu-part="issued"] label { overflow-wrap: normal !important; min-width: auto !important; }',
    ),
  },
  // A value that is not the shape its field says is warned of under the field once it has rested: with the warnings hidden, the form says nothing of a key that is not one.
  'format-silent': {
    section: 'entry',
    named: 'entry.format',
    allowed: ['entry.format', 'entry.gallery'],
    plant: style(
      'dialog[data-cu-part="entry"] [data-ov-part="lane"][data-ov-kind="warning"] { display: none !important; }',
    ),
  },
  // A kind that no running plugin takes says why it cannot be chosen, in place of its line: with the reason gone, the card is off and says nothing of why.
  'reason-hidden': {
    section: 'entry',
    named: 'entry.gallery',
    allowed: ['entry.gallery'],
    plant: reword('No running plugin takes this.', 'Unavailable'),
  },
  // The gallery is the SDK's categories, each a heading over its cards: with the headings gone, the cards are not in categories.
  'groups-hidden': {
    section: 'entry',
    named: 'entry.gallery',
    allowed: ['entry.gallery'],
    plant: style(
      'dialog[data-cu-part="entry"] [data-ov-part="group"] h3 { display: none !important; }',
    ),
  },
  // An issuer that its plugin gives no category is filed in the page's own group of issuers, and never in the category of a kind of what it makes: with that group's name changed to a kind's category, the issuers read as filed there.
  'issued-misfiled': {
    section: 'entry',
    named: 'entry.gallery',
    allowed: ['entry.gallery'],
    plant: reword('Issued', 'Cloud'),
  },
  // The leases of the issuers that revoke. A revocation the host cannot say is ended is information, never the healthy glyph: drawn as the healthy one, a lease that stays valid reads as settled.
  'revoke-green': {
    section: 'revocations',
    stage: 'card',
    named: 'revocations.card',
    allowed: ['revocations.card'],
    plant: async (page) =>
      page.evaluate(() =>
        document
          .querySelector('[data-cu-lease="unknown"] [data-ov-role]')
          ?.setAttribute('data-ov-role', 'healthy'),
      ),
  },
  // A lease that cannot be revoked says until when it stays valid, which is all a person can do with it: with the label gone, the line says that it failed and not for how long it matters.
  'until-hidden': {
    section: 'revocations',
    stage: 'card',
    named: 'revocations.card',
    allowed: ['revocations.card'],
    plant: reword('Valid until', ''),
  },
  // What is not revoked yet is said over the list: with the notice gone, nothing on the page says that a lease is owed (a lease of a credential that was deleted is on no row).
  'notice-hidden': {
    section: 'revocations',
    stage: 'notice',
    named: 'revocations.notice',
    allowed: ['revocations.notice', 'revocations.sheet'],
    plant: style('[data-cu-part="revocation-notice"] { display: none !important; }'),
  },
  // The notice stands over the list's own header, in the room of its own: taken out of the flow it covers the page's name and its commands.
  'notice-over': {
    section: 'revocations',
    stage: 'notice',
    named: 'layout.revocations',
    allowed: ['layout.revocations'],
    plant: style(
      '[data-cu-part="revocation-notice"] { position: absolute !important; inset-block-start: 12px !important; inset-inline: 12px !important; z-index: 5 !important; }',
    ),
  },
  // A lease of a credential that was deleted is on no row: the sheet is the one place that says it, by the label the host kept and that the credential is gone.
  'orphan-unnamed': {
    section: 'revocations',
    stage: 'sheet',
    named: 'revocations.sheet',
    allowed: ['revocations.sheet'],
    plant: reword(' \u00b7 Deleted credential', ''),
  },
  // What a delete does about the leases is said in the dialog that asks for it: with those words gone a person deletes the login that revokes a lease without being told it cannot be revoked after.
  'delete-silent': {
    section: 'revocations',
    stage: 'delete',
    named: 'revocations.dialogs',
    allowed: ['revocations.dialogs'],
    plant: style('[data-cu-part="delete-revocations"] { display: none !important; }'),
  },
  // The first credential is made where there is none: with New credential said otherwise, an empty store (and a store with no plugin, which keeps the same commands) offers none.
  'new-hidden': {
    section: 'scenes',
    named: 'scene.empty',
    allowed: ['scene.empty', 'scene.none'],
    plant: reword('New credential', 'Add'),
  },
});
if (CONTROL !== '' && CONTROLS[CONTROL] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(CONTROLS).join(', ')}`);

// ---------------------------------------------------------------------------------------------------------------------------
// What the scenes say. A word is a text the page must hold, or a pattern for the ones that count time (a lease that ends in 42 minutes says 41 or 42 a moment later).

const PANELS = {
  none: {
    state: 'plugins',
    tone: 'info',
    words: ['No credential plugins', 'Plugins that keep credentials appear here.'],
    buttons: [],
    header: ['New credential', 'New issued credential', 'Connections', 'Refresh Credentials'],
  },
  empty: {
    state: 'empty',
    tone: 'info',
    words: ['No credentials yet', 'Entered and issued credentials appear here.'],
    buttons: ['New credential'],
    header: ['New credential', 'New issued credential', 'Connections', 'Refresh Credentials'],
  },
  locked: {
    state: 'store',
    tone: 'warning',
    words: ['Keychain locked', 'Unlock it, then try again.'],
    buttons: ['Try again'],
    header: ['Refresh Credentials'],
  },
  nokeychain: {
    state: 'store',
    tone: 'info',
    words: ['No keychain', "This build can't keep credentials."],
    buttons: ['Reset store'],
    header: ['Refresh Credentials'],
  },
  damaged: {
    state: 'store',
    tone: 'error',
    words: ['Store damaged', "It can't be used until it is reset."],
    buttons: ['Reset store'],
    header: ['Refresh Credentials'],
  },
};
const ROWS = [
  ['ci-token', ['Atlas Deploy', 'Bearer token', 'Entered', 'Ready', '2 connections']],
  ['dev-login', ['Atlas Deploy', 'Username and password', 'Entered', 'Ready', 'Not used']],
  ['mesh client certificate', ['X.509 certificate', 'Entered', 'Needs attention', 'Not used']],
  ['deploy token', ['Issued', 'Active', /in 4[12]m/]],
  ['build token', ['Issued', 'Renewing', /in [67]m/]],
  ['nightly job', ['Issued', 'Idle']],
  ['preview token', ['Issued', 'Requesting']],
  ['vault login', ['Delta Vault', 'Entered', 'Needs attention', '3 recipes']],
  ['audit token', ['Issued', 'Expired', /[34]m ago/]],
  ['release token', ['Issued', 'Needs attention']],
  ['archive token', ['Issued', 'Issuer unavailable']],
  ['Unreadable credential', ['cr-record-unreadable', 'Unreadable']],
  ['Damaged credential', ['cr-record-damaged', 'Damaged', 'Sandbox']],
  ['Missing credential', ['cr-removed', 'Missing', 'Unlisted connection']],
  ['Damaged binding record', ['Damaged', 'Sandbox']],
  ['registry key', ['Borealis Registry', 'Main registry']],
];

/** The credentials of the filled store that the probe shows in the detail: an issued credential that reads a login, the login, one whose lease failed for want of the login, and one whose login is gone (it has a long Id). */
const DETAIL_PICKS = ['deploy token', 'vault login', 'preview token', 'release token'];
const CHAIN = {
  'deploy token': {
    sections: ['Lease', 'Inputs', 'Used by'],
    words: ['vault login', 'Needs attention', 'Input login', 'Production'],
    list: {
      name: 'Credentials this credential reads',
      items: ['vault login Needs attention \u00b7 Input login'],
    },
  },
  'vault login': {
    sections: ['Used by'],
    words: ['Its target rejected it. Replace it.'],
    list: {
      name: 'What uses this credential',
      items: [
        'build token Renewing \u00b7 Input login',
        'deploy token Active \u00b7 Input login',
        'preview token Requesting \u00b7 Input login',
      ],
    },
  },
  'preview token': {
    sections: ['Lease', 'Inputs'],
    words: ['\u201cvault login\u201d was rejected. Replace it.', "Input can't be used"],
  },
  'release token': {
    sections: ['Lease', 'Inputs'],
    words: [
      'Input \u201clogin\u201d was deleted. Make a new issued credential.',
      'Input deleted',
      'Missing credential',
    ],
  },
};

// ---------------------------------------------------------------------------------------------------------------------------
// Page side. Every function below is serialized into the page: it is self-contained and reads only its argument.

/** The boxes and the words of the page as it is now. */
const READ = () => {
  const rect = (el) => {
    if (el === null) return null;
    const box = el.getBoundingClientRect();
    return { x: box.x, y: box.y, w: box.width, h: box.height, r: box.right, b: box.bottom };
  };
  const text = (el) => (el === null ? '' : (el.innerText ?? '').replace(/\s+/g, ' ').trim());
  const scrolls = (el) => (el === null ? null : { sw: el.scrollWidth, cw: el.clientWidth });
  const page = document.querySelector('[data-cu-page]');
  const list = document.querySelector('[data-cu-part="list"]');
  const detail = document.querySelector('[data-cu-part="detail"]');
  const state = document.querySelector('[data-cu-part="state"]');
  const wide = [];
  for (const el of document.querySelectorAll('[data-cu-page] *')) {
    const box = el.getBoundingClientRect();
    if (box.width > 0 && box.right > window.innerWidth + 1)
      wide.push(
        el.tagName.toLowerCase() +
          (el.getAttribute('data-cu-part') ? `[${el.getAttribute('data-cu-part')}]` : ''),
      );
  }
  return {
    page: rect(page),
    list: rect(list),
    detail: rect(detail),
    listScroll: scrolls(list),
    detailScroll: scrolls(detail),
    doc: { sw: document.documentElement.scrollWidth, iw: window.innerWidth },
    wide: wide.slice(0, 5),
    state:
      state === null
        ? null
        : {
            box: rect(state),
            text: text(state),
            title: text(state.querySelector('[data-ov-part="title"]')),
            hint: text(state.querySelector('[data-ov-part="hint"]')),
            tone: state.getAttribute('data-cu-tone'),
            id: state.getAttribute('data-cu-state'),
            buttons: [...state.querySelectorAll('button')].map((button) => text(button)),
            glyph: state.querySelector('svg') !== null,
          },
    hasTable: document.querySelector('[role="region"][aria-label="Credentials"]') !== null,
    hasSearch: document.querySelector('[data-cu-page] input[type="search"]') !== null,
    title: text(document.querySelector('[data-cu-page] h1')),
    // The header's commands: every visible button of the page that is not in the panel (a panel scene has no list and no detail).
    header: [...document.querySelectorAll('[data-cu-page] button')]
      .filter(
        (button) => button.checkVisibility() && button.closest('[data-cu-part="state"]') === null,
      )
      .map((button) => button.getAttribute('aria-label') ?? text(button)),
    listText: text(list),
    detailText: text(detail),
    heading: text(detail === null ? null : detail.querySelector('h2')),
  };
};

/** Every row of the table, by scrolling it through (the table draws the rows in view): the label of the credential and the text of its cells. */
const ROWS_READ = async () => {
  const region = document.querySelector('[role="region"][aria-label="Credentials"]');
  if (region === null) return [];
  const frame = async () =>
    new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const scroller =
    [region, ...region.querySelectorAll('*')].find(
      (el) =>
        el.scrollHeight > el.clientHeight + 1 &&
        ['auto', 'scroll'].includes(getComputedStyle(el).overflowY),
    ) ?? region;
  const seen = new Map();
  // A word of the Kind and State columns that is cut with an ellipsis: the cell, or something in it, holds more than it shows.
  const cutIn = (row) =>
    [...row.querySelectorAll('td')]
      .slice(2, 4)
      .flatMap((cell) => [cell, ...cell.querySelectorAll('*')])
      .filter((el) => el.scrollWidth > el.clientWidth + 1)
      .map((el) => (el.textContent ?? '').trim().slice(0, 30));
  const take = () => {
    for (const row of region.querySelectorAll('tr')) {
      const label = row
        .querySelector('button[aria-label^="Show details of "]')
        ?.getAttribute('aria-label');
      if (label !== null && label !== undefined)
        seen.set(label.slice('Show details of '.length), {
          text: row.innerText.replace(/\s+/g, ' ').trim(),
          h: row.getBoundingClientRect().height,
          cut: cutIn(row),
        });
    }
  };
  scroller.scrollTop = 0;
  await frame();
  take();
  for (
    let step = 0;
    step < 60 && scroller.scrollTop + scroller.clientHeight < scroller.scrollHeight - 1;
    step += 1
  ) {
    scroller.scrollTop += Math.max(40, scroller.clientHeight - 60);
    await frame();
    take();
  }
  scroller.scrollTop = 0;
  await frame();
  return [...seen];
};

/** Shows the credential in the detail, by scrolling the table (it draws the rows in view) until the control that shows it is there. */
const SELECT = async (name) => {
  const region = document.querySelector('[role="region"][aria-label="Credentials"]');
  if (region === null) return false;
  const frame = async () =>
    new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const scroller =
    [region, ...region.querySelectorAll('*')].find(
      (el) =>
        el.scrollHeight > el.clientHeight + 1 &&
        ['auto', 'scroll'].includes(getComputedStyle(el).overflowY),
    ) ?? region;
  scroller.scrollTop = 0;
  for (let step = 0; step < 60; step += 1) {
    await frame();
    const button = region.querySelector(`button[aria-label="Show details of ${name}"]`);
    if (button !== null) {
      button.click();
      await frame();
      return true;
    }

    if (scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 1) break;
    scroller.scrollTop += Math.max(40, scroller.clientHeight - 60);
  }

  return false;
};

/** What the detail says now: its words, the lines of its lists that are cut (a name may be long, a state word and the Id may not be cut), and the box of the Id. The Id is cut in the middle by design: what it must not do is wrap. */
const DETAIL_READ = () => {
  const detail = document.querySelector('[data-cu-part="detail"]');
  if (detail === null) return null;
  const text = (el) => (el === null ? '' : (el.innerText ?? '').replace(/\s+/g, ' ').trim());
  const idCell =
    [...detail.querySelectorAll('dt')].find((dt) => dt.textContent === 'Id')?.nextElementSibling ??
    null;
  const lines = [...detail.querySelectorAll('[data-ov-part="list-rows"] [data-ov-part="detail"]')];
  return {
    heading: text(detail.querySelector('h2')),
    text: text(detail),
    sections: [...detail.querySelectorAll('h3')].map((heading) => text(heading)),
    idHeight: idCell === null ? 0 : idCell.getBoundingClientRect().height,
    cut: lines.filter((el) => el.scrollWidth > el.clientWidth + 1).map((el) => text(el)),
    lists: [...detail.querySelectorAll('[data-ov-part="list-rows"]')].map((list) => ({
      name: list.getAttribute('aria-label'),
      items: [...list.querySelectorAll('li')].map((item) => text(item)),
    })),
  };
};

// ---------------------------------------------------------------------------------------------------------------------------

/** The plugins of the fixture that have an image, which the host serves from the plugin's own icon: a file beside the build, at the address the fixture gives (credentials-fixture.tsx). The second belongs to a plugin that is only a backend: the window's plugin store lists nothing of it. */
const ATLAS_ICON = {
  file: 'shell/probes/atlas-icon.svg',
  svg: '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><circle cx="12" cy="12" r="11" fill="#2bb3a3"/><path d="M6.5 16.5 12 6.5l5.5 10z" fill="#ffffff"/></svg>',
};

/** The fixture, built with the repository's own Vite configuration (credentials-build.mjs). BUILD_CACHE: build once into `<dir>/credentials-fixture/production` and read it afterwards. */
function buildFixture() {
  const dist =
    process.env.FIXTURE_DIST !== undefined && process.env.FIXTURE_DIST !== ''
      ? process.env.FIXTURE_DIST
      : sharedBuild({
          kind: 'credentials-fixture',
          mode: 'production',
          build: (out, env) =>
            execFileSync('node', [path.join(here, 'credentials-build.mjs'), out], {
              cwd: repo,
              env,
              stdio: 'pipe',
            }),
        });
  mkdirSync(path.dirname(path.join(dist, ATLAS_ICON.file)), { recursive: true });
  writeFileSync(path.join(dist, ATLAS_ICON.file), ATLAS_ICON.svg);
  writeFileSync(path.join(dist, VAULT_ICON.file), VAULT_ICON.svg);
  return dist;
}

const VAULT_ICON = {
  file: 'shell/probes/vault-icon.svg',
  svg: '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><rect x="2" y="3" width="20" height="18" rx="3" fill="#7b61ff"/><circle cx="12" cy="12" r="5" fill="#ffffff"/></svg>',
};

const fixtureUrl = (origin, scene, query = '', hash = '#/host/credentials') =>
  `${origin}/shell/probes/credentials-fixture.html?scene=${scene}${query}${hash}`;

/** The service's calls, as `name:plugin:connection`. */
/**
 * What the PAGE asked of the service: the window's rail badge reads the status, the host's credentials in one call, the journal of the revoked leases and the bindings of the plugins whenever the host says something moved, whatever page is on screen
 * (`railBadge.ts`). The reads that name the host's credentials or bindings, and the status and the journal beside the credentials, are the badge's and not counted. The page's own rules (no listener and no read while it is off the screen, one read of what moved) are about the rest.
 */
const withoutBadge = (calls) =>
  calls.filter(
    (call, at) =>
      !(
        call.startsWith('allCredentials:') ||
        call.startsWith('allBindings:') ||
        (call.startsWith('status:') && calls[at + 1]?.startsWith('allCredentials:')) ||
        (call.startsWith('revocations:') && calls[at - 1]?.startsWith('allCredentials:'))
      ),
  );
const pageCallsOf = async (page) => withoutBadge(await callsOf(page));
const callsOf = async (page) =>
  page.evaluate(() =>
    window.__twin.calls.map((call) =>
      [call.name, call.plugin ?? '', call.connection ?? ''].join(':'),
    ),
  );

/** Waits until the page has read what it reads when it is shown: the calls stop coming and none is pending, as far as the window's own frames go. */
async function quiet(page) {
  let last = -1;
  for (let turn = 0; turn < 60; turn += 1) {
    const [count, pending] = await page.evaluate(() => [
      window.__twin.calls.length,
      window.__twin.pending(),
    ]);
    if (count === last && pending === 0 && count > 0) break;
    last = count;
    await sleep(120);
  }
  await sleep(250);
}

async function scenePage(browser, origin, viewport, scene, { query = '', settled = true } = {}) {
  const opened = await open(browser, fixtureUrl(origin, scene, query), viewport, {
    waitFor: '[data-cu-page]',
  });
  await awaitFonts(opened.page);
  if (settled) await quiet(opened.page);
  return opened;
}

const near = (value, want, tolerance = 1) => Math.abs(value - want) <= tolerance;
const holds = (text, word) => (word instanceof RegExp ? word.test(text) : text.includes(word));

/** A reporter for one run: the failures of it, by assertion name, minus the ones ASSERTION_OFF removes. */
function reporter(where) {
  const out = [];
  return {
    out,
    fail: (name, text) => {
      const line = `${name} [${where}]: ${text}`;
      if (OFF === undefined || !OFF.test(line)) out.push(line);
    },
  };
}

// ---------------------------------------------------------------------------------------------------------------------------
// The sections. Each returns the failures of one engine at one viewport; `plant` is the control's change to the loaded page, applied right before the page is read.

async function scenesSection(
  browser,
  engine,
  viewportName,
  viewport,
  origin,
  plant,
  scenes,
  report,
) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  for (const scene of scenes) {
    const opened = await scenePage(browser, origin, viewport, scene);
    const { page, context, errors } = opened;
    try {
      for (const error of errors) fail('page.error', `${scene}: ${error}`);
      if (plant !== undefined) await plant(page);
      const view = await page.evaluate(READ);
      const rows = scene === 'filled' ? await page.evaluate(ROWS_READ) : [];
      if (DUMP)
        console.log(
          `\n== ${scene} ${engine} ${viewportName}\n${JSON.stringify({ ...view, listText: view.listText.slice(0, 600), detailText: view.detailText.slice(0, 500), rows }, null, 1)}`,
        );
      report[scene] = { view, rows };
      if (SHOTS !== '') {
        mkdirSync(SHOTS, { recursive: true });
        await page.mouse.move(1, 1);
        await page.screenshot({ path: path.join(SHOTS, `${scene}-${engine}-${viewportName}.png`) });
      }
      // The boxes.
      const { page: P, list: L, detail: D, state: S } = view;
      const panelScene = PANELS[scene] !== undefined;
      if (
        view.doc.sw > view.doc.iw + 1 ||
        (view.listScroll !== null && view.listScroll.sw > view.listScroll.cw + 1) ||
        (view.detailScroll !== null && view.detailScroll.sw > view.detailScroll.cw + 1) ||
        view.wide.length > 0
      ) {
        fail(
          'layout.overflow',
          `${scene}: the window is ${view.doc.iw} px wide and scrolls ${view.doc.sw}, the list scrolls ${view.listScroll?.sw} of ${view.listScroll?.cw}, the detail ${view.detailScroll?.sw} of ${view.detailScroll?.cw}, wider than the window: ${view.wide.join(', ')}`,
        );
      }
      // The words are few: the header is the page's name, and a panel is a title and one short line.
      if (view.title !== 'Credentials' || (S !== null && S.text.length > 80))
        fail(
          'text.short',
          `${scene}: the header says "${view.title}" (wanted Credentials and nothing more)${S === null ? '' : `, the panel says ${S.text.length} characters: "${S.text.slice(0, 120)}" (wanted 80 at most)`}`,
        );
      if (panelScene) {
        // A state with no list to draw: the panel takes the place of the list, in the middle of its island.
        if (view.hasTable || view.hasSearch || D !== null)
          fail(
            'layout.panel',
            `${scene}: a table (${String(view.hasTable)}), a search field (${String(view.hasSearch)}) or a detail (${String(D !== null)}) is drawn with the panel (wanted none)`,
          );
        // A panel that is not drawn has no middle: the scene's own assertion says so.
        if (S !== null && S.box !== null && S.box.w > 0 && L !== null) {
          const across = Math.abs(S.box.x + S.box.w / 2 - (L.x + L.w / 2));
          const down = (S.box.y + S.box.h / 2 - L.y) / L.h;
          if (across > 3 || down < 0.3 || down > 0.7)
            fail(
              'layout.centre',
              `${scene}: the panel is ${Math.round(across)} px from the middle of its island and ${Math.round(down * 100)} percent of the way down (wanted 3 px at most, and between 30 and 70 percent)`,
            );
        }
        const want = PANELS[scene];
        const seen = S !== null && S.box !== null && S.box.w >= 120 && S.box.h >= 60;
        const missing =
          S === null ? want.words : want.words.filter((word) => !S.text.includes(word));
        const buttons = S === null ? [] : S.buttons;
        // A command that cannot be used says why in what its button reads, after its name.
        const header = view.header ?? [];
        const headerFits =
          header.length === want.header.length &&
          want.header.every((name, at) => header[at].startsWith(name));
        if (
          !seen ||
          S.id !== want.state ||
          S.tone !== want.tone ||
          !S.glyph ||
          JSON.stringify(buttons) !== JSON.stringify(want.buttons) ||
          !headerFits ||
          missing.length > 0
        ) {
          fail(
            `scene.${scene}`,
            `panel ${S === null ? 'not drawn' : `${seen ? '' : 'not in view (it has no box of 120 x 60 px); '}${S.id} (wanted ${want.state}), tone ${S.tone} (wanted ${want.tone}), glyph ${String(S.glyph)}, buttons ${JSON.stringify(buttons)} (wanted ${JSON.stringify(want.buttons)}), header ${JSON.stringify(header)} (wanted ${JSON.stringify(want.header)})`}; missing ${JSON.stringify(missing)}`,
          );
        }
      } else {
        if (P === null || L === null || D === null) {
          fail(
            'layout.panes',
            `${scene}: the page, its list or its detail is not drawn (page ${String(P !== null)}, list ${String(L !== null)}, detail ${String(D !== null)})`,
          );
        } else {
          if (!near(D.w, 360))
            fail('layout.detail', `${scene}: the detail is ${D.w} px wide, wanted 360`);
          const gap = D.x - L.r;
          // Two panes of one sheet: they touch, and the line at the detail's start parts them.
          if (!near(gap, 0) || !near(L.h, D.h) || !near(L.h, P.h) || L.h < 300)
            fail(
              'layout.panes',
              `${scene}: the gap between the list and the detail is ${gap} px (wanted 0), the list is ${L.h} px tall, the detail ${D.h}, the page ${P.h} (wanted equal and 300 or more)`,
            );
        }
        const byLabel = new Map(rows);
        const lacks = [];
        const heights = rows.map(([, row]) => row.h);
        if (heights.length > 0 && Math.max(...heights) - Math.min(...heights) > 1)
          fail(
            'layout.rows',
            `the rows are ${Math.min(...heights)} to ${Math.max(...heights)} px tall (wanted one height): ${rows
              .filter(([, row]) => row.h > Math.min(...heights) + 1)
              .map(([label]) => label)
              .join(', ')}`,
          );
        for (const [label, words] of ROWS) {
          const text = byLabel.get(label)?.text;
          if (text === undefined) lacks.push(`${label}: no row`);
          else {
            const missing = words.filter((word) => !holds(text, word));
            if (missing.length > 0)
              lacks.push(
                `${label}: lacks ${missing.map(String).join(', ')} (the row says "${text}")`,
              );
          }
        }
        if (rows.length !== ROWS.length) lacks.push(`${rows.length} rows, wanted ${ROWS.length}`);
        if (S !== null) lacks.push('a panel is drawn over a store that can be used');
        if (
          view.heading !== 'archive token' ||
          !view.detailText.includes('Lease') ||
          !view.listText.includes('16 Credentials')
        )
          lacks.push(
            `the detail shows "${view.heading}" (wanted archive token, with its Lease) and the list says "${view.listText.slice(-60)}" (wanted 16 Credentials)`,
          );
        if (lacks.length > 0) fail(`scene.${scene}`, lacks.join('; '));
        // Nothing a person reads is cut: the Kind and State words of every row, and the state lines of the detail's lists, say all of themselves (a long name may be cut, a word may not).
        const cutRows = rows
          .filter(([, row]) => row.cut.length > 0)
          .map(([label, row]) => `${label}: ${row.cut.join(', ')}`);
        const details = {};
        for (const name of DETAIL_PICKS) {
          if (!(await page.evaluate(SELECT, name)))
            fail('scene.chain', `${scene}: no row "${name}" to show in the detail`);
          await sleep(150);
          details[name] = await page.evaluate(DETAIL_READ);
        }
        report[scene].details = details;
        const cutLines = Object.entries(details)
          .filter(([, detail]) => detail !== null && detail.cut.length > 0)
          .map(([name, detail]) => `${name}: ${detail.cut.join(', ')}`);
        if (cutRows.length > 0 || cutLines.length > 0)
          fail(
            'layout.cut',
            `${scene}: words are cut with an ellipsis in the Kind and State columns (${cutRows.join('; ') || 'none'}) or in the detail's lists (${cutLines.join('; ') || 'none'}) (wanted none)`,
          );
        // The Id is one line, cut in its middle where it is long, and never wrapped over two.
        const wrapped = Object.entries(details)
          .filter(([, detail]) => detail !== null && detail.idHeight > 24)
          .map(([name, detail]) => `${name}: ${detail.idHeight} px`);
        if (wrapped.length > 0)
          fail(
            'layout.id',
            `${scene}: the Id takes more than one line of the detail (${wrapped.join('; ')}) (wanted 24 px at most)`,
          );
        // The chain: a credential shows the credentials it reads, a credential shows the credentials that read it, and a failure of an input says which input and what helps, never Unknown.
        const chain = [];
        for (const [name, { sections, words, list }] of Object.entries(CHAIN)) {
          const detail = details[name];
          if (detail === undefined || detail === null) continue;
          const lacking = [
            ...words.filter((word) => !detail.text.includes(word)),
            ...sections
              .filter((section) => !detail.sections.includes(section))
              .map((section) => `section ${section}`),
          ];
          if (
            list !== undefined &&
            JSON.stringify(detail.lists.find((entry) => entry.name === list.name)?.items) !==
              JSON.stringify(list.items)
          )
            lacking.push(
              `list ${list.name} (${JSON.stringify(detail.lists.find((entry) => entry.name === list.name)?.items)})`,
            );
          if (/unknown/i.test(detail.text)) lacking.push('no word says Unknown');
          if (lacking.length > 0) chain.push(`${name}: lacks ${lacking.join(', ')}`);
        }
        if (chain.length > 0) fail('scene.chain', `${scene}: ${chain.join('; ')}`);
      }
    } finally {
      await context.close();
    }
  }
  return out;
}

async function axeOf(page, axe) {
  if (!(await page.evaluate(() => window.axe !== undefined)))
    await page.addScriptTag({ content: axe });
  return page.evaluate(async () => {
    const root = document.querySelector('[data-cu-page]');
    const result = await window.axe.run(root, { resultTypes: ['violations'] });
    return result.violations.map((violation) => ({
      id: violation.id,
      impact: violation.impact,
      nodes: violation.nodes.length,
      first: violation.nodes[0]?.html.slice(0, 140),
    }));
  });
}

async function a11ySection(browser, engine, viewportName, viewport, origin, plant, scenes, axe) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  for (const scene of scenes) {
    const { page, context } = await scenePage(browser, origin, viewport, scene);
    try {
      if (plant !== undefined) await plant(page);
      const violations = await axeOf(page, axe);
      if (violations.length > 0)
        fail(
          'a11y.axe',
          `${scene}: ${violations.map((violation) => `${violation.id} (${violation.impact}, ${violation.nodes} nodes, first ${violation.first})`).join('; ')}`,
        );
    } finally {
      await context.close();
    }
  }
  return out;
}

/** The name of what holds the focus: the label of a control, or its words; a row of the table by the command that opens it. */
const focusedName = async (page) =>
  page.evaluate(() =>
    (
      document.activeElement?.getAttribute('aria-label') ??
      (document.activeElement?.matches('tbody > tr')
        ? `Row: ${document.activeElement.querySelector('button[aria-label^="Show details of"]')?.getAttribute('aria-label')}`
        : document.activeElement?.textContent) ??
      ''
    )
      .replace(/\s+/g, ' ')
      .trim()
      .slice(0, 60),
  );

async function keyboardSection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context } = await scenePage(browser, origin, viewport, 'filled');
  try {
    if (plant !== undefined) await plant(page);
    await page.evaluate(() => {
      const button = [...document.querySelectorAll('[data-cu-page] button')].find(
        (candidate) => candidate.getAttribute('aria-label') === 'Refresh Credentials',
      );
      button.focus();
    });
    const stops = [await focusedName(page)];
    for (
      let press = 0;
      // The table is one Tab stop, on its row (the arrows move the choice): the button in the row is none.
      press < 30 && !stops[stops.length - 1].startsWith('Row: ');
      press += 1
    ) {
      await page.keyboard.press(TAB(engine));
      stops.push(await focusedName(page));
    }
    // And the next press leaves the table.
    await page.keyboard.press(TAB(engine));
    if (await page.evaluate(() => document.activeElement?.closest('tbody') != null))
      stops.push(`in the table: ${await focusedName(page)}`);
    const want = [
      'Refresh Credentials',
      'Search Credentials',
      'Add filter',
      'Credentials',
      'Name',
      'Plugin',
      'Kind',
      'State',
      'Used by',
      'Updated',
      'Row: Show details of archive token',
    ];
    if (JSON.stringify(stops) !== JSON.stringify(want))
      fail(
        'keyboard.order',
        `Tab from Refresh reached ${JSON.stringify(stops)}, wanted ${JSON.stringify(want)}`,
      );
    await page.locator('button[aria-label="Show details of dev-login"]').focus();
    await page.keyboard.press('Enter');
    await sleep(150);
    const heading = await page.evaluate(
      () => document.querySelector('[data-cu-part="detail"] h2')?.textContent ?? '',
    );
    if (heading.trim() !== 'dev-login')
      fail(
        'keyboard.order',
        `Enter on the control of dev-login put "${heading.trim()}" in the detail`,
      );
  } finally {
    await context.close();
  }
  return out;
}

async function idleSection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context } = await scenePage(browser, origin, viewport, 'filled');
  try {
    const listening = async () => page.evaluate(() => window.__twin.listeners());
    const count = async () => (await pageCallsOf(page)).length;
    const on = await listening();
    if (on.events !== 2 || on.inventory !== 1 || on.reconnect !== 2)
      fail(
        'idle.listeners',
        `on screen the service has ${JSON.stringify(on)}, wanted the page's and the rail badge's listeners of its events and of the connection coming back, and one of the inventory`,
      );
    if (plant !== undefined) await plant(page);
    const first = await count();
    await sleep(IDLE_MS);
    const second = await count();
    if (second !== first)
      fail(
        'idle.calls',
        `${second - first} calls in ${IDLE_MS} ms of an idle page (${(await pageCallsOf(page)).slice(first).join(', ')}), wanted none`,
      );
    await page.evaluate(() => {
      window.dispatchEvent(new Event('focus'));
      window.dispatchEvent(new Event('blur'));
      window.dispatchEvent(new Event('online'));
      // The window becomes hidden: a hidden window is told nothing and reads nothing.
      Object.defineProperty(document, 'visibilityState', {
        configurable: true,
        get: () => 'hidden',
      });
      document.dispatchEvent(new Event('visibilitychange'));
      window.focus();
    });
    await sleep(500);
    const third = await count();
    if (third !== second)
      fail(
        'idle.focus',
        `${third - second} calls after focus, blur and online events and the window becoming hidden (${(await pageCallsOf(page)).slice(second).join(', ')}), wanted none`,
      );
    // The window is shown again after it was hidden: what the host said meanwhile may never have been heard, so the page reads once what it reads when it is shown but the list of plugins (the status, then each plugin's credentials and bindings), however many times the window says so, and nothing else.
    await page.evaluate(() => {
      Reflect.deleteProperty(document, 'visibilityState');
      document.dispatchEvent(new Event('visibilitychange'));
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await sleep(900);
    const shownAgain = (await pageCallsOf(page)).slice(third);
    const kinds = shownAgain.map((call) => call.split(':')[0]);
    const listed = shownAgain.filter((call) => call.startsWith('credentials:'));
    if (
      kinds.filter((kind) => kind === 'status').length !== 1 ||
      kinds.filter((kind) => kind === 'revocations').length !== 1 ||
      listed.length === 0 ||
      new Set(listed).size !== listed.length ||
      kinds.some((kind) => !['status', 'credentials', 'bindings', 'revocations'].includes(kind))
    )
      fail(
        'idle.visible',
        `shown again after it was hidden the page made ${shownAgain.length} calls (${shownAgain.join(', ')}), wanted one read: the status once, each plugin's credentials once, their bindings, and the leases that are revoked once`,
      );
    // The page goes off the screen: another page of the window takes the tab.
    await page.evaluate(() => {
      window.location.hash = '#/host/blank';
    });
    await page.waitForSelector('[data-fixture="blank"]');
    await sleep(300);
    const away = await listening();
    if (away.events !== 1 || away.inventory !== 0 || away.reconnect !== 1)
      fail(
        'idle.hidden',
        `off the screen the service has ${JSON.stringify(away)}, wanted only the rail badge's listeners of the events and of the connection coming back`,
      );
    const before = await count();
    await page.evaluate(() => {
      window.__twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
      window.__twin.emit({ kind: 'reset' });
      window.__twin.emitInventory();
    });
    await sleep(600);
    const after = await count();
    if (after !== before)
      fail(
        'idle.hidden',
        `${after - before} calls for what the host said while the page was off the screen (${(await pageCallsOf(page)).slice(before).join(', ')}), wanted none`,
      );
    await page.evaluate(() => {
      window.location.hash = '#/host/credentials';
    });
    await page.waitForSelector('[data-cu-page]');
    await quiet(page);
    const back = await listening();
    const reread = (await count()) - after;
    if (back.events !== 2 || back.inventory !== 1 || back.reconnect !== 2 || reread === 0)
      fail(
        'idle.shown',
        `shown again the service has ${JSON.stringify(back)} and ${reread} calls were made (wanted the page's listeners again and a read)`,
      );
  } finally {
    await context.close();
  }
  return out;
}

/** The reset dialog as it is now: its frame, its words, where the focus is, and whether Reset is off. */
const READ_DIALOG = (selector) => {
  const dialog = document.querySelector(selector);
  if (dialog === null) return null;
  const box = (el) => {
    if (el === null) return null;
    const rect = el.getBoundingClientRect();
    return { x: rect.x, y: rect.y, w: rect.width, h: rect.height, r: rect.right, b: rect.bottom };
  };
  const text = (el) => (el === null ? '' : (el.innerText ?? '').replace(/\s+/g, ' ').trim());
  const field = dialog.querySelector('input');
  const buttons = [...dialog.querySelectorAll('button')];
  const confirm = dialog.querySelector('[data-ov-part="primary"]');
  const active = document.activeElement;
  return {
    open: dialog.open === true,
    frame: box(dialog.querySelector('[data-ov-part="frame"]')),
    iw: window.innerWidth,
    ih: window.innerHeight,
    title: text(dialog.querySelector('[data-ov-part="title"]')),
    message: text(dialog.querySelector('[data-ov-part="message"]')),
    text: text(dialog),
    fieldName: field === null ? '' : (field.labels?.[0]?.textContent ?? '').trim(),
    fieldValue: field === null ? null : field.value,
    fieldFocused: field !== null && active === field,
    confirm:
      confirm === undefined ? null : { off: confirm.getAttribute('aria-disabled') === 'true' },
    buttons: buttons.map((button) =>
      (
        button.getAttribute('aria-label') ?? (button === confirm ? 'Reset' : button.textContent)
      ).trim(),
    ),
    inside: dialog.contains(active),
    active: (active?.getAttribute?.('aria-label') ?? active?.textContent ?? active?.tagName ?? '')
      .replace(/\s+/g, ' ')
      .trim()
      .slice(0, 40),
  };
};

/** The panel in the main area, if any, and what is around it. */
const READ_PANEL = () => {
  const state = document.querySelector('[data-cu-part="state"]');
  const list = document.querySelector('[data-cu-part="list"]');
  const rect = (el) => {
    if (el === null) return null;
    const box = el.getBoundingClientRect();
    return { x: box.x, y: box.y, w: box.width, h: box.height };
  };
  return {
    id: state?.getAttribute('data-cu-state') ?? null,
    tone: state?.getAttribute('data-cu-tone') ?? null,
    text: (state?.innerText ?? '').replace(/\s+/g, ' ').trim(),
    buttons:
      state === null
        ? []
        : [...state.querySelectorAll('button')].map((button) => button.textContent.trim()),
    box: rect(state),
    list: rect(list),
    hasTable: document.querySelector('[role="region"][aria-label="Credentials"]') !== null,
    hasDetail: document.querySelector('[data-cu-part="detail"]') !== null,
    title: (document.querySelector('[data-cu-page] h1')?.innerText ?? '').trim(),
    resetButtons: [...document.querySelectorAll('[data-cu-page] button')]
      .filter((button) =>
        /reset/i.test(`${button.textContent} ${button.getAttribute('aria-label') ?? ''}`),
      )
      .map((button) => button.textContent.trim()),
  };
};

const STAGE = CONTROLS[CONTROL]?.stage;
const REFUSAL = JSON.stringify({
  type: 'omniview:credential/store-unavailable',
  code: 'CREDENTIAL_STORE_IO',
  title: 'Credential store unavailable',
  status: 424,
  detail: 'Omniview could not read or write the credential store.',
});

/** The calls of the service that are a reset, and the names of the calls made after the `from`th. */
const resetsOf = async (page) =>
  (await callsOf(page)).filter((call) => call.startsWith('reset:')).length;
const sinceReset = async (page) => {
  const calls = await callsOf(page);
  return calls
    .slice(calls.findIndex((call) => call.startsWith('reset:')) + 1)
    .map((call) => call.split(':')[0]);
};

async function resetSection(browser, engine, viewportName, viewport, origin, plant, flows) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const shot = async (page, name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const arrives = async (page, selector) =>
    page.waitForSelector(selector, { timeout: 4000 }).then(
      () => true,
      () => false,
    );
  for (const flow of flows) {
    const scene = flow === 'damaged-failed' ? 'damaged' : flow;
    const { page, context, errors } = await scenePage(browser, origin, viewport, scene);
    const at = async (stage) => {
      if (plant !== undefined && STAGE === stage) await plant(page);
    };
    try {
      for (const error of errors) fail('page.error', `${flow}: ${error}`);
      await at('offer');
      const offered = await page.evaluate(READ_PANEL);
      const wantsReset = flow === 'nokeychain' || scene === 'damaged';
      if (
        JSON.stringify(offered.resetButtons) !== JSON.stringify(wantsReset ? ['Reset store'] : [])
      )
        fail(
          'reset.offer',
          `${flow}: the page has the reset buttons ${JSON.stringify(offered.resetButtons)}, wanted ${JSON.stringify(wantsReset ? ['Reset store'] : [])}`,
        );
      if (!wantsReset) continue;
      const opener = page.locator('[data-cu-state] button', { hasText: 'Reset store' });
      const openDialog = async () => {
        await opener.click();
        return arrives(page, `${DIALOG}[open]`);
      };
      if (!(await openDialog())) {
        fail('reset.dialog', `${flow}: the dialog is not open after Reset store was pressed`);
        continue;
      }

      // The dialog.
      await at('dialog');
      const dialog = await page.evaluate(READ_DIALOG, DIALOG);
      const F = dialog.frame;
      const MESSAGE =
        'Erases every stored credential and binding of every plugin on this installation.';
      if (
        !dialog.open ||
        F === null ||
        !near(F.w, 440) ||
        F.x < -1 ||
        F.y < -1 ||
        F.r > dialog.iw + 1 ||
        F.b > dialog.ih + 1 ||
        dialog.title !== 'Reset credential store' ||
        dialog.message !== MESSAGE ||
        dialog.fieldName !== `Type ${PHRASE} to confirm` ||
        dialog.fieldValue !== '' ||
        !dialog.fieldFocused ||
        dialog.confirm === null ||
        !dialog.confirm.off
      ) {
        fail(
          'reset.dialog',
          `${flow}: ${JSON.stringify({ open: dialog.open, frame: F, window: [dialog.iw, dialog.ih], title: dialog.title, message: dialog.message, field: dialog.fieldName, value: dialog.fieldValue, fieldFocused: dialog.fieldFocused, confirm: dialog.confirm })} (wanted open, 440 px wide and in the window, the title Reset credential store, the one line of what it erases, the field "Type ${PHRASE} to confirm" empty and focused, Reset off)`,
        );
      }
      if (dialog.text.length > 240)
        fail(
          'reset.short',
          `${flow}: the dialog says ${dialog.text.length} characters: "${dialog.text}" (wanted 240 at most)`,
        );
      if (flow === 'damaged') await shot(page, 'reset-dialog');
      if (DUMP)
        console.log(
          `\n== reset dialog ${flow} ${engine} ${viewportName}\n${JSON.stringify(dialog, null, 1)}`,
        );

      // Tab goes round and the focus never leaves.
      const stops = dialog.buttons.length + 1;
      const forward = [];
      for (let press = 0; press <= stops; press += 1) {
        await page.keyboard.press(TAB(engine));
        const now = await page.evaluate(READ_DIALOG, DIALOG);
        forward.push(now.inside ? now.active : `OUT:${now.active}`);
      }
      await page.locator(`${DIALOG} input`).focus();
      const back = [];
      for (let press = 0; press <= stops; press += 1) {
        await page.keyboard.press(`Shift+${TAB(engine)}`);
        const now = await page.evaluate(READ_DIALOG, DIALOG);
        back.push(now.inside ? now.active : `OUT:${now.active}`);
      }
      const forwardStops = new Set(forward);
      if (
        forward.length !== stops + 1 ||
        forward[forward.length - 1] !== forward[0] ||
        forwardStops.size !== stops ||
        [...forwardStops, ...back].some((name) => name.startsWith('OUT:')) ||
        back[back.length - 1] !== back[0]
      ) {
        fail(
          'reset.tab',
          `${flow}: Tab from the field went to ${JSON.stringify(forward)} (wanted every one of the ${stops} controls of the dialog once and then the first again, never out of it), Shift+Tab to ${JSON.stringify(back)}`,
        );
      }

      // Escape leaves without a call, and the focus is back where it was.
      await page.locator(`${DIALOG} input`).focus();
      await page.keyboard.press('Escape');
      await sleep(250);
      const gone = (await page.evaluate(READ_DIALOG, DIALOG)) === null;
      const refocused = await page.evaluate(() =>
        (document.activeElement?.textContent ?? '').trim(),
      );
      if (!gone || refocused !== 'Reset store' || (await resetsOf(page)) !== 0)
        fail(
          'reset.focus',
          `${flow}: after Escape the dialog is ${gone ? 'gone' : 'still open'}, the focus is on "${refocused}" (wanted Reset store), ${await resetsOf(page)} resets were asked of the host (wanted none)`,
        );
      if (!(await openDialog())) {
        fail('reset.focus', `${flow}: the dialog did not open again`);
        continue;
      }

      // A wrong phrase keeps Reset off, whatever presses it.
      const field = page.locator(`${DIALOG} input`);
      const confirm = page.locator(`${DIALOG} [data-ov-part="primary"]`);
      await at('typing');
      const reopened = await page.evaluate(READ_DIALOG, DIALOG);
      if (reopened.fieldValue !== '')
        fail(
          'reset.focus',
          `${flow}: opened again the field says "${reopened.fieldValue}" (wanted it empty)`,
        );
      let broken = false;
      for (const wrong of ['erase', 'Erase credentials', `${PHRASE} now`]) {
        await field.fill(wrong);
        const off = await page.evaluate(READ_DIALOG, DIALOG);
        // Reset is off (aria-disabled), which Playwright will not click: the press is forced, as a person's click on it is.
        await confirm.click({ force: true });
        await field.press('Enter', { timeout: 2000 }).catch(() => undefined);
        await sleep(150);
        const asked = await resetsOf(page);
        const open = (await page.evaluate(READ_DIALOG, DIALOG)) !== null;
        if (!off.confirm?.off || asked !== 0 || !open) {
          fail(
            'reset.gate',
            `${flow}: with "${wrong}" typed, Reset is ${off.confirm?.off ? 'off' : 'on'} (wanted off), ${asked} resets were asked of the host after Reset and Enter (wanted none) and the dialog is ${open ? 'open' : 'gone'} (wanted open)`,
          );
          broken = !open;
          if (broken) break;
        }
      }

      if (broken) continue;
      await field.fill(PHRASE);
      const ready = await page.evaluate(READ_DIALOG, DIALOG);
      if (ready.confirm === null || ready.confirm.off)
        fail('reset.gate', `${flow}: with the phrase typed Reset is still off`);

      // The reset: the dialog is busy while the host works, and then the main area says how it ended.
      if (flow === 'damaged-failed')
        await page.evaluate(
          (refusal) => window.__twin.fail('reset', undefined, new Error(refusal)),
          REFUSAL,
        );
      await page.evaluate(() => window.__twin.hold('reset'));
      await confirm.click();
      await sleep(300);
      const busy = await page.evaluate(READ_DIALOG, DIALOG);
      if (
        busy === null ||
        busy.buttons.includes('Cancel') ||
        busy.fieldValue !== null ||
        !busy.confirm?.off
      )
        fail(
          'reset.call',
          `${flow}: while the host works the dialog is ${busy === null ? 'gone' : `open with the buttons ${JSON.stringify(busy.buttons)}, Reset ${busy.confirm?.off ? 'off' : 'on'}, a field (${String(busy.fieldValue)})`} (wanted open, with no Cancel, no field and Reset off)`,
        );
      await page.evaluate(() => window.__twin.release('reset'));
      const target = flow === 'damaged-failed' ? 'resetFailed' : 'reset';
      const said = await arrives(page, `[data-cu-state="${target}"]`);
      await sleep(400);
      await at('result');
      const after = await page.evaluate(READ_PANEL);
      const asked = await resetsOf(page);
      const read = await sinceReset(page);
      const closed = (await page.evaluate(READ_DIALOG, DIALOG)) === null;
      if (asked !== 1 || !read.includes('status'))
        fail(
          'reset.call',
          `${flow}: ${asked} resets were asked of the host (wanted 1) and the reads after it were ${JSON.stringify(read)} (wanted the status among them)`,
        );
      const want =
        flow === 'damaged-failed'
          ? {
              id: 'resetFailed',
              tone: 'error',
              words: ["Couldn't reset the store", 'You can try again.'],
              buttons: ['Try again'],
            }
          : {
              id: 'reset',
              tone: 'info',
              words: ['Store reset', 'Every stored credential is erased.'],
              buttons: [],
            };
      const centred =
        after.box !== null &&
        after.list !== null &&
        Math.abs(after.box.x + after.box.w / 2 - (after.list.x + after.list.w / 2)) <= 3 &&
        (after.box.y + after.box.h / 2 - after.list.y) / after.list.h > 0.3 &&
        (after.box.y + after.box.h / 2 - after.list.y) / after.list.h < 0.7;
      if (
        !said ||
        !closed ||
        after.id !== want.id ||
        after.tone !== want.tone ||
        want.words.some((word) => !after.text.includes(word)) ||
        JSON.stringify(after.buttons) !== JSON.stringify(want.buttons) ||
        after.hasTable ||
        after.hasDetail ||
        !centred ||
        after.box === null ||
        after.box.w < 120
      ) {
        fail(
          want.id === 'reset' ? 'reset.result' : 'reset.failed',
          `${flow}: the dialog is ${closed ? 'gone' : 'open'}, the main area says ${JSON.stringify(after.id)} (${after.tone}, "${after.text}", buttons ${JSON.stringify(after.buttons)}, a table ${String(after.hasTable)}, a detail ${String(after.hasDetail)}, centred ${String(centred)}) (wanted ${JSON.stringify(want)})`,
        );
      }
      if (after.title !== 'Credentials' || after.text.length > 80)
        fail(
          'reset.short',
          `${flow}: the header says "${after.title}" (wanted Credentials and nothing more) and the panel says ${after.text.length} characters: "${after.text.slice(0, 120)}" (wanted 80 at most)`,
        );
      await shot(page, flow === 'damaged-failed' ? 'reset-failed' : 'reset-done');
      if (flow === 'damaged') {
        const world = await page.evaluate(() => window.__twin.world().status);
        if (!world.usable)
          fail(
            'reset.result',
            `${flow}: the service says the store is still not usable after the reset`,
          );
      }

      if (flow === 'nokeychain') {
        // The state of a build with no keychain is what it was: Refresh shows it, with the reset offered again.
        await page.locator('button[aria-label="Refresh Credentials"]').click();
        await sleep(500);
        const again = await page.evaluate(READ_PANEL);
        if (
          again.id !== 'store' ||
          !again.text.includes('No keychain') ||
          JSON.stringify(again.buttons) !== JSON.stringify(['Reset store'])
        )
          fail(
            'reset.result',
            `${flow}: after Refresh the main area says ${JSON.stringify(again.id)} "${again.text}" with ${JSON.stringify(again.buttons)} (wanted the state of the build, No keychain, with Reset store)`,
          );
      }

      if (flow === 'damaged-failed') {
        // The failure is made again through the same dialog, which ends it.
        await page.evaluate(() => window.__twin.fail('reset', undefined, undefined));
        await page.locator('[data-cu-state] button', { hasText: 'Try again' }).click();
        const open = await arrives(page, `${DIALOG}[open]`);
        const empty = open && (await page.evaluate(READ_DIALOG, DIALOG)).fieldValue === '';
        if (!open || !empty)
          fail(
            'reset.failed',
            `${flow}: Try again ${open ? `opened the dialog with "${(await page.evaluate(READ_DIALOG, DIALOG)).fieldValue}" in the field` : 'did not open the dialog'} (wanted it open and empty)`,
          );
        else {
          await field.fill(PHRASE);
          await confirm.click();
          const ended = await arrives(page, '[data-cu-state="reset"]');
          if (!ended || (await resetsOf(page)) !== 2)
            fail(
              'reset.failed',
              `${flow}: the second reset ${ended ? 'ended' : 'did not end'} with ${await resetsOf(page)} resets asked of the host (wanted it to end, with 2)`,
            );
        }
      }
    } finally {
      await context.close();
    }
  }
  return out;
}

async function liveSection(browser, engine, viewportName, viewport, origin) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context } = await scenePage(browser, origin, viewport, 'filled');
  try {
    const rowText = async (label) =>
      page.evaluate(
        (name) =>
          document
            .querySelector(`button[aria-label="Show details of ${name}"]`)
            ?.closest('tr')
            ?.innerText.replace(/\s+/g, ' ')
            .trim() ?? '',
        label,
      );
    const before = (await pageCallsOf(page)).length;
    await page.evaluate(() => {
      window.__lease('atlas', 'cr-active', { state: 'renewing' });
      window.__twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
    });
    let told = false;
    for (let turn = 0; turn < 20 && !told; turn += 1) {
      await sleep(100);
      told = (await rowText('deploy token')).includes('Renewing');
    }
    await sleep(300);
    const reads = (await pageCallsOf(page)).slice(before);
    if (!told || JSON.stringify(reads) !== JSON.stringify(['credentials:atlas:']))
      fail(
        'live.lease',
        `the host said a lease moved: the row ${told ? 'says Renewing' : `still says "${await rowText('deploy token')}"`}, the reads were ${JSON.stringify(reads)} (wanted only credentials:atlas:)`,
      );
    const burst = (await pageCallsOf(page)).length;
    await page.evaluate(() => {
      for (let event = 0; event < 20; event += 1)
        window.__twin.emit({ kind: 'lease', plugin: 'borealis', credential: `c${event}` });
    });
    await sleep(700);
    const bursted = (await pageCallsOf(page)).slice(burst);
    if (JSON.stringify(bursted) !== JSON.stringify(['credentials:borealis:']))
      fail(
        'live.lease',
        `20 events in a burst were read as ${JSON.stringify(bursted)} (wanted one read of credentials:borealis:)`,
      );
  } finally {
    await context.close();
  }
  const waiting = await scenePage(browser, origin, viewport, 'filled', {
    query: '&hold=credentials:atlas',
    settled: false,
  });
  try {
    const { page } = waiting;
    let said = false;
    for (let turn = 0; turn < 30 && !said; turn += 1) {
      await sleep(100);
      said = (
        await page.evaluate(
          () => document.querySelector('[data-cu-state="waiting"]')?.textContent ?? '',
        )
      ).includes('Waiting for the keychain');
    }
    if (!said) fail('live.waiting', 'no panel said the read was waiting after 3 s');
    else {
      const calls = (await callsOf(page)).length;
      await page.locator('[data-cu-state="waiting"] button', { hasText: 'Stop waiting' }).click();
      await sleep(300);
      const state = await page.evaluate(() => ({
        pending: window.__twin.pending(),
        stopped: document.querySelector('[data-cu-state="stopped"]') !== null,
        waiting: document.querySelector('[data-cu-state="waiting"]') !== null,
      }));
      await sleep(600);
      const later = (await callsOf(page)).length;
      if (state.pending !== 0 || !state.stopped || state.waiting || later !== calls)
        fail(
          'live.waiting',
          `after Stop waiting: ${state.pending} calls pending, panel of the stop ${String(state.stopped)}, panel of the wait ${String(state.waiting)}, ${later - calls} calls made after it (wanted 0, true, false, 0)`,
        );
    }
  } finally {
    await waiting.context.close();
  }
  return out;
}

/** What the detail says of a refusal: the notices, each with its words and its box, and whether it lies inside the detail. */
const REFUSAL_READ = () => {
  const detail = document.querySelector('[data-cu-part="detail"]');
  if (detail === null) return null;
  const within = detail.getBoundingClientRect();
  const notices = [...detail.querySelectorAll('[data-cu-part="refusal"]')].map((notice) => {
    const box = notice.getBoundingClientRect();
    return {
      text: (notice.textContent ?? '').replace(/\s+/g, ' ').trim(),
      w: Math.round(box.width),
      h: Math.round(box.height),
      inside: box.left >= within.left - 1 && box.right <= within.right + 1,
      cut: notice.scrollWidth > notice.clientWidth + 1,
    };
  });
  return { heading: detail.querySelector('h2')?.textContent?.trim() ?? '', notices };
};

/** A connection the host refused to start on a credential (the fixture lists `review` FAILED with the host's error): the detail of the credential that connection uses says why, in the page's words, and names the connection. */
async function refusalSection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled', {
    query: '&refused=review',
  });
  try {
    for (const error of errors) fail('page.error', `refusal: ${error}`);
    if (!(await page.evaluate(SELECT, 'build token')))
      fail('scene.refusal', 'no row "build token" to show in the detail');
    await sleep(150);
    if (plant !== undefined) await plant(page);
    const read = await page.evaluate(REFUSAL_READ);
    if (SHOTS !== '') {
      mkdirSync(SHOTS, { recursive: true });
      await page.mouse.move(1, 1);
      await page.screenshot({ path: path.join(SHOTS, `refused-${engine}-${viewportName}.png`) });
    }
    const lacks = [];
    if (read === null || read.notices.length !== 1)
      lacks.push(
        `${read === null ? 'no detail' : `${read.notices.length} notices`} (wanted one notice of the refusal in the detail of build token)`,
      );
    else {
      const [notice] = read.notices;
      for (const word of [
        'Review apps',
        'Not valid for this server',
        'point the connection at the server it was issued for',
      ]) {
        if (!notice.text.includes(word))
          lacks.push(`the notice lacks "${word}" (it says "${notice.text}")`);
      }

      if (notice.h < 20 || !notice.inside || notice.cut)
        lacks.push(
          `the notice is ${notice.w} x ${notice.h} px, inside the detail ${String(notice.inside)}, cut ${String(notice.cut)} (wanted 20 px tall or more, inside, not cut)`,
        );
    }

    if (lacks.length > 0) fail('scene.refusal', lacks.join('; '));
  } finally {
    await context.close();
  }

  return out;
}

const ENTRY_DIALOG = 'dialog[data-cu-part="entry"]';
const ENTRY_SECRET = 'probe-secret-7f3a91c2';

/** What the entry sheet says and holds now, or null when it is not open: its frame in the window, its title and words, each input with its type, label and (but a secret's) value, and whether the secret is anywhere in the page's markup. */
const ENTRY_READ = ([selector, secret]) => {
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const frame = (dialog.querySelector('[data-ov-part="frame"]') ?? dialog).getBoundingClientRect();
  return {
    iw: window.innerWidth,
    ih: window.innerHeight,
    frame: {
      x: Math.round(frame.left),
      y: Math.round(frame.top),
      r: Math.round(frame.right),
      b: Math.round(frame.bottom),
      w: Math.round(frame.width),
    },
    title: (dialog.querySelector('h2')?.textContent ?? '').trim(),
    text: (dialog.textContent ?? '').replace(/\s+/g, ' ').trim(),
    inputs: [...dialog.querySelectorAll('input')].map((input) => ({
      type: input.type,
      label: (input.labels?.[0]?.textContent ?? '').replace(/\s+/g, ' ').trim(),
      value: input.type === 'password' ? '' : input.value,
    })),
    leaked: document.documentElement.outerHTML.includes(secret),
  };
};

/** Chooses a kind's card in the gallery of a new credential and goes on to its form. */
async function chooseKind(page, scope, title) {
  await scope.getByRole('radio', { name: title, exact: true }).click();
  await scope.getByRole('button', { name: 'Next' }).click();
  await sleep(250);
}

/** The cards of the gallery that is open: each title, the line under it (the reason where it cannot be chosen), its group, whether it is off and whether it is chosen, and its mark (an image or a glyph) with what draws it. */
const KINDS_READ = () =>
  [...document.querySelectorAll('[role="radio"]')]
    .filter((card) => card.checkVisibility())
    .map((card) => {
      const text = (id) => (document.getElementById(id ?? '')?.textContent ?? '').trim();
      return {
        label: text(card.getAttribute('aria-labelledby')),
        line: text(card.getAttribute('aria-describedby')),
        // A heading that is not drawn (display: none) has its text all the same: only what is drawn says which category a card is in.
        group: (() => {
          const heading = card.closest('[data-ov-part="group"]')?.querySelector('h3, h4');
          return heading?.checkVisibility() === true
            ? (heading.textContent ?? '').replace(/\d+$/, '').trim()
            : '';
        })(),
        off: card.getAttribute('aria-disabled') === 'true',
        chosen: card.getAttribute('aria-checked') === 'true',
        mark: card.querySelector('img, svg') !== null,
        drawn:
          card.querySelector('img')?.getAttribute('src') ??
          card.querySelector('svg[data-ov-glyph]')?.getAttribute('data-ov-glyph') ??
          null,
      };
    });

/** The titles of the kinds that the multiline section chooses. */
const KIND_TITLES = {
  'core.ssh-key/v1': 'SSH private key',
  'core.x509/v1': 'TLS certificate and key',
};

/** The forms that enter a credential, replace what one holds and rename it. */
async function entrySection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled');
  const sheet = page.locator(ENTRY_DIALOG);
  const read = async () => page.evaluate(ENTRY_READ, [ENTRY_DIALOG, ENTRY_SECRET]);
  const arrives = async () =>
    page.waitForSelector(`${ENTRY_DIALOG}[open]`, { timeout: 4000 }).then(
      () => true,
      () => false,
    );
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const inWindow = (view) =>
    view.frame.w > 200 &&
    view.frame.x >= -1 &&
    view.frame.y >= -1 &&
    view.frame.r <= view.iw + 1 &&
    view.frame.b <= view.ih + 1;
  const detailButton = async (credential, name) => {
    if (!(await page.evaluate(SELECT, credential))) return false;
    await sleep(150);
    await page.locator('[data-cu-part="detail"]').getByRole('button', { name }).click();
    return arrives();
  };
  try {
    for (const error of errors) fail('page.error', `entry: ${error}`);
    // A new credential: the types the plugin declares, the fields of one, a secret masked and never in the page, and one call to the host.
    await page.getByRole('button', { name: 'New credential' }).click();
    if (!(await arrives()))
      fail('scene.entry', 'the sheet is not open after New credential was pressed');
    else {
      // The sheet opens at the gallery of kinds: none is chosen for the person, no plugin is asked for, and Next says what to do first.
      const reasonOf = async (locator) =>
        locator.evaluate((button) => ({
          off: button.getAttribute('aria-disabled') === 'true',
          reason: (button.getAttribute('aria-describedby') ?? '')
            .split(/\s+/)
            .filter(Boolean)
            .map((id) => (document.getElementById(id)?.textContent ?? '').trim())
            .join(' ')
            .trim(),
        }));
      const first = {
        chosen: await sheet.getByRole('radio', { checked: true }).count(),
        selects: await sheet.getByRole('combobox').count(),
        ...(await reasonOf(sheet.getByRole('button', { name: 'Next' }))),
      };
      if (
        first.chosen !== 0 ||
        first.selects !== 0 ||
        !first.off ||
        first.reason !== 'Choose a kind of credential.'
      )
        fail(
          'scene.entry',
          `the sheet of a new credential opens with ${first.chosen} kind(s) chosen and ${first.selects} select(s), and Next ${first.off ? 'off' : 'on'} saying "${first.reason}" (wanted none chosen, no select, Next off saying "Choose a kind of credential.")`,
        );
      const types = await page.evaluate(KINDS_READ);
      await shot('entry-gallery');
      await chooseKind(page, sheet, 'Username and password');
      const second = await reasonOf(sheet.getByRole('button', { name: 'Create' }));
      if (!second.off || second.reason !== 'Name it.')
        fail(
          'scene.entry',
          `with the kind chosen Create is ${second.off ? 'off' : 'on'} saying "${second.reason}" (wanted off, saying "Name it.")`,
        );
      await sheet.getByLabel(/^Name/).fill('staging login');
      await sheet.getByLabel(/^Username/).fill('deploy');
      await sheet.getByLabel(/^Password/).fill(ENTRY_SECRET);
      if (plant !== undefined) await plant(page);
      const view = await read();
      const password = view?.inputs.find((input) => input.label.startsWith('Password'));
      const username = view?.inputs.find((input) => input.label.startsWith('Username'));
      const lacks = [];
      if (view === null || view.title !== 'New credential' || !inWindow(view))
        lacks.push(
          `the sheet is ${JSON.stringify(view?.frame)} in a window of ${view?.iw} x ${view?.ih}, titled "${view?.title}" (wanted New credential, inside the window)`,
        );
      if (view !== null) {
        const bearer = types.find((option) => option.label === 'Bearer token');
        const certificate = types.find((option) => option.label === 'TLS certificate and key');
        const key = types.find((option) => option.label === 'SSH private key');
        if (
          bearer === undefined ||
          bearer.off ||
          certificate === undefined ||
          certificate.off ||
          key === undefined ||
          key.off ||
          types.some((option) => option.label.includes('not yet'))
        )
          lacks.push(
            `the kinds are ${JSON.stringify(types)} (wanted Bearer token, TLS certificate and key and SSH private key on, and nothing that says not yet)`,
          );
        if (
          password === undefined ||
          password.type !== 'password' ||
          username === undefined ||
          username.type === 'password'
        )
          lacks.push(
            `the secret field is ${JSON.stringify(password)} and the username ${JSON.stringify(username)} (wanted the secret masked and the username plain)`,
          );
        if (view.leaked) lacks.push('the secret is in the markup of the page (wanted nowhere)');
      }

      if (lacks.length > 0) fail('scene.entry', lacks.join('; '));
      await shot('entry-form');
      await sheet.getByRole('button', { name: 'Create' }).click();
      await sleep(500);
      const sent = await page.evaluate(() =>
        window.__twin.calls
          .filter((call) => call.name === 'create')
          .map((call) => ({
            type: call.type,
            label: call.label,
            fields: Object.keys(call.material ?? {}).sort(),
            password: call.material?.password,
          })),
      );
      const listed = await page.evaluate(SELECT, 'staging login');
      if (
        sent.length !== 1 ||
        sent[0].type !== 'core.basic/v1' ||
        sent[0].label !== 'staging login' ||
        sent[0].fields.join() !== 'password,username' ||
        sent[0].password !== ENTRY_SECRET ||
        !listed ||
        (await read()) !== null
      ) {
        fail(
          'scene.entry',
          `after Create the host was sent ${JSON.stringify(sent.map(({ password, ...rest }) => ({ ...rest, passwordIsWhatWasTyped: password === ENTRY_SECRET })))} (wanted one basic credential staging login with a password and a username), the credential is ${listed ? 'on' : 'not on'} the list (wanted on), the sheet is ${(await read()) === null ? 'gone' : 'open'} (wanted gone)`,
        );
      }
    }

    // Replacing says the secrets are entered again, and the fields that are no secret start from what the credential holds.
    if (!(await detailButton('ci-token', 'Replace values')))
      fail(
        'scene.entry',
        'the sheet is not open after Replace values was pressed in the detail of ci-token',
      );
    else {
      const view = await read();
      if (
        view === null ||
        view.title !== 'Replace values' ||
        !inWindow(view) ||
        !view.text.includes('Replaces everything it holds. Enter the secrets again') ||
        view.inputs.some((input) => input.type === 'password' && input.value !== '')
      ) {
        fail(
          'scene.entry',
          `the replace sheet is ${JSON.stringify(view)} (wanted titled Replace values, inside the window, saying that the secrets are entered again, with empty secrets)`,
        );
      }

      await shot('entry-replace');
      await sheet.getByRole('button', { name: 'Cancel' }).click();
      await sleep(250);
    }

    // Renaming starts from the credential's own name.
    if (!(await detailButton('ci-token', 'Rename credential')))
      fail(
        'scene.entry',
        'the sheet is not open after Rename credential was pressed in the detail of ci-token',
      );
    else {
      const view = await read();
      if (
        view === null ||
        view.title !== 'Rename credential' ||
        !inWindow(view) ||
        !view.inputs.some((input) => input.value === 'ci-token')
      )
        fail(
          'scene.entry',
          `the rename sheet is ${JSON.stringify(view)} (wanted titled Rename credential, inside the window, with the name ci-token in its field)`,
        );
      await shot('entry-rename');
      await sheet.getByRole('button', { name: 'Cancel' }).click();
      await sleep(250);
    }

    // A value that is not the shape its field says: the warning stands under the field once the value has rested, holds nothing of the value, is a warning and not a refusal, and Create stays on.
    await page.getByRole('button', { name: 'New credential' }).click();
    if (!(await arrives()))
      fail('entry.format', 'the sheet is not open after New credential was pressed for an AWS key');
    else {
      await chooseKind(page, sheet, 'AWS access keys');
      // A stored credential is the host's and no plugin keeps it: the form asks for none, however many plugins take the kind.
      const asked = await sheet.getByLabel(/^(Keep for|Plugin)\b/).count();
      if (asked > 0)
        fail(
          'entry.plugin',
          `the form of an AWS key has ${String(asked)} field(s) that ask which plugin keeps it (wanted none: a credential is the host's)`,
        );
      await sheet.getByLabel(/^Name/).fill('aws keys');
      await sheet.getByLabel(/^Access key ID/).fill(FORMAT_WRONG);
      await sheet.getByLabel(/^Secret access key/).fill(ENTRY_SECRET);
      await sleep(900);
      const warned = await page.evaluate(FORMAT_READ, ENTRY_DIALOG);
      const lacks = [];
      // The kit says "Warning:" before the line, for a reader who does not see its colour.
      const wanted = [
        'A long-lived key ID starts with AKIA. For ASIA, use temporary credentials.',
        'A secret access key has 40 characters. Copy it again.',
      ].map((line) => `Warning: ${line}`);
      if (warned === null || JSON.stringify(warned.warnings) !== JSON.stringify(wanted))
        lacks.push(
          `the warnings are ${JSON.stringify(warned?.warnings)} (wanted ${JSON.stringify(wanted)}, one under each field, once the values rested)`,
        );
      if (
        warned !== null &&
        (warned.errors.length > 0 ||
          warned.text.includes(FORMAT_WRONG) ||
          warned.html.includes(ENTRY_SECRET))
      )
        lacks.push(
          `the sheet says ${JSON.stringify(warned.errors)} as refusals, ${warned.text.includes(FORMAT_WRONG) ? 'holds' : 'does not hold'} the wrong value in its words and ${warned.html.includes(ENTRY_SECRET) ? 'holds' : 'does not hold'} the secret in its markup (wanted no refusal, and neither)`,
        );
      if (warned !== null && warned.createOff)
        lacks.push(
          'Create is off while the values are of the wrong shape (wanted on: a warning is not a refusal)',
        );
      await shot('entry-format');
      await sheet.getByLabel(/^Access key ID/).fill('AKIAIOSFODNN7EXAMPLE');
      await sleep(900);
      const mended = await page.evaluate(FORMAT_READ, ENTRY_DIALOG);
      if (mended === null || JSON.stringify(mended.warnings) !== JSON.stringify([wanted[1]]))
        lacks.push(
          `after the key ID was mended the warnings are ${JSON.stringify(mended?.warnings)} (wanted only the one of the secret)`,
        );
      if (lacks.length > 0) fail('entry.format', lacks.join('; '));
      await sheet.getByRole('button', { name: 'Cancel' }).click();
      await sleep(250);
    }
    // The gallery of kinds: the SDK's categories in their order, a mark on every card, a kind that no running plugin takes off with its reason, a search that leaves the cards that match and says so when none does, the two forms of the AWS type, and a certificate pasted wrong.
    await page.getByRole('button', { name: 'New credential' }).click();
    if (!(await arrives()))
      fail(
        'entry.gallery',
        'the sheet is not open after New credential was pressed for the gallery',
      );
    else {
      const lacks = [];
      const search = sheet.getByLabel('Search the kinds of credential');
      const cards = await page.evaluate(KINDS_READ);
      const groups = [...new Set(cards.map((card) => card.group))];
      // The categories the probe knows by name, in their order: the gallery may have more (a product's own), and never these out of order.
      const order = [
        'Cloud',
        'Databases',
        'Source control',
        'SSH',
        'Logins',
        'Tokens',
        'Certificates',
        'Other',
        'Issued',
      ];
      if (
        groups.length < 6 ||
        groups.filter((group) => order.includes(group)).join('|') !==
          order.filter((group) => groups.includes(group)).join('|')
      )
        lacks.push(
          `the gallery's groups are ${JSON.stringify(groups)} (wanted the SDK's categories in their order, 6 or more)`,
        );
      const unmarked = cards.filter((card) => !card.mark).map((card) => card.label);
      if (cards.length < 25 || unmarked.length > 0)
        lacks.push(
          `the gallery has ${cards.length} cards, and ${JSON.stringify(unmarked)} have no mark (wanted 25 or more, each with one)`,
        );
      const nobody = cards.find((card) => card.label === 'OAuth tokens');
      if (nobody === undefined || !nobody.off || nobody.line !== 'No running plugin takes this.')
        lacks.push(
          `the card of a kind that no plugin takes is ${JSON.stringify(nobody)} (wanted off, saying "No running plugin takes this." in place of its line)`,
        );
      // An issuer that its plugin gives no category is in the page's own group of issuers, and never in the category of a kind of what it makes.
      const issuers = cards.filter((card) =>
        ['tokens', 'sso', 'burst', 'certs'].includes(card.label),
      );
      if (issuers.length !== 4 || issuers.some((card) => card.group !== 'Issued'))
        lacks.push(
          `the issuers are filed in ${JSON.stringify(issuers.map((card) => [card.label, card.group]))} (wanted the four of them, each in Issued)`,
        );
      await shot('gallery-categories');
      await search.fill('aws temp');
      await sleep(250);
      const found = (await page.evaluate(KINDS_READ)).map((card) => card.label);
      if (found.join('|') !== 'AWS temporary credentials')
        lacks.push(
          `a search for "aws temp" leaves ${JSON.stringify(found)} (wanted only AWS temporary credentials)`,
        );
      await shot('gallery-search');
      await search.fill('oauth');
      await sleep(250);
      await shot('gallery-unavailable');
      await search.fill('issued');
      await sleep(250);
      const issued = await page.evaluate(KINDS_READ);
      await shot('gallery-issued');
      if (issued.length !== 4 || issued.some((card) => card.group !== 'Issued'))
        lacks.push(
          `a search for "issued" leaves ${JSON.stringify(issued.map((card) => [card.label, card.group]))} (wanted the four issuers, in the group Issued)`,
        );
      await search.fill('zzzz nothing like it');
      await sleep(250);
      if (
        (await sheet.getByText('No kind of credential matches').count()) !== 1 ||
        (await page.evaluate(KINDS_READ)).length !== 0
      )
        lacks.push('a search that matches nothing does not say so, or still shows cards');
      await shot('gallery-empty');
      await search.fill('');
      await sleep(250);
      await chooseKind(page, sheet, 'AWS access keys');
      const keys = await page.evaluate(FORM_READ, ENTRY_DIALOG);
      await shot('gallery-aws-keys');
      await sheet.getByRole('button', { name: 'Change kind' }).click();
      await chooseKind(page, sheet, 'AWS temporary credentials');
      const session = await page.evaluate(FORM_READ, ENTRY_DIALOG);
      await shot('gallery-aws-session');
      if (keys === null || keys.labels.join('|') !== 'Name|Access key ID|Secret access key')
        lacks.push(
          `the form of AWS access keys has the labels ${JSON.stringify(keys?.labels)} (wanted Name, Access key ID and Secret access key: no session token)`,
        );
      if (
        session === null ||
        session.labels.join('|') !== 'Name|Access key ID|Secret access key|Session token'
      )
        lacks.push(
          `the form of AWS temporary credentials has the labels ${JSON.stringify(session?.labels)} (wanted the session token too)`,
        );
      await sheet.getByRole('button', { name: 'Change kind' }).click();
      await chooseKind(page, sheet, 'TLS certificate and key');
      await sheet.locator('textarea').first().fill('not a certificate');
      await sleep(900);
      const pem = await page.evaluate(FORMAT_READ, ENTRY_DIALOG);
      if (
        pem === null ||
        !pem.warnings.includes(
          'Warning: Not a PEM certificate. Paste the file from its BEGIN line.',
        )
      )
        lacks.push(
          `the warnings of a certificate pasted wrong are ${JSON.stringify(pem?.warnings)} (wanted the line that says it is not a PEM certificate)`,
        );
      await shot('gallery-pem');
      if (lacks.length > 0) fail('entry.gallery', lacks.join('; '));
      await sheet.getByRole('button', { name: 'Cancel' }).click();
      await sleep(250);
    }
  } finally {
    await context.close();
  }

  return out;
}

/** A value of the wrong shape for an AWS access key ID, which the probe looks for in the words and the markup of the sheet: a warning never holds it. */
const FORMAT_WRONG = 'wrong-id-probe-9d2c41';

/** What the entry sheet warns of, or null when it is not open: the lines of the warnings under its fields, the lines of its refusals, its words and its markup (to look for what must not be in them), and whether Create is off. */
const FORMAT_READ = (selector) => {
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const text = (element) => (element.innerText ?? '').replace(/\s+/g, ' ').trim();
  // A lane that is not drawn (display: none) has its text as `innerText` all the same: only what is visible is what a person reads.
  const lanes = (kind) =>
    [...dialog.querySelectorAll(`[data-ov-part="lane"][data-ov-kind="${kind}"]`)]
      .filter((lane) => lane.checkVisibility())
      .map((lane) => text(lane))
      .filter((line) => line !== '');
  const create = dialog.querySelector('[data-ov-part="primary"]');
  return {
    warnings: lanes('warning'),
    errors: lanes('error'),
    text: text(dialog),
    html: dialog.outerHTML,
    createOff: create !== null && create.getAttribute('aria-disabled') === 'true',
  };
};

/** A key of the shape OpenSSH writes: its armour and six lines of 70 characters. It is made up, and every line carries the sentinel the probe looks for in the page. */
const MULTILINE_SENTINEL = 'probe-key-4c9e17ab';
const MULTILINE_KEY = `-----BEGIN OPENSSH PRIVATE KEY-----\n${Array.from({ length: 6 }, (_, index) => `${MULTILINE_SENTINEL}${String(index)}`.padEnd(70, 'A')).join('\n')}\n-----END OPENSSH PRIVATE KEY-----\n`;
const MULTILINE_CHAIN =
  '-----BEGIN CERTIFICATE-----\nMIIBzTCCAXOgAwIBAgIUdemoDemoDemoDemoDemoDemoDemoDemo\nMAoGCCqGSM49BAMCMBQxEjAQBgNVBAMMCW1lc2gtZGVtbzAeFw0y\n-----END CERTIFICATE-----\n';

/** Copies `text` with the keys (a scratch field inside the dialog, which a modal leaves the only thing the page can focus) and pastes it into `locator` with the keys: the engine's own paste, which is what a person does. */
async function pasteWithKeys(page, locator, text) {
  await page.evaluate((text) => {
    const source = document.createElement('textarea');
    source.id = 'probe-clipboard-source';
    source.value = text;
    document.querySelector('dialog[data-cu-part="entry"]').append(source);
    source.focus();
    source.select();
  }, text);
  await page.keyboard.press('ControlOrMeta+c');
  await page.evaluate(() => document.getElementById('probe-clipboard-source')?.remove());
  await locator.focus();
  await page.keyboard.press('ControlOrMeta+v');
}

/** What the entry sheet says and holds of its fields of several lines, or null when it is not open: its frame in the window, each textarea (whether it is covered, what it holds, its size line and its refusal, its box) and whether the key is anywhere in the page. */
const MULTILINE_READ = ([selector, sentinel]) => {
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const frame = (dialog.querySelector('[data-ov-part="frame"]') ?? dialog).getBoundingClientRect();
  const box = (element) =>
    (({ left, top, width, height }) => ({
      x: Math.round(left),
      y: Math.round(top),
      w: Math.round(width),
      h: Math.round(height),
    }))(element.getBoundingClientRect());
  return {
    iw: window.innerWidth,
    ih: window.innerHeight,
    frame: {
      x: Math.round(frame.left),
      y: Math.round(frame.top),
      r: Math.round(frame.right),
      b: Math.round(frame.bottom),
      w: Math.round(frame.width),
    },
    body: box(dialog.querySelector('[data-ov-part="body"]')),
    text: (dialog.textContent ?? '').replace(/\s+/g, ' ').trim(),
    areas: [...dialog.querySelectorAll('textarea')]
      .filter((area) => area.id !== 'probe-clipboard-source')
      .map((area) => {
        const root = area.closest('[data-ov-part="secret"], [data-ov-part="textarea"]');
        const size = root?.querySelector('[data-ov-part="size"]');
        return {
          label: (area.labels?.[0]?.textContent ?? '').replace(/\s+/g, ' ').trim(),
          masked: area.getAttribute('data-ov-masked') === 'true',
          bullets: /^[\u2022\n]*$/.test(area.value),
          length: area.value.length,
          box: box(area),
          size:
            size === null || size === undefined
              ? null
              : {
                  words: (size.textContent ?? '').trim(),
                  y: Math.round(size.getBoundingClientRect().top),
                  x: Math.round(size.getBoundingClientRect().left),
                },
          refusal: root?.querySelector('[data-ov-part="refusal"]')?.textContent ?? null,
          value: area.getAttribute('data-ov-masked') === 'true' ? '' : area.value,
        };
      }),
    leaked:
      document.documentElement.outerHTML.includes(sentinel) ||
      [...document.querySelectorAll('input, textarea')].some((field) =>
        field.value.includes(sentinel),
      ),
  };
};

/** A key and a certificate: the fields of several lines of the entry sheet. */
async function multilineSection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled');
  const sheet = page.locator(ENTRY_DIALOG);
  const read = async () => page.evaluate(MULTILINE_READ, [ENTRY_DIALOG, MULTILINE_SENTINEL]);
  const arrives = async () =>
    page.waitForSelector(`${ENTRY_DIALOG}[open]`, { timeout: 4000 }).then(
      () => true,
      () => false,
    );
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const inWindow = (view) =>
    view.frame.w > 200 &&
    view.frame.x >= -1 &&
    view.frame.y >= -1 &&
    view.frame.r <= view.iw + 1 &&
    view.frame.b <= view.ih + 1;
  const bytes = (text) => new TextEncoder().encode(text).length;
  const lines = (text) => text.split('\n').length - (text.endsWith('\n') ? 1 : 0);
  const creates = async () =>
    page.evaluate(() =>
      window.__twin.calls
        .filter((call) => call.name === 'create')
        .map((call) => ({ type: call.type, label: call.label, material: call.material })),
    );
  const open = async (type, name) => {
    await page.getByRole('button', { name: 'New credential' }).click();
    if (!(await arrives())) return false;
    await chooseKind(page, sheet, KIND_TITLES[type]);
    await sheet.getByLabel(/^Name/).fill(name);
    return true;
  };
  try {
    for (const error of errors) fail('page.error', `multiline: ${error}`);
    // An SSH key: one covered field of several lines, in the sheet a key fits in; what is copied is pasted with the keys and is sent as it was pasted (the key has LF line endings).
    if (!(await open('core.ssh-key/v1', 'deploy key')))
      fail('scene.multiline', 'the sheet is not open after New credential was pressed');
    else {
      await pasteWithKeys(page, sheet.getByLabel(/^Private key/), MULTILINE_KEY);
      await sleep(250);
      if (plant !== undefined) await plant(page);
      const view = await read();
      const lacks = [];
      if (view === null || !inWindow(view) || view.frame.w < 600 || view.frame.w > 660)
        lacks.push(
          `the sheet is ${JSON.stringify(view?.frame)} in a window of ${view?.iw} x ${view?.ih} (wanted inside the window and about 640 px wide, the width a key fits in)`,
        );
      if (view !== null) {
        const [key, ...others] = view.areas;
        if (key === undefined || others.length > 0)
          lacks.push(
            `the sheet has ${view.areas.length} fields of several lines (wanted the key's one)`,
          );
        else {
          if (!key.masked || !key.bullets)
            lacks.push(
              `the key's field is ${key.masked ? 'covered' : 'not covered'} and holds ${key.bullets ? 'bullets' : 'something else'} (wanted covered, holding bullets and line breaks and nothing of the key)`,
            );
          if (
            key.size === null ||
            key.size.words !==
              `${lines(MULTILINE_KEY)} lines, ${bytes(MULTILINE_KEY)} of 65,536 bytes`
          )
            lacks.push(
              `the size line says ${JSON.stringify(key.size?.words)} (wanted ${lines(MULTILINE_KEY)} lines, ${bytes(MULTILINE_KEY)} of 65,536 bytes)`,
            );
          else if (key.size.y < key.box.y + key.box.h - 1)
            lacks.push(
              `the size line is not under the field: ${JSON.stringify(key.size)} against ${JSON.stringify(key.box)}`,
            );
          if (key.box.w < view.body.w - 60 || key.box.h < 80)
            lacks.push(
              `the field is ${key.box.w} x ${key.box.h} px in a body of ${view.body.w} px (wanted it to fill the body and show six lines, 80 px at the least)`,
            );
        }

        if (view.leaked)
          lacks.push('the key is in a field or the markup of the page (wanted nowhere)');
      }

      if (lacks.length > 0) fail('scene.multiline', lacks.join('; '));
      await shot('entry-ssh-key');
      await sheet.getByRole('button', { name: 'Create' }).click();
      await sleep(500);
      const sent = await creates();
      if (
        sent.length !== 1 ||
        sent[0].type !== 'core.ssh-key/v1' ||
        sent[0].label !== 'deploy key' ||
        sent[0].material?.private_key !== MULTILINE_KEY ||
        Object.keys(sent[0].material ?? {}).join() !== 'private_key' ||
        (await read()) !== null
      ) {
        fail(
          'scene.multiline',
          `after Create the host was sent ${sent.length} credentials, the first ${JSON.stringify(sent[0] === undefined ? null : { type: sent[0].type, label: sent[0].label, fields: Object.keys(sent[0].material ?? {}), keyExact: sent[0].material?.private_key === MULTILINE_KEY })} (wanted one SSH key, deploy key, with the key as it was pasted), the sheet is ${(await read()) === null ? 'gone' : 'open'} (wanted gone)`,
        );
      }
    }

    // A certificate: a chain in a text area that keeps what is typed, a key covered beside it. Escape in the covered field empties it and leaves the sheet; a paste past the limit is refused whole.
    if (!(await open('core.x509/v1', 'mesh client')))
      fail(
        'scene.multiline',
        'the sheet is not open after New credential was pressed for a certificate',
      );
    else {
      await sheet.getByLabel(/^Certificate chain/).fill(MULTILINE_CHAIN);
      await pasteWithKeys(page, sheet.getByLabel(/^Private key/), MULTILINE_KEY);
      await sleep(250);
      const view = await read();
      const lacks = [];
      if (view === null) lacks.push('the sheet of the certificate is gone');
      else {
        const chain = view.areas.find((area) => area.label.startsWith('Certificate chain'));
        const key = view.areas.find((area) => area.label.startsWith('Private key'));
        if (chain === undefined || chain.masked || chain.value !== MULTILINE_CHAIN)
          lacks.push(
            `the chain is ${JSON.stringify(chain === undefined ? null : { masked: chain.masked, kept: chain.value === MULTILINE_CHAIN })} (wanted a text area holding what was typed)`,
          );
        if (key === undefined || !key.masked || !key.bullets)
          lacks.push('the key beside the chain is not covered');
        if (view.leaked)
          lacks.push('the key is in a field or the markup of the page (wanted nowhere)');
      }

      if (lacks.length > 0) fail('scene.multiline', lacks.join('; '));
      await shot('entry-certificate');
      await sheet.getByLabel(/^Private key/).focus();
      await page.keyboard.press('Escape');
      await sleep(250);
      const emptied = await read();
      const key = emptied?.areas.find((area) => area.label.startsWith('Private key'));
      if (
        emptied === null ||
        key === undefined ||
        key.length !== 0 ||
        key.size?.words !== '0 lines, 0 of 65,536 bytes'
      )
        fail(
          'scene.multiline',
          `after Escape in the covered field the sheet is ${emptied === null ? 'gone' : 'open'} and the field says ${JSON.stringify(key?.size?.words)} holding ${key?.length} characters (wanted the sheet open and the field empty: 0 lines, 0 of 65,536 bytes)`,
        );
      // Create is off while the key is missing, so a press sends nothing, and the form says what to do beside the command.
      await sheet.getByRole('button', { name: 'Create' }).evaluate((button) => {
        button.click();
      });
      await sleep(250);
      if (
        (await creates()).length !== 1 ||
        (await sheet.getByRole('button', { name: 'Create' }).getAttribute('aria-disabled')) !==
          'true'
      )
        fail(
          'scene.multiline',
          'Create sent the certificate without its key after Escape emptied the field, or was not off (wanted nothing sent, and Create off until the key is entered)',
        );
      // 70,000 bytes pass the host's 65,536: refused whole, with its words, and nothing goes in.
      await pasteWithKeys(page, sheet.getByLabel(/^Private key/), 'A'.repeat(70_000));
      await sleep(400);
      const refused = await read();
      const held = refused?.areas.find((area) => area.label.startsWith('Private key'));
      if (
        held === undefined ||
        held.length !== 0 ||
        !(held.refusal ?? '').startsWith(
          'Paste refused: 70,000 bytes would make 70,000 of 65,536 bytes, 4,464 over.',
        )
      )
        fail(
          'scene.multiline',
          `a paste of 70,000 bytes leaves ${held?.length} characters in the field and says ${JSON.stringify(held?.refusal)} (wanted it refused whole, with the words: Paste refused: 70,000 bytes would make 70,000 of 65,536 bytes, 4,464 over.)`,
        );
      await sheet.getByRole('button', { name: 'Cancel' }).click();
      await sleep(250);
    }
  } finally {
    await context.close();
  }

  return out;
}

const BIND_DIALOG = 'dialog[data-cu-part="bind"]';

// The connection of the bind sheet is the kit's RichSelect, a button with a list of its own, and each choice wears its connection's tile: no native select to read or set.
async function openConnections(page, sheet) {
  await sheet.getByLabel(/^Connection/).click();
  const list = page.getByRole('listbox');
  await list.waitFor();
  return list;
}

async function connectionChoices(page, sheet) {
  const list = await openConnections(page, sheet);
  const names = await list.getByRole('option').allInnerTexts();
  await page.keyboard.press('Escape');
  await list.waitFor({ state: 'detached' });
  return names.map((name) => name.trim().split('\n').at(-1).trim());
}

async function chooseConnection(page, sheet, name) {
  const list = await openConnections(page, sheet);
  await list.getByRole('option', { name }).click();
  await list.waitFor({ state: 'detached' });
}

/** What the sheet that binds, changes or clears a slot says and holds now, or null when it is not open: its frame in the window, its title and words, each select with its options and what it holds, how Apply stands (each option: chosen, off), the warning of Now and its height, what the chosen slot holds now (and how tall that is), the notice that the slot changed meanwhile, the label of its confirm and whether it is off, the facts it only reads, and whether a connection's key is anywhere in the page. */
const BIND_READ = (selector) => {
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const frame = (dialog.querySelector('[data-ov-part="frame"]') ?? dialog).getBoundingClientRect();
  const text = (element) =>
    element === null ? '' : (element.innerText ?? '').replace(/\s+/g, ' ').trim();
  const note = (part) => {
    const element = dialog.querySelector(`[data-cu-part="${part}"]`);
    return element === null
      ? null
      : { text: text(element), h: Math.round(element.getBoundingClientRect().height) };
  };
  const primary = dialog.querySelector('[data-ov-part="primary"]');
  return {
    iw: window.innerWidth,
    ih: window.innerHeight,
    frame: {
      x: Math.round(frame.left),
      y: Math.round(frame.top),
      r: Math.round(frame.right),
      b: Math.round(frame.bottom),
      w: Math.round(frame.width),
    },
    title: text(dialog.querySelector('h2')),
    text: text(dialog),
    selects: [...dialog.querySelectorAll('select')].map((select) => ({
      label: (select.labels?.[0]?.textContent ?? '').replace(/\s+/g, ' ').trim(),
      value: select.value,
      options: [...select.options]
        .filter((option) => option.value !== '')
        .map((option) => (option.textContent ?? '').trim()),
    })),
    radios: [...dialog.querySelectorAll('[role="radio"]')].map((radio) => ({
      label: (radio.textContent ?? '').trim(),
      chosen: radio.getAttribute('aria-checked') === 'true',
      off: radio.getAttribute('aria-disabled') === 'true',
    })),
    warning: note('apply-warning'),
    holds: note('holds'),
    moved: note('moved'),
    confirm: text(primary),
    facts: [...dialog.querySelectorAll('dt')].map((term) => [
      text(term),
      text(term.nextElementSibling),
    ]),
    confirmOff: primary !== null && primary.getAttribute('aria-disabled') === 'true',
    leaked: /value="(production|staging|review|sandbox|registry)"/.test(
      document.documentElement.outerHTML,
    ),
  };
};

/** What the host was asked by one of the page's changes of a binding, as `plugin:connection:slot:credential:apply`. */
const asked = async (page, name) =>
  page.evaluate(
    (call) =>
      window.__twin.calls
        .filter((entry) => entry.name === call)
        .map(
          (entry) =>
            `${entry.plugin}:${entry.connection}:${entry.slot}:${entry.credential ?? ''}:${entry.apply}`,
        ),
    name,
  );

/**
 * The short confirmations on screen: the toasts of the window's notices, as the words each says (its title and its line). A toast that was raised again with a count keeps its words in `data-text` and paints them from there, as the
 * notices do, so the words are read the way their own tests read them. One that is not drawn says nothing, so a toast with no width is not counted.
 */
const TOASTS_READ = () => {
  const words = (element) => element.getAttribute('data-text') ?? element.textContent ?? '';
  return [...document.querySelectorAll('[data-notices-part="toast"]')]
    .filter((toast) => toast.getBoundingClientRect().width > 0)
    .map((toast) =>
      [
        ...toast.querySelectorAll(
          '[data-notices-part="title"], [data-notices-part="message"] > span',
        ),
      ]
        .map(words)
        .join(' ')
        .replace(/\s+/g, ' ')
        .trim(),
    );
};

/**
 * A change ended: the list, the header and, where a credential is shown, the detail stay as they were, no panel takes the main area, and a short confirmation (a toast of the window's notices) says how it ended. What is wrong with it is said
 * as `confirm.stays` (what the main area is) and `confirm.toast` (what the window says), each with what it was and what was wanted. `side` is the list that is on screen: the credentials, or the connections.
 */
/** The name of the page's entry in the rail: its own, and after it the count of what needs a person when there is one (`Credentials, 9 need your action`). */
const ENTRY_NAME = /^Credentials(?:, \d+ needs? your action)?$/;

async function ended(page, fail, what, words, detail, side = 'Credentials') {
  let toasts = [];
  for (
    let turn = 0;
    turn < 40 && !toasts.some((toast) => words.every((word) => toast.includes(word)));
    turn += 1
  ) {
    await sleep(100);
    toasts = await page.evaluate(TOASTS_READ);
  }

  const view = await page.evaluate(READ);
  const region = await page.evaluate(
    (label) =>
      document.querySelector(`[role="region"][aria-label="${label}"]`)?.getBoundingClientRect()
        .width ?? 0,
    side,
  );
  if (view.state !== null)
    fail(
      'confirm.stays',
      `${what}: the main area is the panel "${view.state.text}" (wanted the list of ${side.toLowerCase()} to stay)`,
    );
  if (region < 200 || (view.list?.w ?? 0) < 200)
    fail(
      'confirm.stays',
      `${what}: the list of ${side.toLowerCase()} is ${region === 0 ? 'not drawn' : 'narrower than 200 px'} (wanted it drawn, as before the change)`,
    );
  if (detail && (view.detail === null || view.detail.w < 200))
    fail(
      'confirm.stays',
      `${what}: the detail is gone (wanted it, with the credential that was shown)`,
    );
  if (side === 'Credentials' && view.title !== 'Credentials')
    fail('confirm.stays', `${what}: the header says "${view.title}" (wanted Credentials)`);
  if (!toasts.some((toast) => words.every((word) => toast.includes(word))))
    fail(
      'confirm.toast',
      `${what}: the window's toasts are ${JSON.stringify(toasts)} (wanted one saying ${JSON.stringify(words)})`,
    );
}

/**
 * Binding a credential to a slot of a connection, replacing what a slot holds, and clearing one: the sheet's choices (the connections by name and only the slots that take the type), what the chosen slot holds now (a bind that replaces a credential says so, and its button says Replace), Apply (at the next start unless Now is chosen,
 * which only a connection that runs offers and which says it restarts it), the host asked once with what was chosen, a Change that another window made stale (said, and not made over it), and how each change ends, as a short confirmation (a toast) while the list, the detail and the header stay: bound, replaced (both named), saved but not started (with why), cleared.
 */
async function bindSection(browser, engine, viewportName, viewport, origin, plant, axe) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled');
  const sheet = page.locator(BIND_DIALOG);
  const read = async () => page.evaluate(BIND_READ, BIND_DIALOG);
  const arrives = async () =>
    page.waitForSelector(`${BIND_DIALOG}[open]`, { timeout: 4000 }).then(
      () => true,
      () => false,
    );
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const inWindow = (view) =>
    view.frame.w > 200 &&
    view.frame.x >= -1 &&
    view.frame.y >= -1 &&
    view.frame.r <= view.iw + 1 &&
    view.frame.b <= view.ih + 1;
  // A press that a fault may have made impossible fails the assertion and does not hang the run.
  const tried = async (locator) =>
    locator.click({ timeout: 3000 }).then(
      () => true,
      () => false,
    );
  const detailButton = async (credential, name) => {
    if (!(await page.evaluate(SELECT, credential))) return false;
    await sleep(150);
    if (
      !(await tried(
        page.locator('[data-cu-part="detail"]').getByRole('button', { name, exact: true }),
      ))
    )
      return false;
    return arrives();
  };
  const axeFail = async (what) => {
    const found = await axeOf(page, axe);
    if (found.length > 0)
      fail(
        'a11y.axe',
        `${what}: ${found.map((violation) => `${violation.id} (${violation.impact}, ${violation.nodes} nodes, first ${violation.first})`).join('; ')}`,
      );
  };
  try {
    for (const error of errors) fail('page.error', `bind: ${error}`);
    if (plant !== undefined) await plant(page);
    // A: ci-token to a slot nothing is bound to. The choices are the connections of its plugin by name and the slots that take a bearer token; nothing is said of what the slot holds; it applies at the next start, and Now is off for a connection that does not run.
    if (!(await detailButton('ci-token', 'Bind')))
      fail('scene.bind', 'the sheet is not open after Bind was pressed in the detail of ci-token');
    else {
      const first = await read();
      const lacks = [];
      const connections = { options: await connectionChoices(page, sheet) };
      const slots = first?.selects.find((select) => select.label.startsWith('Slot'));
      if (
        first === null ||
        first.title !== 'Bind credential' ||
        !inWindow(first) ||
        first.frame.w !== 440
      )
        lacks.push(
          `the sheet is ${JSON.stringify(first?.frame)} in a window of ${first?.iw} x ${first?.ih}, titled "${first?.title}" (wanted Bind credential, 440 px wide, inside the window)`,
        );
      if (
        [...(connections?.options ?? [])].sort().join() !==
          'Production,Review apps,Sandbox,Staging' ||
        slots?.options.join() !== 'api,deploy'
      )
        lacks.push(
          `the choices are ${JSON.stringify(first?.selects)} (wanted the four connections of Atlas Deploy by name, in any order, and the slots api and deploy, the ones that take a bearer token)`,
        );
      if (first?.leaked === true)
        lacks.push("a connection's key is in the markup of the page (wanted nowhere)");
      await chooseConnection(page, sheet, 'Review apps');
      await sheet.getByLabel(/^Slot/).selectOption({ label: 'deploy' });
      await sleep(150);
      const free = await read();
      const next = free?.radios.find((radio) => radio.label.startsWith('At next start'));
      const now = free?.radios.find((radio) => radio.label.startsWith('Now'));
      if (
        next === undefined ||
        !next.chosen ||
        now === undefined ||
        !now.off ||
        free?.warning !== null ||
        free.confirmOff ||
        free.confirm !== 'Bind' ||
        free.holds !== null
      )
        lacks.push(
          `Apply is ${JSON.stringify(free?.radios)}, the warning is ${JSON.stringify(free?.warning)}, the slot says ${JSON.stringify(free?.holds)} and the button is "${free?.confirm}" ${free?.confirmOff ? 'off' : 'on'} (wanted At next start chosen and Now off for a connection that does not run, no warning, nothing said of what the slot holds because it holds nothing, and Bind on)`,
        );
      if (lacks.length > 0) fail('scene.bind', lacks.join('; '));
      await axeFail('the sheet that binds, open');
      await shot('bind-sheet');
      await sheet.getByRole('button', { name: 'Bind', exact: true }).click();
      await ended(
        page,
        fail,
        'after Bind',
        ['Bound', 'The connection uses it from its next start.'],
        true,
      );
      const sent = await asked(page, 'bind');
      if (sent.join() !== 'atlas:review:deploy:cr-ci-token:next-start' || (await read()) !== null)
        fail(
          'scene.bind',
          `after Bind: the host was asked ${JSON.stringify(sent)} (wanted once: atlas:review:deploy:cr-ci-token:next-start) and the sheet is ${(await read()) === null ? 'gone' : 'open'} (wanted gone)`,
        );
      await axeFail('the window with the confirmation that the slot is bound');
      await shot('bind-done');
      const listed =
        (await page.evaluate(SELECT, 'ci-token')) &&
        (await page.evaluate(DETAIL_READ)).lists.some(
          (list) =>
            list.name === 'What uses this credential' &&
            list.items.some((item) => item.includes('Review apps')),
        );
      if (!listed)
        fail(
          'scene.bind',
          'after the bind the detail of ci-token does not say that Review apps uses it (wanted it)',
        );
    }

    // B: dev-login onto a slot that holds ci-token: the sheet says what a bind replaces beside its button, which keeps its one name, Bind, and the confirmation names both credentials.
    if (!(await detailButton('dev-login', 'Bind')))
      fail('scene.bind', 'the sheet is not open after Bind was pressed in the detail of dev-login');
    else {
      await chooseConnection(page, sheet, 'Staging');
      await sleep(150);
      const view = await read();
      const holding = 'Replaces ci-token';
      if (
        view === null ||
        view.holds === null ||
        view.holds.text !== holding ||
        view.holds.h < 12 ||
        view.confirm !== 'Bind' ||
        view.confirmOff
      )
        fail(
          'scene.bind',
          `the sheet says ${JSON.stringify(view?.holds)} beside its button, which is "${view?.confirm}" ${view?.confirmOff ? 'off' : 'on'} (wanted "${holding}" drawn, and Bind on: a bind that takes a slot off its credential says so, and the button keeps its one name)`,
        );
      await shot('bind-replace');
      if (!(await tried(sheet.getByRole('button', { name: 'Bind', exact: true }))))
        fail('scene.bind', 'Bind could not be pressed, for the slot that holds ci-token');
      else {
        await ended(
          page,
          fail,
          'after Replace',
          ['Replaced', 'dev-login replaces ci-token from its next start.'],
          true,
        );
        const sent = await asked(page, 'bind');
        if (sent.slice(1).join() !== 'atlas:staging:api:cr-dev-login:next-start')
          fail(
            'scene.bind',
            `after Replace: the host was asked ${JSON.stringify(sent.slice(1))} (wanted once more: atlas:staging:api:cr-dev-login:next-start)`,
          );
        await shot('bind-replaced');
      }
    }

    // C: a Change that another window made stale: another window binds the slot while the sheet is open; the sheet says so and the Change is not made over it.
    const before = (await asked(page, 'bind')).length;
    if (!(await page.evaluate(SELECT, 'ci-token')))
      fail('scene.bind', 'no row "ci-token" to show in the detail');
    else {
      await sleep(150);
      const opened =
        (await tried(
          page
            .locator('[data-cu-part="detail"]')
            .getByRole('button', { name: 'Change Production, slot api', exact: true }),
        )) && (await arrives());
      if (!opened)
        fail(
          'scene.bind',
          'the sheet is not open after Change was pressed on the line of Production, slot api, in the detail of ci-token',
        );
      else {
        await sheet.getByLabel(/^Credential/).selectOption({ label: 'deploy token' });
        await sleep(100);
        const fresh = await read();
        if (fresh === null || fresh.moved !== null || fresh.confirm !== 'Bind' || fresh.confirmOff)
          fail(
            'scene.bind',
            `the Change sheet says ${JSON.stringify(fresh?.moved)} and its button is "${fresh?.confirm}" ${fresh?.confirmOff ? 'off' : 'on'} before anything moved (wanted nothing said, and Bind on for another credential)`,
          );
        await page.evaluate(() =>
          window.__twin.client.bind('atlas', 'production', 'api', 'cr-active', 'next-start'),
        );
        await sleep(800);
        const stale = await read();
        const moved = 'Changed meanwhile. Now: deploy token.';
        if (
          stale === null ||
          stale.moved === null ||
          stale.moved.text !== moved ||
          stale.moved.h < 16 ||
          !stale.confirmOff
        )
          fail(
            'scene.bind',
            `after another window bound the slot the sheet says ${JSON.stringify(stale?.moved)} and its button is ${stale?.confirmOff ? 'off' : 'on'} (wanted "${moved}" drawn and Change off: it is not made over the other window's change)`,
          );
        await shot('bind-moved');
        await page.evaluate(
          (selector) => document.querySelector(`${selector} [data-ov-part="primary"]`)?.click(),
          BIND_DIALOG,
        );
        await sleep(300);
        const sent = await asked(page, 'bind');
        if (
          sent.length !== before + 1 ||
          sent[sent.length - 1] !== 'atlas:production:api:cr-active:next-start'
        )
          fail(
            'scene.bind',
            `the host was asked ${JSON.stringify(sent.slice(before))} after the other window's change and a press of Change (wanted only the other window's: atlas:production:api:cr-active:next-start)`,
          );
        await sheet.getByRole('button', { name: 'Cancel', exact: true }).click();
        await sleep(250);
      }
    }

    // D: Now, for a connection that runs, restarts it, and says so before; the host cannot start it on this credential: the change is saved and the panel says why, and names both credentials.
    await page.evaluate(() =>
      window.__twin.set({
        running: [['atlas', 'production']],
        restarts: { 'atlas/production': 'CREDENTIAL_TARGET_MISMATCH' },
      }),
    );
    if (!(await detailButton('dev-login', 'Bind')))
      fail(
        'scene.bind',
        'the sheet is not open after Bind was pressed in the detail of dev-login, the second time',
      );
    else {
      await chooseConnection(page, sheet, 'Production');
      await sleep(100);
      const before2 = await read();
      if (
        before2?.radios.find((radio) => radio.label.startsWith('Now'))?.off !== false ||
        before2.warning !== null
      )
        fail(
          'scene.bind',
          `Apply is ${JSON.stringify(before2?.radios)} and the warning is ${JSON.stringify(before2?.warning)} for a connection that runs (wanted Now on, and no warning until it is chosen)`,
        );
      await sheet.getByRole('radio', { name: 'Now', exact: true }).click();
      await sleep(150);
      const view = await read();
      const warning = 'Stops the connection and starts it again on this credential.';
      if (
        view === null ||
        view.warning === null ||
        view.warning.text !== warning ||
        view.warning.h < 16 ||
        view.radios.find((radio) => radio.label.startsWith('Now'))?.chosen !== true
      )
        fail(
          'scene.bind',
          `after Now was chosen the warning is ${JSON.stringify(view?.warning)} and Apply is ${JSON.stringify(view?.radios)} (wanted the warning "${warning}" drawn, and Now chosen)`,
        );
      await shot('bind-now');
      if (!(await tried(sheet.getByRole('button', { name: 'Bind', exact: true }))))
        fail('scene.bind', 'Bind could not be pressed, for Now');
      else {
        await ended(
          page,
          fail,
          'after Replace with Now',
          [
            "Saved, but it didn't start",
            'Approved for another server. dev-login replaced deploy token.',
          ],
          true,
        );
        const sent = await asked(page, 'bind');
        if (
          sent.length !== before + 2 ||
          sent[sent.length - 1] !== 'atlas:production:api:cr-dev-login:now'
        )
          fail(
            'scene.bind',
            `after Replace with Now: the host was asked ${JSON.stringify(sent.slice(before + 1))} (wanted once more: atlas:production:api:cr-dev-login:now)`,
          );
        await shot('bind-failed');
      }
    }

    // E: a binding whose credential is gone is cleared from its connection's line: the sheet names what it clears, and the host is asked once.
    if (!(await page.evaluate(SELECT, 'Missing credential')))
      fail('scene.bind', 'no row "Missing credential" to show in the detail');
    else {
      await sleep(150);
      await page
        .locator('[data-cu-part="detail"]')
        .getByRole('button', { name: 'Clear Unlisted connection, slot api', exact: true })
        .click();
      if (!(await arrives()))
        fail(
          'scene.bind',
          'the sheet is not open after Clear was pressed on the line of the connection that uses Missing credential',
        );
      else {
        const view = await read();
        const lacks = [];
        if (
          view === null ||
          view.title !== 'Clear credential' ||
          !inWindow(view) ||
          view.facts.map((fact) => fact.join(': ')).join() !==
            'Connection: Unlisted connection,Slot: api'
        )
          lacks.push(
            `the sheet is titled "${view?.title}" and reads ${JSON.stringify(view?.facts)} (wanted Clear credential, inside the window, naming the connection Unlisted connection and the slot api)`,
          );
        if (lacks.length > 0) fail('scene.bind', lacks.join('; '));
        await shot('bind-clear');
        await sheet.getByRole('button', { name: 'Clear', exact: true }).click();
        await ended(
          page,
          fail,
          'after Clear',
          ['Cleared', 'The connection has none from its next start.'],
          false,
        );
        const cleared = await asked(page, 'unbind');
        if (cleared.join() !== 'atlas:legacy:api::next-start')
          fail(
            'scene.bind',
            `after Clear: the host was asked to clear ${JSON.stringify(cleared)} (wanted once: atlas:legacy:api::next-start)`,
          );
        if (await page.evaluate(SELECT, 'Missing credential'))
          fail(
            'scene.bind',
            'after the clear Missing credential is still on the list (wanted gone)',
          );
      }
    }

    // F: a bind the host refuses says why in the sheet, in the host's own sentence: the sheet stays open with what was chosen, no confirmation says it, and the list and the detail stay.
    const refusal = {
      type: 'omniview:validation',
      code: 'CREDENTIAL_BINDING_TYPE_MISMATCH',
      title: 'Credential operation failed',
      status: 422,
      detail: 'The slot does not take a credential of this type.',
    };
    await page.evaluate(
      (error) => window.__twin.fail('bind', 'atlas', new Error(JSON.stringify(error))),
      refusal,
    );
    if (!(await detailButton('ci-token', 'Bind')))
      fail(
        'scene.bind',
        'the sheet is not open after Bind was pressed in the detail of ci-token, for the bind the host refuses',
      );
    else {
      await chooseConnection(page, sheet, 'Staging');
      await sheet.getByLabel(/^Slot/).selectOption({ label: 'deploy' });
      await sleep(150);
      await sheet.getByRole('button', { name: 'Bind', exact: true }).click();
      await sleep(600);
      const view = await read();
      const refused = await page
        .locator(`${BIND_DIALOG} [data-cu-part="refused"]`)
        .innerText({ timeout: 2000 })
        .catch(() => '');
      const toasts = await page.evaluate(TOASTS_READ);
      const main = await page.evaluate(READ);
      const lacks = [];
      if (view === null) lacks.push('the sheet is gone (wanted it open, with what was chosen)');
      if (!refused.includes(refusal.detail))
        lacks.push(
          `the sheet says ${JSON.stringify(refused)} (wanted the host's sentence "${refusal.detail}")`,
        );
      if (toasts.some((toast) => toast.includes(refusal.detail) || toast.includes("Couldn't bind")))
        lacks.push(
          `a confirmation says it too: ${JSON.stringify(toasts)} (wanted the sheet alone)`,
        );
      if (main.state !== null || !main.hasTable || main.detail === null)
        lacks.push(
          `the main area is ${main.state === null ? 'the list' : `the panel "${main.state.text}"`} with ${main.detail === null ? 'no detail' : 'the detail'} (wanted the list and the detail, as before)`,
        );
      if (lacks.length > 0)
        fail('scene.bind', `after a bind the host refused: ${lacks.join('; ')}`);
      await shot('bind-refused');
      await sheet.getByRole('button', { name: 'Cancel', exact: true }).click();
      await sleep(250);
    }
  } finally {
    await context.close();
  }

  return out;
}

const ISSUED_DIALOG = 'dialog[data-cu-part="issued"]';
const ISSUER_TOKENS = 'Delta Vault \u00b7 tokens \u00b7 Bearer token';

/** What the sheet that makes an issued credential says and holds now, or null when it is not open: its frame in the window, its title, each select with what it holds and its options (and whether each is off), its text fields, the list of candidates (its height and what each row says), the notice of a failed ask and whether Create is off. */
const ISSUED_READ = (selector) => {
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const frame = (dialog.querySelector('[data-ov-part="frame"]') ?? dialog).getBoundingClientRect();
  const text = (element) =>
    element === null ? '' : (element.innerText ?? '').replace(/\s+/g, ' ').trim();
  const list = dialog.querySelector('[aria-label="Candidates"]');
  const primary = dialog.querySelector('[data-ov-part="primary"]');
  const failed = dialog.querySelector('[data-cu-part="candidates-failed"]');
  return {
    iw: window.innerWidth,
    ih: window.innerHeight,
    frame: {
      x: Math.round(frame.left),
      y: Math.round(frame.top),
      r: Math.round(frame.right),
      b: Math.round(frame.bottom),
      w: Math.round(frame.width),
    },
    title: text(dialog.querySelector('h2')),
    selects: [...dialog.querySelectorAll('select')].map((select) => ({
      label: (select.labels?.[0]?.textContent ?? '').replace(/\s+/g, ' ').trim(),
      value: select.value,
      options: [...select.options]
        .filter((option) => option.value !== '')
        .map((option) => ({ label: (option.textContent ?? '').trim(), off: option.disabled })),
    })),
    fields: [...dialog.querySelectorAll('input')].map((input) =>
      (input.labels?.[0]?.textContent ?? '').replace(/\s+/g, ' ').trim(),
    ),
    candidates:
      list === null
        ? null
        : {
            h: Math.round(list.getBoundingClientRect().height),
            items: [...list.querySelectorAll('li')].map((item) => text(item)),
          },
    failed: failed === null ? null : text(failed),
    messages: [...dialog.querySelectorAll('[data-ov-part="message"]')]
      .map((element) => text(element))
      .filter((line) => line !== ''),
    createOff: primary !== null && primary.getAttribute('aria-disabled') === 'true',
  };
};

/** The recipes the host was asked to keep, as the page sent them. */
const KEPT = async (page) =>
  page.evaluate(() =>
    window.__twin.calls
      .filter((call) => call.name === 'createIssued')
      .map((call) =>
        JSON.stringify({
          plugin: call.plugin,
          issuer: call.issuer,
          candidate: call.candidate,
          label: call.label,
          seconds: call.seconds,
          parameters: call.parameters,
          inputs: call.inputs,
        }),
      ),
  );

/** An issued credential made from an issuer's candidate, and asking an issuer again: the sheet's choices (the issuers the host does not serve are listed and cannot be chosen; only the plugin that has a slot for what the issuer makes), the candidates in the order a person reads them, the issuer's own settings and the credential it reads, the host asked once with exactly what was chosen, nothing issued yet said in the main area, a failed ask of the issuer said in the host's words and asked again, and Ask again for a credential the host stopped asking for. */
async function issuedSection(browser, engine, viewportName, viewport, origin, plant, axe) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled');
  const sheet = page.locator(ISSUED_DIALOG);
  const read = async () => page.evaluate(ISSUED_READ, ISSUED_DIALOG);
  const arrives = async () =>
    page.waitForSelector(`${ISSUED_DIALOG}[open]`, { timeout: 4000 }).then(
      () => true,
      () => false,
    );
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const inWindow = (view) =>
    view.frame.w > 200 &&
    view.frame.x >= -1 &&
    view.frame.y >= -1 &&
    view.frame.r <= view.iw + 1 &&
    view.frame.b <= view.ih + 1;
  // A press that a fault may have made impossible fails the assertion and does not hang the run.
  const tried = async (locator) =>
    locator.click({ timeout: 3000 }).then(
      () => true,
      () => false,
    );
  const open = async () => {
    if (!(await tried(page.getByRole('button', { name: 'New issued credential', exact: true }))))
      return false;
    return arrives();
  };
  const choose = async (issuer) => {
    await sheet.getByLabel(/^Issuer/).selectOption({ label: issuer });
    await sleep(500);
  };
  const flip = (value) => (value ? 'on' : 'off');
  try {
    for (const error of errors) fail('page.error', `issued: ${error}`);
    if (plant !== undefined) await plant(page);
    // A: the sheet, filled as a person would, and the recipe it makes.
    if (!(await open()))
      fail('scene.issued', 'the sheet is not open after New issued credential was pressed');
    else {
      const first = await read();
      const lacks = [];
      const issuers = first?.selects.find((select) => select.label.startsWith('Issuer'));
      const want = [
        [ISSUER_TOKENS, false],
        ['Delta Vault \u00b7 certs \u00b7 X.509 certificate', false],
        ['Delta Vault \u00b7 sso \u00b7 Bearer token (may ask you to sign in)', true],
        [
          "Delta Vault \u00b7 burst \u00b7 Bearer token (revokes what it makes, in a way Omniview can't use yet)",
          true,
        ],
      ];
      if (
        first === null ||
        first.title !== 'New issued credential' ||
        !inWindow(first) ||
        first.frame.w !== 640
      )
        lacks.push(
          `the sheet is ${JSON.stringify(first?.frame)} in a window of ${first?.iw} x ${first?.ih}, titled "${first?.title}" (wanted New issued credential, 640 px wide, inside the window)`,
        );
      if (
        JSON.stringify(issuers?.options.map((option) => [option.label, option.off])) !==
        JSON.stringify(want)
      )
        lacks.push(
          `the issuers are ${JSON.stringify(issuers?.options)} (wanted ${JSON.stringify(want)}: the two the host does not serve are listed with why and off)`,
        );
      if (first?.createOff !== true) lacks.push('Create is on with nothing chosen (wanted off)');
      await choose(ISSUER_TOKENS);
      const chosen = await read();
      const plugins = chosen?.selects.find((select) => select.label.startsWith('For plugin'));
      const login = chosen?.selects.find((select) => select.label.startsWith('login'));
      const wantRows = [
        'Read-only auditor Vault role auditor \u00b7 level 1 of vault \u00b7 audience: https://audit.example \u00b7 region: eu',
        'Deploy robot Vault role deploy-robot \u00b7 level 3 of vault \u00b7 audience: https://deploy.example',
        'Ad hoc token Typed by an operator',
      ];
      if (
        chosen?.candidates == null ||
        JSON.stringify(chosen.candidates.items) !== JSON.stringify(wantRows) ||
        chosen.candidates.h < 60
      )
        lacks.push(
          `the candidates are ${JSON.stringify(chosen?.candidates)} (wanted ${JSON.stringify(wantRows)}, drawn: 60 px tall at least)`,
        );
      if (
        JSON.stringify(plugins?.options.map((option) => [option.label, option.off])) !==
          JSON.stringify([
            ['Atlas Deploy', false],
            ['Borealis Registry', true],
            ['Delta Vault', true],
          ]) ||
        plugins?.value !== 'atlas'
      )
        lacks.push(
          `the plugins are ${JSON.stringify(plugins?.options)} holding "${plugins?.value}" (wanted Atlas Deploy, the one with a slot for a bearer token, chosen, and the others off)`,
        );
      if (
        !chosen?.fields.some((field) => field.startsWith('audience')) ||
        !chosen.fields.some((field) => field.startsWith('scope')) ||
        login?.options.map((option) => option.label).join() !== 'vault login \u00b7 Needs attention'
      )
        lacks.push(
          `the issuer's settings are ${JSON.stringify(chosen?.fields)} and the credentials it reads ${JSON.stringify(login?.options)} (wanted audience and scope, and the credentials it reads: vault login \u00b7 Needs attention)`,
        );
      const picked = await tried(
        sheet
          .getByRole('list', { name: 'Candidates' })
          .getByRole('button', { name: /Deploy robot/ }),
      );
      if (!picked) lacks.push('Deploy robot could not be chosen in the list of candidates');
      await sheet.getByLabel(/^audience/).fill('https://deploy.example');
      await sheet
        .getByLabel(/^login/)
        .selectOption({ label: 'vault login \u00b7 Needs attention' });
      await sheet.getByLabel(/^Name/).fill('ci robot');
      await sheet.getByLabel(/^Longest lease/).selectOption({ label: '15 minutes' });
      await sleep(150);
      const filled = await read();
      if (picked && filled?.createOff !== false)
        lacks.push('Create is off with everything chosen and typed (wanted on)');
      if (lacks.length > 0) fail('scene.issued', lacks.join('; '));
      const violations = await axeOf(page, axe);
      if (violations.length > 0)
        fail(
          'a11y.axe',
          `the sheet that makes an issued credential, open: ${violations.map((violation) => `${violation.id} (${violation.impact}, ${violation.nodes} nodes, first ${violation.first})`).join('; ')}`,
        );
      await shot('issued-sheet');
      if (picked) {
        await sheet.getByRole('button', { name: 'Create', exact: true }).click();
        await ended(
          page,
          fail,
          'after Create',
          ['Created', "Nothing is issued yet. The issuer is asked at a connection's start."],
          true,
        );
        const wrong = [];
        const kept = await KEPT(page);
        const wanted = JSON.stringify({
          plugin: 'atlas',
          issuer: 'tokens',
          candidate: 'renewable',
          label: 'ci robot',
          seconds: 900,
          parameters: { audience: 'https://deploy.example' },
          inputs: { login: 'cr-vault-login' },
        });
        if (kept.join('|') !== wanted)
          wrong.push(`the host was asked to keep ${JSON.stringify(kept)} (wanted once: ${wanted})`);
        if ((await read()) !== null) wrong.push('the sheet is open (wanted gone)');
        if (wrong.length > 0) fail('scene.issued', `after Create: ${wrong.join('; ')}`);
        await shot('issued-created');
        await page
          .waitForSelector('[data-cu-part="detail"] h2', { timeout: 4000 })
          .catch(() => undefined);
        await sleep(300);
        const detail = await page.evaluate(DETAIL_READ);
        const bind = await page
          .locator('[data-cu-part="detail"]')
          .getByRole('button', { name: 'Bind', exact: true })
          .count();
        if (detail === null || detail.heading !== 'ci robot' || bind !== 1)
          fail(
            'scene.issued',
            `after Create the detail is "${detail?.heading}" with ${bind} Bind buttons (wanted the credential that was made, ci robot, with Bind)`,
          );
      }
    }

    // A2: a setting the host would refuse is refused here before anything is sent, by its own field and in the page's words; one that the host keeps is sent as it was typed, with its spaces (the host does not trim).
    if (!(await open()))
      fail(
        'scene.issued',
        'the sheet is not open after New issued credential was pressed, for the settings',
      );
    else {
      await choose(ISSUER_TOKENS);
      const picked = await tried(
        sheet
          .getByRole('list', { name: 'Candidates' })
          .getByRole('button', { name: /Deploy robot/ }),
      );
      await sheet
        .getByLabel(/^login/)
        .selectOption({ label: 'vault login \u00b7 Needs attention' });
      await sheet.getByLabel(/^Name/).fill('ci robot two');
      const before = (await KEPT(page)).length;
      await sheet.getByLabel(/^audience/).fill('https://deploy.example/a\u00a0b');
      const pressed = await tried(sheet.getByRole('button', { name: 'Create', exact: true }));
      await sleep(250);
      const view = await read();
      const line = 'Not valid. Use plain text and ordinary spaces.';
      const sent = (await KEPT(page)).length - before;
      if (!picked || !pressed || view === null || !view.messages.includes(line) || sent !== 0)
        fail(
          'scene.issued',
          `a setting with a no-break space: the sheet says ${JSON.stringify(view?.messages)} and the host was asked ${sent} times (wanted "${line}" drawn by the field, and nothing sent: the host refuses a character that is not printable, and a no-break space is not)`,
        );
      await shot('issued-invalid');
      await sheet.getByLabel(/^audience/).fill(' https://deploy.example ');
      const again = await tried(sheet.getByRole('button', { name: 'Create', exact: true }));
      await ended(
        page,
        fail,
        'after Create with a setting that has spaces at its ends',
        ['Created', "Nothing is issued yet. The issuer is asked at a connection's start."],
        true,
      );
      const wrong = [];
      const kept = (await KEPT(page)).slice(before);
      const wanted = JSON.stringify({
        plugin: 'atlas',
        issuer: 'tokens',
        candidate: 'renewable',
        label: 'ci robot two',
        seconds: 0,
        parameters: { audience: ' https://deploy.example ' },
        inputs: { login: 'cr-vault-login' },
      });
      if (!again || kept.join('|') !== wanted)
        wrong.push(
          `the host was asked to keep ${JSON.stringify(kept)} (wanted once: ${wanted}, the setting with its spaces)`,
        );
      if (wrong.length > 0)
        fail(
          'scene.issued',
          `after Create with a setting that has spaces at its ends: ${wrong.join('; ')}`,
        );
      await sleep(300);
    }

    // B: an issuer that does not answer: the host's own words, no candidate, Create off, and the issuer is asked again.
    const failure = {
      type: 'omniview:credential/issuer',
      code: 'CREDENTIAL_ISSUER_FAILED',
      title: 'Credential operation failed',
      status: 502,
      detail: 'The issuer did not answer. Try again.',
    };
    await page.evaluate(
      (error) => window.__twin.fail('candidates', 'delta-vault', new Error(JSON.stringify(error))),
      failure,
    );
    if (!(await open()))
      fail(
        'scene.issued',
        'the sheet is not open after New issued credential was pressed, the second time',
      );
    else {
      await choose(ISSUER_TOKENS);
      const view = await read();
      if (
        view === null ||
        view.failed !== 'The issuer did not answer. Try again.' ||
        view.candidates !== null ||
        !view.createOff
      )
        fail(
          'scene.issued',
          `an issuer that did not answer: the notice says ${JSON.stringify(view?.failed)}, the candidates are ${JSON.stringify(view?.candidates)} and Create is ${flip(!view?.createOff)} (wanted the host's words, no list, and Create off)`,
        );
      await shot('issued-failed');
      await page.evaluate(() => window.__twin.fail('candidates', 'delta-vault', undefined));
      await sheet.getByRole('button', { name: 'Try again', exact: true }).click();
      await sleep(500);
      const again = await read();
      if (
        again === null ||
        again.failed !== null ||
        again.candidates === null ||
        again.candidates.items.length !== 3
      )
        fail(
          'scene.issued',
          `after Try again the notice is ${JSON.stringify(again?.failed)} and the candidates ${JSON.stringify(again?.candidates?.items.length)} (wanted none, and three candidates)`,
        );
      await sheet.getByRole('button', { name: 'Cancel', exact: true }).click();
      await sleep(250);
    }

    // C0: where the credential an input reads was deleted, asking cannot help: no Ask again, and a new issued credential is offered instead, which opens the sheet that makes one.
    if (!(await page.evaluate(SELECT, 'release token')))
      fail('scene.issued', 'no row "release token" to show in the detail');
    else {
      await sleep(150);
      const detail = page.locator('[data-cu-part="detail"]');
      const again = await detail.getByRole('button', { name: 'Ask again', exact: true }).count();
      const fresh = await detail
        .getByRole('button', { name: 'New issued credential', exact: true })
        .count();
      if (again !== 0 || fresh !== 1)
        fail(
          'scene.issued',
          `the detail of release token, whose input was deleted, has ${again} Ask again and ${fresh} New issued credential buttons (wanted none, and one: only another recipe can be served)`,
        );
      await shot('issued-recreate');
    }

    // C: Ask again, for a credential the host stopped asking the issuer for, whatever stopped it but a deleted input (the host's word of why is moved to a refusal first). Then the host refuses it: the detail says so under its actions, where the button was pressed, in the host's own line (a toast alone leaves the detail silent); and the line goes when the host answers the next time.
    await page.evaluate(() => {
      window.__lease('atlas', 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA', { failure: 'refused' });
      window.__twin.emit({
        kind: 'lease',
        plugin: 'atlas',
        credential: 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA',
      });
    });
    await sleep(900);
    if (!(await page.evaluate(SELECT, 'release token')))
      fail('scene.issued', 'no row "release token" to show in the detail');
    else {
      await sleep(150);
      await page.evaluate(() =>
        window.__twin.fail(
          'resetRecipe',
          'atlas',
          new Error(
            JSON.stringify({
              type: 'omniview:resource/not-found',
              code: 'CREDENTIAL_NOT_FOUND',
              title: 'Credential operation failed',
              status: 404,
              detail: 'The credential was not found.',
            }),
          ),
        ),
      );
      const refusedAsk = await tried(
        page
          .locator('[data-cu-part="detail"]')
          .getByRole('button', { name: 'Ask again', exact: true }),
      );
      await sleep(500);
      const said = await page.evaluate(() => {
        const note = document.querySelector('[data-cu-part="detail"] [data-cu-part="ask-refused"]');
        if (note === null) return null;
        const box = note.getBoundingClientRect();
        const actions = document
          .querySelector('[data-cu-part="detail"] [data-cu-part="actions"]')
          ?.getBoundingClientRect();
        return {
          text: (note.innerText ?? '').replace(/\s+/g, ' ').trim(),
          drawn: box.width > 0 && box.height > 0,
          under: actions !== undefined && box.top >= actions.bottom - 1,
        };
      });
      if (
        !refusedAsk ||
        said === null ||
        !said.drawn ||
        !said.under ||
        !said.text.includes('The credential was not found.')
      )
        fail(
          'scene.issued',
          `Ask again refused by the host: the detail says ${JSON.stringify(said)} (wanted the host's line, drawn under the actions of the detail)`,
        );
      await shot('issued-ask-refused');
      await page.evaluate(() => window.__twin.fail('resetRecipe', 'atlas', undefined));
      const asking = await tried(
        page
          .locator('[data-cu-part="detail"]')
          .getByRole('button', { name: 'Ask again', exact: true }),
      );
      if (!asking)
        fail('scene.issued', 'Ask again could not be pressed in the detail of release token');
      else {
        await ended(
          page,
          fail,
          'after Ask again',
          ['Asking again', 'The issuer is asked for a lease again.'],
          true,
        );
        const wrong = [];
        const sent = await page.evaluate(() =>
          window.__twin.calls
            .filter((call) => call.name === 'resetRecipe')
            .map((call) => `${call.plugin}:${call.id}`),
        );
        if (
          sent.join() !==
          'atlas:issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA,atlas:issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA'
        )
          wrong.push(
            `the host was asked ${JSON.stringify(sent)} (wanted twice: refused, then answered: atlas:issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA)`,
          );
        if (
          (await page.locator('[data-cu-part="detail"] [data-cu-part="ask-refused"]').count()) !== 0
        )
          wrong.push('the line of the refusal is still in the detail after the host answered');
        if (wrong.length > 0) fail('scene.issued', `after Ask again: ${wrong.join('; ')}`);
        await shot('issued-again');
      }
    }

    // D: what the connections that use a credential say. A connection's own state is the window's (Connected, Disconnected) and the lease's is the credential's: they are said beside each other, in the host's meaning, and made no one verdict that the page does not know. A lease that ended (no other made yet) or was never made (none held) does not turn a connection into one that cannot authenticate. Where the host cannot serve at all (a credential its service rejected), the connection says it cannot authenticate, whatever it last said of itself.
    await page.evaluate(() =>
      Promise.all([
        window.__twin.client.bind('atlas', 'production', 'deploy', 'cr-expired', 'next-start'),
        window.__twin.client.bind('atlas', 'staging', 'deploy', 'cr-idle', 'next-start'),
        window.__twin.client.bind('atlas', 'production', 'api', 'cr-mesh-cert', 'next-start'),
      ]),
    );
    await sleep(900);
    const USED = [
      [
        'audit token',
        ['Production', 'Connected', 'Lease ended', 'Slot deploy'],
        ["Can't authenticate"],
      ],
      [
        'nightly job',
        ['Staging', 'Disconnected', 'No lease', 'Slot deploy'],
        ["Can't authenticate"],
      ],
      ['mesh client certificate', ['Production', "Can't authenticate", 'Slot api'], ['Connected']],
    ];
    for (const [name, wanted, unwanted] of USED) {
      if (!(await page.evaluate(SELECT, name))) {
        fail('scene.used', `no row "${name}" to show in the detail`);
        continue;
      }

      await sleep(150);
      const lists = (await page.evaluate(DETAIL_READ))?.lists ?? [];
      const items = lists.find((list) => list.name === 'What uses this credential')?.items ?? [];
      const line = items.find((item) => item.startsWith(wanted[0])) ?? '';
      if (
        wanted.some((word) => !line.includes(word)) ||
        unwanted.some((word) => line.includes(word))
      )
        fail(
          'scene.used',
          `the connection that uses ${name} says ${JSON.stringify(items)} (wanted one line with ${JSON.stringify(wanted)} and none of ${JSON.stringify(unwanted)})`,
        );
      if (name === 'audit token') await shot('issued-used');
    }
  } finally {
    await context.close();
  }

  return out;
}

const SLOT_ROWS = [
  'Main registry, slot login',
  'Production, slot api',
  'Production, slot deploy',
  'Review apps, slot api',
  'Review apps, slot deploy',
  'Sandbox',
  'Sandbox, slot api',
  'Sandbox, slot deploy',
  'Staging, slot api',
  'Staging, slot deploy',
  'Unlisted connection, slot api',
];

/** The connections' side as the page shows it: every row of its table (read by scrolling the table through), the page's title and commands, the boxes of the list and the detail, the detail's words and whether a connection's key is anywhere in the markup. Null when the side is not on screen. */
const SLOTS_READ = async () => {
  const region = document.querySelector('[role="region"][aria-label="Connections"]');
  if (region === null) return null;
  const frame = async () =>
    new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const text = (element) =>
    element === null ? '' : (element.innerText ?? '').replace(/\s+/g, ' ').trim();
  const scroller =
    [region, ...region.querySelectorAll('*')].find(
      (element) =>
        element.scrollHeight > element.clientHeight + 1 &&
        ['auto', 'scroll'].includes(getComputedStyle(element).overflowY),
    ) ?? region;
  const seen = new Map();
  const take = () => {
    for (const row of region.querySelectorAll('tr')) {
      const label = row
        .querySelector('button[aria-label^="Show details of "]')
        ?.getAttribute('aria-label');
      if (label !== null && label !== undefined)
        seen.set(label.slice('Show details of '.length), text(row));
    }
  };
  scroller.scrollTop = 0;
  await frame();
  take();
  for (
    let step = 0;
    step < 60 && scroller.scrollTop + scroller.clientHeight < scroller.scrollHeight - 1;
    step += 1
  ) {
    scroller.scrollTop += Math.max(40, scroller.clientHeight - 60);
    await frame();
    take();
  }

  scroller.scrollTop = 0;
  await frame();
  const rect = (element) =>
    element === null
      ? null
      : (({ x, y, width, height, right }) => ({
          x: Math.round(x),
          y: Math.round(y),
          w: Math.round(width),
          h: Math.round(height),
          r: Math.round(right),
        }))(element.getBoundingClientRect());
  const detail = document.querySelector('[data-cu-part="detail"]');
  return {
    rows: [...seen],
    title: text(document.querySelector('[data-cu-page] h1')),
    buttons: [...document.querySelectorAll('[data-cu-page] button')].map(
      (button) => button.getAttribute('aria-label') ?? text(button),
    ),
    list: rect(document.querySelector('[data-cu-part="list"]')),
    detail: rect(detail),
    detailLabel: detail?.getAttribute('aria-label') ?? '',
    detailHeading: text(detail === null ? null : detail.querySelector('h2')),
    detailText: text(detail),
    actions: [...(detail?.querySelectorAll('[data-cu-part="actions"] button') ?? [])].map(
      (button) => text(button),
    ),
    doc: { sw: document.documentElement.scrollWidth, iw: window.innerWidth },
    leaked: /(production|staging|review|sandbox|legacy)/.test(document.documentElement.outerHTML),
  };
};

/** The connections' side: the slots of each connection by name with what is bound to each, and choosing a credential for a slot nothing is bound to (the sheet, the host asked once, a short confirmation that it is bound, and the slot bound with the side still on screen). */
async function connectionsSection(browser, engine, viewportName, viewport, origin, plant, axe) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled');
  const sheet = page.locator(BIND_DIALOG);
  const read = async () => page.evaluate(SLOTS_READ);
  const arrives = async () =>
    page.waitForSelector(`${BIND_DIALOG}[open]`, { timeout: 4000 }).then(
      () => true,
      () => false,
    );
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const show = async (label) => {
    await page
      .locator('[role="region"][aria-label="Connections"]')
      .getByRole('button', { name: `Show details of ${label}`, exact: true })
      .click({ timeout: 4000 });
    await sleep(200);
  };
  try {
    for (const error of errors) fail('page.error', `connections: ${error}`);
    await page.getByRole('button', { name: 'Connections', exact: true }).click();
    await page
      .waitForSelector(
        '[role="region"][aria-label="Connections"] tbody tr, [role="region"][aria-label="Connections"] [data-ov-part="row"]',
        { timeout: 4000 },
      )
      .catch(() => undefined);
    await sleep(500);
    if (plant !== undefined) await plant(page);
    const view = await read();
    const lacks = [];
    if (view === null)
      fail(
        'scene.connections',
        "the connections' table is not on the page after Connections was pressed",
      );
    else {
      const rows = new Map(view.rows);
      if (view.rows.map(([label]) => label).join('|') !== SLOT_ROWS.join('|'))
        lacks.push(
          `the rows are ${JSON.stringify(view.rows.map(([label]) => label))} (wanted ${JSON.stringify(SLOT_ROWS)})`,
        );
      for (const [label, words] of [
        ['Production, slot api', ['ci-token', 'Ready']],
        ['Review apps, slot deploy', ['Not bound']],
        ['Unlisted connection, slot api', ['Missing']],
        ['Sandbox', ['Damaged']],
      ]) {
        if (words.some((word) => !(rows.get(label) ?? '').includes(word)))
          lacks.push(
            `the row "${label}" says "${rows.get(label)}" (wanted ${JSON.stringify(words)})`,
          );
      }

      if (
        view.title !== 'Connections' ||
        !view.buttons.includes('Credentials') ||
        view.buttons.includes('New credential')
      )
        lacks.push(
          `the page's title is "${view.title}" and its buttons are ${JSON.stringify(view.buttons.slice(0, 6))} (wanted Connections, with a command back to the Credentials and no New credential)`,
        );
      if (
        view.detail === null ||
        view.list === null ||
        view.detail.w !== 360 ||
        view.list.r > view.detail.x ||
        view.detail.h < 300 ||
        view.doc.sw > view.doc.iw
      )
        lacks.push(
          `the list is ${JSON.stringify(view.list)}, the detail ${JSON.stringify(view.detail)} and the document ${JSON.stringify(view.doc)} (wanted a 360 px detail right of the list, 300 px tall at least, and no sideways scroll)`,
        );
      if (view.detailLabel !== 'Slot details' || view.detailHeading !== 'Main registry')
        lacks.push(
          `the detail is "${view.detailLabel}" of "${view.detailHeading}" (wanted the slot details of the first row, Main registry)`,
        );
      if (view.leaked)
        lacks.push(
          "a connection's key is in the markup of the page (wanted nowhere: only its name)",
        );
      if (lacks.length > 0) fail('scene.connections', lacks.join('; '));
      const violations = await axeOf(page, axe);
      if (violations.length > 0)
        fail(
          'a11y.axe',
          `the connections' side: ${violations.map((violation) => `${violation.id} (${violation.impact}, ${violation.nodes} nodes, first ${violation.first})`).join('; ')}`,
        );
      await shot('connections-list');
    }

    // Choosing a credential for a slot nothing is bound to: the detail's Choose…, the sheet that binds, one call, the confirmation, and the slot bound.
    await show('Review apps, slot deploy');
    const detail = await read();
    if (
      detail === null ||
      detail.detailHeading !== 'Review apps' ||
      detail.actions.join() !== 'Choose…'
    )
      fail(
        'scene.connections',
        `the detail of Review apps, slot deploy is "${detail?.detailHeading}" with the actions ${JSON.stringify(detail?.actions)} (wanted Review apps, with Choose… alone: nothing is bound to clear)`,
      );
    else {
      const chosen = await page
        .locator('[data-cu-part="detail"]')
        .getByRole('button', { name: 'Choose…', exact: true })
        .click({ timeout: 3000 })
        .then(
          () => true,
          () => false,
        );
      if (!chosen || !(await arrives()))
        fail(
          'scene.connections',
          `the sheet is not open after Choose… was pressed in the detail of Review apps, slot deploy (the button ${chosen ? 'was' : 'could not be'} pressed)`,
        );
      else {
        const sheetView = await page.evaluate(BIND_READ, BIND_DIALOG);
        const credentials = sheetView?.selects.find((select) =>
          select.label.startsWith('Credential'),
        );
        const problems = [];
        if (
          sheetView === null ||
          sheetView.title !== 'Bind credential' ||
          sheetView.facts.map((fact) => fact.join(': ')).join() !==
            'Connection: Review apps,Slot: deploy' ||
          sheetView.frame.w !== 440
        )
          problems.push(
            `the sheet is "${sheetView?.title}" reading ${JSON.stringify(sheetView?.facts)}, ${sheetView?.frame.w} px wide (wanted Bind credential, 440 px, reading the connection Review apps and the slot deploy)`,
          );
        if (
          credentials === undefined ||
          !credentials.options.includes('ci-token') ||
          credentials.options.includes('dev-login')
        )
          problems.push(
            `the credentials offered are ${JSON.stringify(credentials?.options)} (wanted those the slot deploy takes: ci-token among them, dev-login not)`,
          );
        if (sheetView?.leaked === true)
          problems.push("a connection's key is in the markup of the page (wanted nowhere)");
        if (problems.length > 0) fail('scene.connections', problems.join('; '));
        await shot('connections-choose');
        await sheet.getByLabel(/^Credential/).selectOption({ label: 'ci-token' });
        await sleep(100);
        await sheet.getByRole('button', { name: 'Bind', exact: true }).click();
        await ended(
          page,
          fail,
          'after Bind',
          ['Bound', 'The connection uses it from its next start.'],
          false,
          'Connections',
        );
        const sent = await asked(page, 'bind');
        if (sent.join() !== 'atlas:review:deploy:cr-ci-token:next-start')
          fail(
            'scene.connections',
            `after Bind: the host was asked ${JSON.stringify(sent)} (wanted once: atlas:review:deploy:cr-ci-token:next-start)`,
          );
        await sleep(400);
        const after = await read();
        if (
          after === null ||
          !(new Map(after.rows).get('Review apps, slot deploy') ?? '').includes('ci-token')
        )
          fail(
            'scene.connections',
            `after the bind the connections' side is ${after === null ? 'not on the page' : `"${new Map(after.rows).get('Review apps, slot deploy')}" for Review apps, slot deploy`} (wanted it still there, with ci-token bound to that slot)`,
          );
      }
    }
  } finally {
    await context.close();
  }

  return out;
}

const DELETE_DIALOG = 'dialog[data-cu-part="delete-dialog"]';

/** What the delete dialog says and holds now, or null when it is not open: its frame in the window, its title, its words, its field for the name (when it has one, by its accessible name: its own label, what labels it by reference, or the label element that is for it) and whether Delete is off. */
const DELETE_READ = (selector) => {
  const nameOf = (element) => {
    const direct = (element.getAttribute('aria-label') ?? '').trim();
    if (direct !== '') return direct;
    const by = (element.getAttribute('aria-labelledby') ?? '')
      .split(/\s+/)
      .filter(Boolean)
      .map((id) => document.getElementById(id)?.textContent ?? '')
      .join(' ')
      .trim();
    return by !== ''
      ? by
      : [...(element.labels ?? [])]
          .map((label) => label.textContent ?? '')
          .join(' ')
          .trim();
  };
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const frame = (dialog.querySelector('[data-ov-part="frame"]') ?? dialog).getBoundingClientRect();
  const field = dialog.querySelector('input');
  const confirm = [...dialog.querySelectorAll('button')].find((button) =>
    (button.textContent ?? '').trim().startsWith('Delete'),
  );
  return {
    iw: window.innerWidth,
    ih: window.innerHeight,
    frame: {
      x: Math.round(frame.left),
      y: Math.round(frame.top),
      r: Math.round(frame.right),
      b: Math.round(frame.bottom),
      w: Math.round(frame.width),
    },
    title: (dialog.querySelector('h2')?.textContent ?? '').trim(),
    text: (dialog.textContent ?? '').replace(/\s+/g, ' ').trim(),
    field: field === null ? null : { name: nameOf(field), value: field.value },
    confirm:
      confirm === undefined ? null : { off: confirm.getAttribute('aria-disabled') === 'true' },
  };
};

/** Delete in the detail: it asks in a dialog that names the credential and is inside the window; a credential that connections use asks for its name first; Cancel asks the host nothing; the confirmed deletion reaches the host once and the credential leaves the list. */
async function deleteSection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled');
  const removals = async () =>
    page.evaluate(() => window.__twin.calls.filter((call) => call.name === 'remove').length);
  const open = async () =>
    page.waitForSelector(`${DELETE_DIALOG}[open]`, { timeout: 4000 }).then(
      () => true,
      () => false,
    );
  const ask = async (name) => {
    if (!(await page.evaluate(SELECT, name))) return false;
    await sleep(150);
    await page.locator('[data-cu-part="detail"] button', { hasText: /^Delete/ }).click();
    return open();
  };
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const inWindow = (read) =>
    read.frame.w > 200 &&
    read.frame.x >= -1 &&
    read.frame.y >= -1 &&
    read.frame.r <= read.iw + 1 &&
    read.frame.b <= read.ih + 1;
  try {
    for (const error of errors) fail('page.error', `delete: ${error}`);
    if (plant !== undefined) await plant(page);
    // A credential nothing uses: one press confirms it, so there is no field, and Cancel leaves it as it was.
    if (!(await ask('dev-login')))
      fail(
        'scene.delete',
        'the dialog is not open after Delete was pressed in the detail of dev-login',
      );
    else {
      const read = await page.evaluate(DELETE_READ, DELETE_DIALOG);
      if (
        read === null ||
        read.title !== 'Delete credential' ||
        !read.text.includes('dev-login') ||
        read.field !== null ||
        read.confirm === null ||
        read.confirm.off ||
        !inWindow(read)
      ) {
        fail(
          'scene.delete',
          `the dialog of dev-login is ${JSON.stringify(read)} (wanted open, titled Delete credential, naming dev-login, inside the window, with no field and Delete on)`,
        );
      }

      await shot('delete-dialog');
      await page.locator(`${DELETE_DIALOG} button`, { hasText: 'Cancel' }).click();
      await sleep(250);
      if ((await page.evaluate(DELETE_READ, DELETE_DIALOG)) !== null || (await removals()) !== 0)
        fail(
          'scene.delete',
          `after Cancel the dialog is ${(await page.evaluate(DELETE_READ, DELETE_DIALOG)) === null ? 'gone' : 'still open'} and the host was asked ${await removals()} times to delete (wanted gone, never)`,
        );
    }

    // A credential that connections use: Delete does nothing before its name is typed, and then it reaches the host once.
    if (!(await ask('ci-token')))
      fail(
        'scene.delete',
        'the dialog is not open after Delete was pressed in the detail of ci-token',
      );
    else {
      const read = await page.evaluate(DELETE_READ, DELETE_DIALOG);
      if (
        read === null ||
        read.field === null ||
        read.field.name !== 'Type ci-token to confirm' ||
        read.field.value !== '' ||
        read.confirm === null ||
        !read.confirm.off ||
        !read.text.includes('2 connections use it and are refused its next start') ||
        !inWindow(read)
      ) {
        fail(
          'scene.delete',
          `the dialog of ci-token is ${JSON.stringify(read)} (wanted open, inside the window, with the field "Type ci-token to confirm" empty, Delete off, and what it does to the 2 connections that use it)`,
        );
      }

      await shot('delete-dialog-used');
      // Delete is off until the name is typed: it stays focusable and says why (`aria-disabled`), so the press is the page's own, not the driver's (which waits for an enabled control).
      await page.evaluate(
        (selector) =>
          [...document.querySelector(selector).querySelectorAll('button')]
            .find((button) => (button.textContent ?? '').trim().startsWith('Delete'))
            ?.click(),
        DELETE_DIALOG,
      );
      await sleep(250);
      if ((await removals()) !== 0)
        fail(
          'scene.delete',
          `the host was asked to delete ci-token before its name was typed (${await removals()} times, wanted 0)`,
        );
      await page.locator(`${DELETE_DIALOG} input`).fill('ci-token');
      await sleep(150);
      await page.locator(`${DELETE_DIALOG} button`, { hasText: /^Delete/ }).click();
      await sleep(500);
      const gone = !(await page.evaluate(SELECT, 'ci-token'));
      if (
        (await removals()) !== 1 ||
        (await page.evaluate(DELETE_READ, DELETE_DIALOG)) !== null ||
        !gone
      )
        fail(
          'scene.delete',
          `after the name was typed and Delete pressed the host was asked ${await removals()} times (wanted once), the dialog is ${(await page.evaluate(DELETE_READ, DELETE_DIALOG)) === null ? 'gone' : 'open'} (wanted gone), ci-token is ${gone ? 'off' : 'still on'} the list (wanted off)`,
        );
    }
  } finally {
    await context.close();
  }

  return out;
}

// ---------------------------------------------------------------------------------------------------------------------------
// The leases of the issuers that revoke (scene `revoking`: the filled store with the host's journal of them): the notice over the list, the card of an issued credential, the sheet the notice opens and what the dialogs of a delete and a reset say of them.

const SHEET = 'dialog[data-cu-part="revocations-sheet"]';

/** The notice over the list as the page draws it, and the boxes that tell where it stands: in the list's island, over the list's own header, and the panes beside it as tall as the page. */
const NOTICE_READ = () => {
  const text = (el) => (el === null ? '' : (el.innerText ?? '').replace(/\s+/g, ' ').trim());
  const rect = (el) => {
    if (el === null) return null;
    const box = el.getBoundingClientRect();
    return { x: box.x, y: box.y, w: box.width, h: box.height, r: box.right, b: box.bottom };
  };
  const notice = document.querySelector('[data-cu-part="revocation-notice"]');
  const part = notice?.querySelector('[data-ov-part="notice"]') ?? null;
  const list = document.querySelector('[data-cu-part="list"]');
  const header = document.querySelector('[data-cu-page] h1');
  const region = document.querySelector('[role="region"][aria-label="Credentials"]');
  return {
    notice:
      notice === null || !notice.checkVisibility()
        ? null
        : {
            text: text(notice),
            tone: part?.getAttribute('data-ov-tone') ?? null,
            live: part?.getAttribute('role') ?? null,
            buttons: [...notice.querySelectorAll('button')].map((button) => text(button)),
            box: rect(notice),
          },
    flagged: list?.hasAttribute('data-cu-notice') ?? false,
    page: rect(document.querySelector('[data-cu-page]')),
    list: rect(list),
    detail: rect(document.querySelector('[data-cu-part="detail"]')),
    header: rect(header),
    table: rect(region),
    doc: { sw: document.documentElement.scrollWidth, iw: window.innerWidth },
  };
};

/** The card of the credential in the detail: each lease with the word and the role of its glyph, its rows, and whether it is inside the detail and uncut. */
const CARD_READ = () => {
  const text = (el) => (el === null ? '' : (el.innerText ?? '').replace(/\s+/g, ' ').trim());
  const detail = document.querySelector('[data-cu-part="detail"]');
  const card = detail?.querySelector('[data-cu-part="revocation"]') ?? null;
  const unread = detail?.querySelector('[data-cu-part="revocation-unread"]') ?? null;
  if (detail === null || card === null)
    return { card: null, unread: unread === null ? null : text(unread) };
  const box = detail.getBoundingClientRect();
  return {
    unread: unread === null ? null : text(unread),
    card: {
      heading: text(card.querySelector('h3')),
      earlier: text(card.querySelector('[data-cu-part="revocation-earlier"]')),
      leases: [...card.querySelectorAll('[data-cu-part="lease-line"]')].map((block) => {
        const rect = block.getBoundingClientRect();
        const status = block.querySelector('[data-ov-role]');
        return {
          state: block.getAttribute('data-cu-lease'),
          word: text(status),
          role: status?.getAttribute('data-ov-role') ?? null,
          rows: [...block.querySelectorAll('dl > div')].map((row) => [
            text(row.querySelector('dt')),
            text(row.querySelector('dd')),
          ]),
          inside: rect.width > 0 && rect.left >= box.left - 1 && rect.right <= box.right + 1,
          cut: [...block.querySelectorAll('dt, dd')].some(
            (el) => el.scrollWidth > el.clientWidth + 1,
          ),
        };
      }),
    },
  };
};

/** The sheet the notice opens: its frame in the window, its title and one entry for each lease, by the credential it names and the word of its state. */
const SHEET_READ = (selector) => {
  const text = (el) => (el === null ? '' : (el.innerText ?? '').replace(/\s+/g, ' ').trim());
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const frame = (dialog.querySelector('[data-ov-part="frame"]') ?? dialog).getBoundingClientRect();
  return {
    iw: window.innerWidth,
    ih: window.innerHeight,
    frame: {
      x: Math.round(frame.left),
      y: Math.round(frame.top),
      r: Math.round(frame.right),
      b: Math.round(frame.bottom),
      w: Math.round(frame.width),
    },
    title: text(dialog.querySelector('h2')),
    text: text(dialog),
    entries: [...dialog.querySelectorAll('[data-cu-part="lease-line"]')].map((block) => ({
      state: block.getAttribute('data-cu-lease'),
      word: text(block.querySelector('[data-ov-role]')),
      credential: text(
        [...block.querySelectorAll('dl > div')]
          .find((row) => text(row.querySelector('dt')) === 'Credential')
          ?.querySelector('dd') ?? null,
      ),
    })),
  };
};

/** What a dialog says, as a person reads it (what is hidden is not said) and where its frame stands in the window. */
const SAID_READ = (selector) => {
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const frame = (dialog.querySelector('[data-ov-part="frame"]') ?? dialog).getBoundingClientRect();
  return {
    iw: window.innerWidth,
    ih: window.innerHeight,
    frame: {
      x: Math.round(frame.left),
      y: Math.round(frame.top),
      r: Math.round(frame.right),
      b: Math.round(frame.bottom),
      w: Math.round(frame.width),
    },
    text: (dialog.innerText ?? '').replace(/\s+/g, ' ').trim(),
  };
};

/** The engines put a time after its date with a comma or with "at", and some space in it is a narrow one: read alike. */
const alike = (text) =>
  String(text ?? '')
    .replace(/\s+/g, ' ')
    .replace(/(\d{4}),? at (?=\d)/g, '$1, ');

/** The time the page says for an instant: the kit's `timeText`, in words, by the person's clock, which is this machine's here (#2097; UTC is in the tooltip). */
const wallOf = (iso) =>
  alike(
    new Intl.DateTimeFormat('en-US', {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: 'numeric',
      minute: '2-digit',
    }).format(new Date(iso)),
  );

async function revocationsSection(browser, engine, viewportName, viewport, origin, plant, axe) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'revoking');
  const at = async (stage) => {
    if (plant !== undefined && STAGE === stage) await plant(page);
  };
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const inWindow = (read) =>
    read.frame.w > 200 &&
    read.frame.x >= -1 &&
    read.frame.y >= -1 &&
    read.frame.r <= read.iw + 1 &&
    read.frame.b <= read.ih + 1;
  const select = async (name) => {
    if (!(await page.evaluate(SELECT, name))) return false;
    await sleep(200);
    return true;
  };
  try {
    for (const error of errors) fail('page.error', `revocations: ${error}`);
    const world = await page.evaluate(() => window.__twin.world().revocations);
    const entry = (id) => world.find((candidate) => candidate.id === id);

    // The notice: over the list, inside its island and over its own header, with the panes beside it as before.
    await at('notice');
    const first = await page.evaluate(NOTICE_READ);
    const { notice, page: P, list: L, detail: D, header: H, table: T } = first;
    if (notice === null) {
      fail(
        'revocations.notice',
        'no notice over the list, where 2 leases wait and 2 could not be revoked',
      );
    } else {
      const lacks = [];
      if (!notice.text.includes('4 leases are not revoked yet. 2 waiting, 2 could not be revoked.'))
        lacks.push(
          `it says "${notice.text}" (wanted "4 leases are not revoked yet. 2 waiting, 2 could not be revoked.": the title is a sentence of its own)`,
        );
      if (notice.tone !== 'warning')
        lacks.push(`its tone is ${notice.tone} (wanted warning: the host gave up on a lease)`);
      if (notice.live !== 'status') lacks.push(`its live region is ${notice.live} (wanted status)`);
      if (JSON.stringify(notice.buttons) !== JSON.stringify(['Show']))
        lacks.push(`its commands are ${JSON.stringify(notice.buttons)} (wanted Show)`);
      if (!first.flagged) lacks.push("the list's island does not know it holds a notice");
      if (lacks.length > 0) fail('revocations.notice', lacks.join('; '));
      if (L === null || H === null || P === null || D === null || T === null) {
        fail(
          'layout.revocations',
          `the page, its list, its header, its table or its detail is not drawn (list ${String(L !== null)}, header ${String(H !== null)}, table ${String(T !== null)}, detail ${String(D !== null)})`,
        );
      } else {
        const box = notice.box;
        if (box.x < L.x - 1 || box.r > L.r + 1 || box.y < L.y - 1 || box.b > H.y + 1)
          fail(
            'layout.revocations',
            `the notice is at ${Math.round(box.x)},${Math.round(box.y)} to ${Math.round(box.r)},${Math.round(box.b)}, the list's island ${Math.round(L.x)},${Math.round(L.y)} to ${Math.round(L.r)},${Math.round(L.b)} and the page's own header starts at ${Math.round(H.y)} (wanted the notice inside the island and over the header)`,
          );
        if (!near(D.w, 360) || !near(D.x - L.r, 0) || !near(L.h, D.h) || !near(L.h, P.h))
          fail(
            'layout.revocations',
            `with the notice the detail is ${D.w} px wide (wanted 360), ${D.x - L.r} px from the list (wanted 0), and the list is ${L.h} px tall, the detail ${D.h}, the page ${P.h} (wanted equal)`,
          );
        if (T.h < 150 || T.b > L.b + 1)
          fail(
            'layout.revocations',
            `the table is ${Math.round(T.h)} px tall and ends at ${Math.round(T.b)}, the island at ${Math.round(L.b)} (wanted 150 px or more, inside the island)`,
          );
        if (first.doc.sw > first.doc.iw + 1)
          fail(
            'layout.revocations',
            `the window scrolls sideways (${first.doc.sw} of ${first.doc.iw} px)`,
          );
      }
    }

    await shot('revocations-notice');

    // The card of an issued credential, in each state a lease stands in.
    const picks = [
      [
        'deploy token',
        {
          states: ['serving', 'owed', 'revoked', 'revoked'],
          words: ['In use', 'Revocation pending', 'Revoked', 'Revoked'],
          roles: ['healthy', 'progress', 'healthy', 'healthy'],
          earlier: 'Earlier: 2 revoked, 1 ended by itself.',
          rows: { owed: ['State', 'Ended', 'Next try', 'Valid until', 'Tries', 'Why'] },
        },
      ],
      [
        'build token',
        {
          states: ['unknown'],
          words: ['Revocation unknown'],
          roles: ['info'],
          earlier: '',
          rows: { unknown: ['State', 'Ended', 'Valid until', 'Why'] },
        },
      ],
      [
        'nightly job',
        {
          states: ['failed'],
          words: ['Revocation failed'],
          roles: ['error'],
          earlier: '',
          rows: { failed: ['State', 'Ended', 'Valid until', 'Why'] },
        },
      ],
      [
        'release token',
        {
          states: ['failed'],
          words: ['Unreadable'],
          roles: ['error'],
          earlier: '',
          rows: { failed: ['State', 'Ended', 'Valid until', 'Why'] },
        },
      ],
      [
        'audit token',
        {
          states: ['not-needed'],
          words: ['Ended by itself'],
          roles: ['stopped'],
          earlier: '',
          rows: { 'not-needed': ['State', 'Ended'] },
        },
      ],
    ];
    for (const [name, want] of picks) {
      if (!(await select(name))) {
        fail('revocations.card', `no row "${name}" to show in the detail`);
        continue;
      }

      await at('card');
      const { card } = await page.evaluate(CARD_READ);
      if (card === null) {
        fail('revocations.card', `${name}: no card of its leases in the detail`);
        continue;
      }

      const lacks = [];
      const seen = card.leases;
      if (card.heading !== 'Revocation')
        lacks.push(`the section is titled "${card.heading}" (wanted Revocation)`);
      if (JSON.stringify(seen.map((lease) => lease.state)) !== JSON.stringify(want.states))
        lacks.push(
          `the leases are ${JSON.stringify(seen.map((lease) => lease.state))} (wanted ${JSON.stringify(want.states)})`,
        );
      if (JSON.stringify(seen.map((lease) => lease.word)) !== JSON.stringify(want.words))
        lacks.push(
          `the words are ${JSON.stringify(seen.map((lease) => lease.word))} (wanted ${JSON.stringify(want.words)})`,
        );
      if (JSON.stringify(seen.map((lease) => lease.role)) !== JSON.stringify(want.roles))
        lacks.push(
          `the glyphs are ${JSON.stringify(seen.map((lease) => lease.role))} (wanted ${JSON.stringify(want.roles)}: only a revocation that was confirmed is healthy)`,
        );
      if (card.earlier !== want.earlier)
        lacks.push(
          `the leases that are not drawn in full are "${card.earlier}" (wanted "${want.earlier}")`,
        );
      for (const [state, labels] of Object.entries(want.rows)) {
        const lease = seen.find((candidate) => candidate.state === state);
        const got = lease === undefined ? [] : lease.rows.map(([label]) => label);
        if (JSON.stringify(got) !== JSON.stringify(labels))
          lacks.push(
            `the ${state} lease has the rows ${JSON.stringify(got)} (wanted ${JSON.stringify(labels)})`,
          );
      }

      for (const lease of seen) {
        if (!lease.inside || lease.cut)
          lacks.push(
            `the ${lease.state} lease is ${lease.inside ? 'inside' : 'outside'} the detail and ${lease.cut ? 'cut' : 'not cut'} (wanted inside and uncut)`,
          );
      }

      if (name === 'deploy token') {
        const owed = seen.find((lease) => lease.state === 'owed');
        const rows = new Map(owed?.rows ?? []);
        if (
          !/^(in )?[0-9]+m/.test(rows.get('Next try') ?? '') ||
          !alike(rows.get('Next try')).includes(wallOf(entry('op-active-6').next))
        )
          lacks.push(
            `its next try says "${rows.get('Next try')}" (wanted the time left and ${wallOf(entry('op-active-6').next)})`,
          );
        if (
          rows.get('Tries') !== '3 tries' ||
          !(rows.get('Why') ?? '').startsWith("The issuer can't be reached.") ||
          !(rows.get('Ended') ?? '').endsWith('A newer one took over.')
        )
          lacks.push(
            `its owed lease says tries "${rows.get('Tries')}", why "${rows.get('Why')}", ended "${rows.get('Ended')}"`,
          );
      }

      if (
        name === 'build token' &&
        !alike(new Map(seen[0]?.rows ?? []).get('Valid until')).includes(
          wallOf(entry('op-renewing-1').notAfter),
        )
      )
        lacks.push(
          `its valid until says "${new Map(seen[0]?.rows ?? []).get('Valid until')}" (wanted ${wallOf(entry('op-renewing-1').notAfter)})`,
        );
      if (lacks.length > 0) fail('revocations.card', `${name}: ${lacks.join('; ')}`);
      if (name === 'deploy token') {
        await page.evaluate(() =>
          document.querySelector('[data-cu-part="revocation"]')?.scrollIntoView({ block: 'start' }),
        );
        await sleep(100);
        await shot('revocations-card');
      }
    }

    // A credential that was entered has no card, and an issued one that made no lease has none either.
    for (const name of ['ci-token', 'preview token']) {
      if (await select(name)) {
        const { card, unread } = await page.evaluate(CARD_READ);
        if (card !== null || unread !== null)
          fail(
            'revocations.card',
            `${name}: a card or a notice of leases is drawn for a credential that made none (${JSON.stringify({ card: card !== null, unread })})`,
          );
      }
    }

    // The sheet the notice opens: each lease under its credential, the deleted one by its label and that it is gone.
    await at('sheet');
    await page
      .locator('[data-cu-part="revocation-notice"] button', { hasText: 'Show' })
      .click({ timeout: 3000 })
      .catch(() => undefined);
    const opened = await page.waitForSelector(`${SHEET}[open]`, { timeout: 3000 }).then(
      () => true,
      () => false,
    );
    if (!opened)
      fail('revocations.sheet', 'the sheet is not open after Show was pressed in the notice');
    else {
      await at('sheet');
      const read = await page.evaluate(SHEET_READ, SHEET);
      const names = read.entries.map((one) => one.credential);
      const wantNames = [
        'deploy token',
        'nightly job',
        'release token',
        'old robot \u00b7 Deleted credential',
      ];
      if (
        read.title !== 'Not revoked yet' ||
        !inWindow(read) ||
        JSON.stringify(names) !== JSON.stringify(wantNames) ||
        JSON.stringify(read.entries.map((one) => one.word)) !==
          JSON.stringify([
            'Revocation pending',
            'Revocation failed',
            'Unreadable',
            'Revocation pending',
          ])
      ) {
        fail(
          'revocations.sheet',
          `the sheet is titled "${read.title}", ${JSON.stringify(read.frame)} in a window of ${read.iw} x ${read.ih}, lists ${JSON.stringify(read.entries.map((one) => [one.credential, one.word]))} (wanted "Not revoked yet", inside the window, ${JSON.stringify(wantNames)} each with its state)`,
        );
      }

      await shot('revocations-sheet');
      const violations = await axeOf(page, axe);
      if (violations.length > 0)
        fail(
          'a11y.axe',
          `revocations, with the sheet open: ${violations.map((violation) => `${violation.id} (${violation.impact}, ${violation.nodes} nodes, first ${violation.first})`).join('; ')}`,
        );
      await page
        .locator(`${SHEET} button`, { hasText: 'Close' })
        .last()
        .click({ timeout: 3000 })
        .catch(() => undefined);
      await sleep(250);
      if ((await page.evaluate(SHEET_READ, SHEET)) !== null)
        fail('revocations.sheet', 'the sheet is still open after Close was pressed');
    }

    // What a delete says of the leases: a login that issuers sign in with (what the host does first: it ends the leases in use and waiting and asks the issuers to revoke them, and what cannot be revoked once it is gone), and an issued credential.
    const askDelete = async (name) => {
      if (!(await select(name))) return false;
      await page
        .locator('[data-cu-part="detail"] button', { hasText: /^Delete/ })
        .click({ timeout: 3000 })
        .catch(() => undefined);
      return page.waitForSelector(`${DELETE_DIALOG}[open]`, { timeout: 3000 }).then(
        () => true,
        () => false,
      );
    };
    if (!(await askDelete('vault login')))
      fail('revocations.dialogs', 'the delete dialog of vault login is not open');
    else {
      await at('delete');
      const read = await page.evaluate(SAID_READ, DELETE_DIALOG);
      const lines = [
        "Before it is deleted, Omniview ends 2 leases that are in use or waiting to be revoked and asks the issuers to revoke them, for up to 10 seconds. What is not revoked by then can't be once it is gone. " +
          `They stay valid until ${wallOf(entry('op-active-6').notAfter)} at the latest.`,
        `1 lease can't be revoked: this kind of lease ends at its expiry. It stays valid until ${wallOf(entry('op-renewing-1').notAfter)} at the latest.`,
      ];
      const lacks = lines.filter((line) => read === null || !alike(read.text).includes(line));
      if (lacks.length > 0 || !inWindow(read))
        fail(
          'revocations.dialogs',
          `the delete dialog of vault login says "${read?.text}" (wanted ${lacks.map((line) => `"${line}"`).join(' and ')}, inside the window)`,
        );
      await shot('revocations-delete');
      await page
        .locator(`${DELETE_DIALOG} button`, { hasText: 'Cancel' })
        .click({ timeout: 3000 })
        .catch(() => undefined);
      await sleep(250);
    }

    if (!(await askDelete('deploy token')))
      fail('revocations.dialogs', 'the delete dialog of deploy token is not open');
    else {
      await at('delete');
      const read = await page.evaluate(SAID_READ, DELETE_DIALOG);
      const lines = [
        'Omniview asks the issuer to revoke the lease it holds, once the credential is deleted.',
        '1 lease is still waiting to be revoked. Omniview keeps asking after the credential is gone.',
        'The host drops the lease it holds of it.',
      ];
      const lacks = lines.filter((line) => read === null || !read.text.includes(line));
      if (lacks.length > 0 || read.text.includes('is not revoked at the service'))
        fail(
          'revocations.dialogs',
          `the delete dialog of deploy token says "${read?.text}" (wanted ${lacks.map((line) => `"${line}"`).join(' and ')}, and not that a lease already given is not revoked)`,
        );
      await page
        .locator(`${DELETE_DIALOG} button`, { hasText: 'Cancel' })
        .click({ timeout: 3000 })
        .catch(() => undefined);
      await sleep(250);
    }

    // The reset is offered where the store went bad: the journal the page read while it could be used is what it says, and says that the host may not be able to revoke any of it first.
    await page.evaluate(() => {
      const status = { usable: false, reason: 'damaged', recovery: 'user' };
      window.__twin.set({ status });
      window.__twin.emit({ kind: 'status', status });
    });
    await sleep(400);
    await at('reset');
    const opener = page.locator('[data-cu-state] button', { hasText: 'Reset store' });
    await opener.click({ timeout: 3000 }).catch(() => undefined);
    const resetOpen = await page.waitForSelector(`${DIALOG}[open]`, { timeout: 3000 }).then(
      () => true,
      () => false,
    );
    if (!resetOpen)
      fail('revocations.dialogs', 'the reset dialog is not open after Reset store was pressed');
    else {
      const read = await page.evaluate(SAID_READ, DIALOG);
      const line = `The store can't be read, so Omniview may not be able to revoke 6 leases before it is erased. They may stay valid until ${wallOf(entry('op-gone-1').notAfter)} at the latest.`;
      if (read === null || !alike(read.text).includes(line) || !inWindow(read))
        fail(
          'revocations.dialogs',
          `the reset dialog says "${read?.text}" (wanted "${line}", inside the window)`,
        );
      await shot('revocations-reset');
    }
  } finally {
    await context.close();
  }

  return out;
}

// ---------------------------------------------------------------------------------------------------------------------------

const dist = buildFixture();
const { server, origin } = await serveFixtures(dist);
const axe =
  wants('a11y') ||
  wants('polish') ||
  wants('bind') ||
  wants('connections') ||
  wants('issued') ||
  wants('revocations') ||
  CONTROL !== ''
    ? readFileSync(AXE, 'utf8')
    : '';
const uptime = execFileSync('uptime', { encoding: 'utf8' }).trim();
console.log(`uptime: ${uptime}`);
const report = { uptime, runs: {} };

/** The rail's bottom group, as the page reads it: its boxes and its marks, and the colours the paint comes from (a token, read where the page reads it). */
const RAIL_READ = () => {
  const r2 = (v) => Math.round(v * 100) / 100;
  const box = (el) => {
    if (el === null) return null;
    const b = el.getBoundingClientRect();
    return { x: r2(b.x), y: r2(b.y), w: r2(b.width), h: r2(b.height), bottom: r2(b.bottom) };
  };
  const colour = (token, where) => {
    const probe = document.createElement('i');
    probe.style.backgroundColor = `var(${token})`;
    where.append(probe);
    const value = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return value;
  };
  const track = document.querySelector('[data-shell-part="rail"]');
  const group = (name) =>
    [...(track?.querySelectorAll('[role="group"]') ?? [])].find(
      (one) => one.getAttribute('aria-label') === name,
    ) ?? null;
  const read = (button) => {
    const style = getComputedStyle(button);
    return {
      name: button.getAttribute('aria-label'),
      box: box(button),
      glyph: box(button.querySelector('svg')),
      current: button.getAttribute('aria-current'),
      stop: button.tabIndex,
      tip: button.getAttribute('data-ov-tip'),
      delay: button.getAttribute('data-ov-tip-delay'),
      fill: style.backgroundColor,
      // The look's rules, as they are at the entry: what is chosen has a fill, the pointer its own, and the ring is the theme's.
      rules: {
        chosen: colour('--ov-chosen-fill', button),
        hover: colour('--ov-hover', button),
        ring: `solid ${style.getPropertyValue('--ov-focus-ring-width').trim()} ${colour('--ov-focus-ring', button)}`,
      },
      ring: `${style.outlineStyle} ${style.outlineWidth} ${style.outlineColor}`,
    };
  };
  const plugins = group('Plugins');
  const pages = group('Pages');
  return {
    track: box(track),
    plugins: [...(plugins?.querySelectorAll('button') ?? [])].map(read),
    pages: [...(pages?.querySelectorAll('button') ?? [])].map(read),
    after:
      plugins !== null && pages !== null
        ? (plugins.compareDocumentPosition(pages) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0
        : false,
    tabs: [...document.querySelectorAll('[role="tab"]')].map((tab) =>
      (tab.textContent ?? '').trim(),
    ),
    onScreen: document.querySelector('[data-cu-page]') !== null,
  };
};

/** The rail's entry for the Credentials page (CU7): where it stands, what it is, how it is reached, and what choosing it does. */
async function railSection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled');
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const cell = page.locator(FOOTER_CELL);
  const stop = page.locator(
    '[data-shell-part="rail"] [role="group"][aria-label="Plugins"] button[tabindex="0"]',
  );
  try {
    for (const error of errors) fail('page.error', `rail: ${error}`);
    if (plant !== undefined) await plant(page);
    await page.mouse.move(700, 450);
    await sleep(150);
    const at = await page.evaluate(RAIL_READ);
    const [one] = at.pages;
    if (
      !at.after ||
      at.pages.length !== 1 ||
      !ENTRY_NAME.test(one.name) ||
      at.plugins.length === 0
    ) {
      fail(
        'rail.entry',
        `${at.plugins.length} plugin entries, then ${at.after ? 'a' : 'no'} group Pages of ${JSON.stringify(at.pages.map((entry) => entry.name))} (wanted the plugins' group, then a group Pages with one entry, Credentials)`,
      );
    } else {
      const track = at.track;
      const { box, glyph } = one;
      const before = glyph === null ? NaN : glyph.x - box.x;
      const behind = glyph === null ? NaN : box.x + box.w - (glyph.x + glyph.w);
      if (
        !near(box.w, 40) ||
        !near(box.h, 40) ||
        !near(box.x, track.x) ||
        glyph === null ||
        !near(glyph.w, 24) ||
        !near(glyph.h, 24) ||
        !near(before, behind, 0.5)
      ) {
        fail(
          'rail.cell',
          `the cell is ${box.w} x ${box.h} at x ${box.x} (the track's x is ${track.x}), its glyph ${glyph === null ? 'is not drawn' : `${glyph.w} x ${glyph.h} with ${before} px before it and ${behind} px after`} (wanted 40 x 40 from the track's left edge, a 24 px glyph with the same room on both sides)`,
        );
      }

      const last = at.plugins[at.plugins.length - 1].box;
      if (!near(box.bottom, track.bottom) || box.y < last.bottom + 40) {
        fail(
          'rail.pinned',
          `the cell ends at ${box.bottom}, the track at ${track.bottom}; the last plugin entry ends at ${last.bottom} and the cell starts at ${box.y} (wanted the cell at the end of the track, with room for at least an entry between)`,
        );
      }

      if (
        one.current !== 'true' ||
        one.fill !== one.rules.chosen ||
        at.plugins.some((entry) => entry.current !== null)
      ) {
        fail(
          'rail.current',
          `with the page on screen the entry is aria-current "${one.current}" with the fill ${one.fill} (what is chosen has ${one.rules.chosen}), and ${at.plugins.filter((entry) => entry.current !== null).length} plugin entries are current (wanted: it is current with that fill, no plugin entry is)`,
        );
      }

      if (!ENTRY_NAME.test(one.tip) || one.delay !== '0')
        fail(
          'rail.tip',
          `the tip is "${one.tip}" after "${one.delay}" (wanted "Credentials", at once)`,
        );
    }

    await shot('rail-current');

    // The keys: from the plugins' tab stop, Tab reaches the entry, and Shift+Tab goes back.
    const shiftTab =
      engine === 'webkit' && process.platform === 'darwin' ? 'Alt+Shift+Tab' : 'Shift+Tab';
    await stop.focus();
    await page.keyboard.press(TAB(engine));
    const reached = await focusedName(page);
    const inFooter = await page.evaluate(
      (selector) => document.activeElement?.matches(selector) ?? false,
      FOOTER_CELL,
    );
    await page.keyboard.press(shiftTab);
    const back = await page.evaluate(
      () => document.activeElement?.closest('[role="group"]')?.getAttribute('aria-label') ?? '',
    );
    if (!inFooter || !ENTRY_NAME.test(reached) || back !== 'Plugins')
      fail(
        'rail.keys',
        `Tab from the plugins' tab stop reached "${reached}" (in the bottom group: ${String(inFooter)}), Shift+Tab went back to the group "${back}" (wanted Credentials, then the group Plugins)`,
      );

    // Choosing: from another page the entry opens the page in the tab, and again opens no second tab.
    await page.evaluate(() => {
      window.location.hash = '#/host/blank';
    });
    await page.waitForSelector('[data-fixture="blank"]', { timeout: 4000 }).catch(() => undefined);
    await sleep(200);
    const away = await page.evaluate(RAIL_READ);
    if (away.pages[0]?.current !== null || away.onScreen)
      fail(
        'rail.open',
        `on another page the entry is aria-current "${away.pages[0]?.current}" and the Credentials page is ${away.onScreen ? '' : 'not '}on screen (wanted: not current, not on screen)`,
      );
    const centre = away.pages[0]?.box;
    if (centre !== undefined) {
      await page.evaluate(() => {
        document.activeElement?.blur();
      });
      await page.mouse.move(centre.x + centre.w / 2, centre.y + centre.h / 2);
      await sleep(250);
      const hovered = (await page.evaluate(RAIL_READ)).pages[0];
      if (hovered.fill !== hovered.rules.hover)
        fail(
          'rail.open',
          `the pointer over the entry fills it ${hovered.fill} (wanted the hover fill ${hovered.rules.hover})`,
        );
      await shot('rail-hover');
      await page.mouse.move(700, 450);
    }

    await page.keyboard.press(TAB(engine));
    await cell.evaluate((element) => {
      element.focus();
    });
    await sleep(100);
    const focused = (await page.evaluate(RAIL_READ)).pages[0];
    if (focused.ring !== focused.rules.ring)
      fail(
        'rail.open',
        `the focused entry has the ring "${focused.ring}" (wanted ${focused.rules.ring})`,
      );
    await shot('rail-focus');

    await cell.click();
    await sleep(500);
    const opened = await page.evaluate(RAIL_READ);
    const count = (tabs) => tabs.filter((tab) => tab === 'Credentials').length;
    if (!opened.onScreen || opened.pages[0]?.current !== 'true')
      fail(
        'rail.open',
        `choosing the entry left the Credentials page ${opened.onScreen ? '' : 'off the screen'} and the entry aria-current "${opened.pages[0]?.current}" (wanted the page on screen and the entry current)`,
      );
    await cell.click();
    await sleep(300);
    const again = await page.evaluate(RAIL_READ);
    if (count(again.tabs) !== 1 || !again.onScreen)
      fail(
        'rail.open',
        `choosing it again left ${count(again.tabs)} Credentials tabs in ${JSON.stringify(again.tabs)} (wanted one)`,
      );

    // The page's own key from the Connections side: the tab does not move, so the page is told through its memory, and is at its front again.
    await page
      .locator('[data-cu-page]')
      .getByRole('button', { name: 'Connections', exact: true })
      .click({ timeout: 3000 })
      .catch(() => undefined);
    await page
      .waitForSelector('[role="region"][aria-label="Connections"]', { timeout: 4000 })
      .catch(() => undefined);
    const sides = async () =>
      page.evaluate(() => ({
        credentials: document.querySelector('[role="region"][aria-label="Credentials"]') !== null,
        connections: document.querySelector('[role="region"][aria-label="Connections"]') !== null,
      }));
    const onConnections = await sides();
    await shot('rail-connections');
    await cell.click();
    await sleep(500);
    const atFront = await sides();
    if (
      !onConnections.connections ||
      onConnections.credentials ||
      !atFront.credentials ||
      atFront.connections
    )
      fail(
        'rail.back',
        `on the Connections side the page showed ${JSON.stringify(onConnections)} and after the entry was pressed ${JSON.stringify(atFront)} (wanted the connections, then the credentials: the entry takes the page back to its front)`,
      );
    await shot('rail-back');
    await page.mouse.move(700, 450);
    await sleep(200);
    await shot('rail-active');
  } finally {
    await context.close();
  }

  return out;
}

// ---------------------------------------------------------------------------------------------------------------------------
// What a person sees of the plugins, the types and the fields: marks, titles, the detail's actions and the rhythm of a form.

const ATLAS = 'Atlas Deploy';
/** The glyph the fixture's rail gives each plugin that has no image. */
const GLYPHS = { 'Borealis Registry': 'package', 'Cirrus Metrics': 'gauge' };
const ATLAS_SRC = `/${ATLAS_ICON.file}`;
/** The images the host serves, by the plugin's name: Delta Vault has no interface, so its image is the only mark the window has for it. */
const IMAGES = { [ATLAS]: ATLAS_SRC, 'Delta Vault': `/${VAULT_ICON.file}` };

/** The marks of the plugins: in the Plugin column of the table, and in the header and the facts of the detail, each with its plugin's name, its face (an image or a glyph), whether the image loaded and its box. */
const MARKS_READ = () => {
  const read = (mark, name) => {
    const box = mark.getBoundingClientRect();
    const image = mark.querySelector('img');
    return {
      name,
      face: mark.querySelector('[data-ov-face]')?.getAttribute('data-ov-face') ?? 'none',
      glyph: mark.querySelector('svg')?.getAttribute('data-ov-glyph') ?? null,
      src: image?.getAttribute('src') ?? null,
      loaded: image === null ? null : image.complete && image.naturalWidth > 0,
      w: Math.round(box.width),
      h: Math.round(box.height),
    };
  };
  const header = document.querySelector(
    '[data-cu-part="detail"] [data-ov-part="header"] [data-cu-part="plugin-mark"]',
  );
  const fact = document.querySelector('[data-cu-part="facts"] [data-cu-part="plugin-mark"]');
  const shown = (fact?.parentElement?.textContent ?? '').trim();
  return {
    list: [...document.querySelectorAll('[data-cu-part="list"] [data-cu-part="plugin-mark"]')].map(
      (mark) => read(mark, (mark.parentElement?.textContent ?? '').trim()),
    ),
    header: header === null ? null : read(header, shown),
    fact: fact === null ? null : read(fact, shown),
  };
};

/** What a mark is: 16 to 24 px each way, and the plugin's image where the host serves one (loaded), else the glyph its rail names. */
const markFault = (mark) => {
  if (mark === null) return 'is not drawn';
  if (mark.w < 16 || mark.w > 24 || mark.h < 16 || mark.h > 24)
    return `is ${mark.w} x ${mark.h} px (wanted 16 to 24 each way)`;
  if (IMAGES[mark.name] !== undefined)
    return mark.face === 'image' && mark.src === IMAGES[mark.name] && mark.loaded === true
      ? null
      : `is the ${mark.face} ${mark.src ?? mark.glyph}${mark.loaded === false ? ', which did not load' : ''} (wanted the plugin's image ${IMAGES[mark.name]}, loaded)`;
  return mark.face === 'glyph' && mark.glyph === GLYPHS[mark.name]
    ? null
    : `is the ${mark.face} ${mark.glyph ?? mark.src} (wanted the glyph ${GLYPHS[mark.name]})`;
};

/** What a choice of a list is (an option of the filter, a row of the picker): the plugin's image or its glyph, beside its name. */
const choiceFault = (choice) => {
  if (IMAGES[choice.name] !== undefined)
    return choice.src === IMAGES[choice.name]
      ? null
      : `has the image ${choice.src} (wanted ${IMAGES[choice.name]})`;
  return choice.src === null && choice.glyphs.includes(GLYPHS[choice.name])
    ? null
    : `has the image ${choice.src} and the glyphs ${JSON.stringify(choice.glyphs)} (wanted the glyph ${GLYPHS[choice.name]})`;
};

/** The detail's actions: the group, and each button's box with the detail's. */
const ACTIONS_READ = () => {
  const detail = document.querySelector('[data-cu-part="detail"]');
  const lane = detail?.querySelector('[data-cu-part="actions"]');
  if (detail === null || lane === null || lane === undefined) return null;
  const rect = (el) => {
    const box = el.getBoundingClientRect();
    return { x: box.left, y: box.top, r: box.right, b: box.bottom };
  };
  return {
    role: lane.getAttribute('role'),
    name: lane.getAttribute('aria-label'),
    detail: rect(detail),
    lane: rect(lane),
    buttons: [...lane.querySelectorAll('button')].map((button) => ({
      name: (button.textContent ?? '').trim(),
      ...rect(button),
    })),
  };
};

/** The form of a new credential: its groups, its labels, the locks beside them and the words secret, its text, and the top of each field with its group. */
const FORM_READ = (selector) => {
  const dialog = document.querySelector(selector);
  if (dialog === null) return null;
  const headings = [...dialog.querySelectorAll('h3')];
  const groupOf = (row) =>
    (
      headings
        .filter(
          (heading) =>
            (heading.compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0,
        )
        .at(-1)?.textContent ?? ''
    ).trim();
  const bare = (text) => text.replace(/\*$/, '').trim();
  return {
    sections: headings.map((heading) => (heading.textContent ?? '').trim()),
    labels: [...dialog.querySelectorAll('label')].map((label) => bare(label.textContent ?? '')),
    locks: [...dialog.querySelectorAll('[role="img"]')]
      .filter((el) => el.getAttribute('aria-label') === 'Secret')
      .map((el) =>
        bare(el.closest('[data-ov-part="title"]')?.querySelector('label')?.textContent ?? ''),
      ),
    words: [...dialog.querySelectorAll('*')].filter(
      (el) => el.children.length === 0 && /^secret$/i.test((el.textContent ?? '').trim()),
    ).length,
    text: dialog.textContent ?? '',
    rows: [...dialog.querySelectorAll('[data-ov-layout]')].map((row) => ({
      group: groupOf(row),
      top: Math.round(row.getBoundingClientRect().top * 10) / 10,
      help: row.querySelector('[data-ov-part="help"]') !== null,
    })),
  };
};

const same = (a, b) =>
  a !== undefined && a.face === b.face && a.glyph === b.glyph && a.src === b.src;

async function polishSection(browser, engine, viewportName, viewport, origin, plant, axe) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'filled');
  const sheet = page.locator(ENTRY_DIALOG);
  const scans = [];
  const scan = async (where) => {
    for (const violation of await axeOf(page, axe))
      scans.push(
        `${where}: ${violation.id} (${violation.impact}, ${violation.nodes} nodes, first ${violation.first})`,
      );
  };
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  const choices = async (selector) =>
    page.evaluate(
      (query) =>
        [...document.querySelectorAll(query)].map((row) => ({
          name: (row.textContent ?? '').trim(),
          src: row.querySelector('img')?.getAttribute('src') ?? null,
          glyphs: [...row.querySelectorAll('svg[data-ov-glyph]')].map((svg) =>
            svg.getAttribute('data-ov-glyph'),
          ),
        })),
      selector,
    );
  try {
    for (const error of errors) fail('page.error', `polish: ${error}`);
    if (plant !== undefined) await plant(page);
    await sleep(200);

    // Marks: the Plugin column, the header and the facts of the detail (of a plugin with an image, and of one without), the Plugin filter and the plugin picker. A plugin has the same mark in all of them.
    const faults = [];
    const column = await page.evaluate(MARKS_READ);
    const byName = new Map(column.list.map((mark) => [mark.name, mark]));
    if (column.list.length < 8)
      faults.push(
        `the Plugin column draws ${column.list.length} marks (wanted one for every credential that names its plugin, 8 or more)`,
      );
    for (const [name, mark] of byName) {
      const fault = markFault(mark);
      if (fault !== null) faults.push(`the mark of ${name} in the Plugin column ${fault}`);
    }

    if (
      new Set([...byName.values()].map((mark) => `${mark.face}:${mark.glyph ?? mark.src}`)).size !==
      byName.size
    )
      faults.push('two plugins have the same mark in the Plugin column');
    for (const credential of ['ci-token', 'vault login']) {
      if (!(await page.evaluate(SELECT, credential))) {
        faults.push(`${credential} is not in the table`);
        continue;
      }

      await sleep(150);
      if (credential === 'ci-token') await shot('polish-detail');
      const detail = await page.evaluate(MARKS_READ);
      for (const [where, mark] of [
        ['header', detail.header],
        ['facts', detail.fact],
      ]) {
        const fault = markFault(mark);
        if (fault !== null)
          faults.push(`the mark in the ${where} of the detail of ${credential} ${fault}`);
        else if (!same(byName.get(mark.name), mark))
          faults.push(
            `the ${where} of the detail of ${credential} draws ${mark.name} by the ${mark.face} ${mark.glyph ?? mark.src}, not as the Plugin column does`,
          );
      }
    }

    await page.getByRole('button', { name: 'Add filter' }).click();
    await page.locator('button[data-ov-filter-section="plugin"]').click();
    await page
      .waitForSelector('[role="group"][aria-label="Plugin values"]', { timeout: 3000 })
      .catch(() => undefined);
    const options = await choices('[role="group"][aria-label="Plugin values"] label');
    await shot('polish-filter');
    await scan('with the Plugin filter open');
    await page.keyboard.press('Escape');
    await sleep(200);
    if (options.length < 3)
      faults.push(
        `the Plugin filter offers ${JSON.stringify(options.map((option) => option.name))} (wanted the plugins the credentials are of, 3 or more)`,
      );
    for (const option of options) {
      const fault = choiceFault(option);
      if (fault !== null) faults.push(`the Plugin filter's option ${option.name} ${fault}`);
    }

    await page.getByRole('button', { name: 'New credential' }).click();
    await page.waitForSelector(`${ENTRY_DIALOG}[open]`, { timeout: 4000 });
    const gallery = await page.evaluate(KINDS_READ);
    await shot('polish-gallery');
    await scan('with the gallery open');
    if (gallery.length < 10)
      faults.push(
        `the gallery offers ${JSON.stringify(gallery.map((card) => card.label))} (wanted every kind of the catalog, 10 or more)`,
      );
    for (const card of gallery) {
      if (!card.mark) faults.push(`the kind ${card.label} has no mark`);
    }

    if (faults.length > 0) fail('scene.marks', faults.join('; '));

    // Titles: the kinds by their titles with a mark each, AWS among them; the fields of its form by labels, in groups, a secret by a lock and no word.
    const types = gallery;
    await chooseKind(page, sheet, 'AWS temporary credentials');
    await sheet.getByLabel(/^Name/).fill('production keys');
    await sleep(200);
    const form = await page.evaluate(FORM_READ, ENTRY_DIALOG);
    await shot('polish-form-aws');
    await scan('with the form of AWS credentials open');
    const lacks = [];
    const titles = [
      'AWS access keys',
      'AWS temporary credentials',
      'Bearer token',
      'Username and password',
      'TLS certificate and key',
      'SSH private key',
      'SSH certificate',
    ];
    const missing = titles.filter((title) => !types.some((type) => type.label === title));
    if (missing.length > 0 || types.some((type) => !type.mark || /core\.|\/v\d/.test(type.label)))
      lacks.push(
        `the gallery lists ${JSON.stringify(types)} (wanted ${JSON.stringify(titles)}, each with a mark, and no id)`,
      );
    const shown = await page.evaluate(
      () => document.querySelector('[data-cu-part="list"]')?.textContent ?? '',
    );
    if (!shown.includes('Bearer token') || !shown.includes('Login') || /core\.|\/v\d/.test(shown))
      lacks.push(
        `the list says ${JSON.stringify(shown.match(/core\.[\w.-]+\/v\d|[\w.-]+\.[\w-]+\/v\d|Bearer token|Login/g))} for the types of its credentials (wanted the titles Bearer token and Login, and no id)`,
      );
    if (form === null) lacks.push('the form of AWS credentials is not open');
    else {
      const labels = ['Name', 'Access key ID', 'Secret access key', 'Session token'];
      const groups = ['Credential', 'Access keys'];
      if (form.labels.join('|') !== labels.join('|'))
        lacks.push(
          `the form's labels are ${JSON.stringify(form.labels)} (wanted ${JSON.stringify(labels)})`,
        );
      if (form.sections.join('|') !== groups.join('|'))
        lacks.push(
          `the form's groups are ${JSON.stringify(form.sections)} (wanted ${JSON.stringify(groups)})`,
        );
      if (form.locks.join('|') !== 'Secret access key|Session token')
        lacks.push(
          `the locks stand beside ${JSON.stringify(form.locks)} (wanted Secret access key and Session token)`,
        );
      if (form.words > 0)
        lacks.push(
          `the word secret is said ${form.words} time(s) in the form (wanted a lock and no word)`,
        );
      if (/access_key_id|secret_access_key|session_token|core\.aws|\/v\d/.test(form.text))
        lacks.push('the form says the name of a field or the id of a type');
    }

    if (lacks.length > 0) fail('scene.titles', lacks.join('; '));

    if (scans.length > 0) fail('a11y.axe', scans.join('; '));

    // The rhythm: every field of a group is the same distance from the next, a combobox or a text field or a secret. A field with a line under it that says what it is for (the type's help: whose it is) is taller by that line, and its distance is not one of them.
    if (form !== null) {
      const pitches = [];
      for (let index = 0; index + 1 < form.rows.length; index += 1) {
        if (form.rows[index].group === form.rows[index + 1].group && !form.rows[index].help)
          pitches.push(Math.round((form.rows[index + 1].top - form.rows[index].top) * 10) / 10);
      }

      if (pitches.length < 2 || Math.max(...pitches) - Math.min(...pitches) > 1.5)
        fail(
          'layout.form',
          `the fields of a group are ${JSON.stringify(pitches)} px apart (wanted 2 or more distances, within 1.5 px of each other)`,
        );
    }

    // The actions of a stored credential: one group, and eight pixels between its buttons.
    await sheet.getByRole('button', { name: 'Cancel' }).click();
    await sleep(250);
    await page.evaluate(SELECT, 'ci-token');
    await sleep(200);
    const actions = await page.evaluate(ACTIONS_READ);
    if (actions === null) fail('layout.actions', 'the detail of ci-token has no group of actions');
    else {
      const wanted = ['Bind', 'Replace values', 'Rename credential', 'Delete'];
      const apart = actions.buttons.flatMap((button, index) => {
        const next = actions.buttons[index + 1];
        if (next === undefined) return [];
        const gap = Math.abs(next.y - button.y) < 4 ? next.x - button.r : next.y - button.b;
        return gap < 7.5
          ? [`${button.name} and ${next.name} are ${Math.round(gap * 10) / 10} px apart`]
          : [];
      });
      const outside = actions.buttons
        .filter((button) => button.x < actions.detail.x + 8 || button.r > actions.detail.r - 8)
        .map((button) => button.name);
      const last = actions.buttons.at(-1);
      // Delete shares its line with another action: four buttons that do not fit one line are not left with the last alone on a line of its own.
      const alone =
        last !== undefined &&
        actions.buttons.length > 1 &&
        !actions.buttons.slice(0, -1).some((button) => Math.abs(button.y - last.y) < 4);
      if (
        actions.role !== 'group' ||
        actions.name !== 'Actions' ||
        actions.buttons.map((button) => button.name).join('|') !== wanted.join('|') ||
        apart.length > 0 ||
        outside.length > 0 ||
        last === undefined ||
        last.r < actions.lane.r - 2 ||
        alone
      ) {
        fail(
          'layout.actions',
          `the actions are ${JSON.stringify({ role: actions.role, name: actions.name, buttons: actions.buttons.map((button) => button.name) })}: ${apart.join(', ') || 'apart'}; outside the detail: ${JSON.stringify(outside)}; Delete ends at ${last === undefined ? 'nothing' : Math.round(last.r)} of ${Math.round(actions.lane.r)} and is ${alone ? 'alone on its line' : 'with another action'} (wanted ${JSON.stringify(wanted)}, each 8 px or more from the next, inside the detail, Delete last and at the end, never alone on a line)`,
        );
      }
    }
  } finally {
    await context.close();
  }

  return out;
}

/** What a person sees of a plugin's own declarations in the form that enters a credential: the Type list says whose each type is, so that a plugin's type titled like the SDK's is not read as it, and the form draws the plugin's labels, its sections, its defaults and its choices. */
async function presentedSection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'presented');
  const sheet = page.locator(ENTRY_DIALOG);
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  try {
    for (const error of errors) fail('page.error', `presented: ${error}`);
    if (plant !== undefined) await plant(page);
    await sleep(200);
    await page.getByRole('button', { name: 'New credential' }).click();
    await page.waitForSelector(`${ENTRY_DIALOG}[open]`, { timeout: 4000 });
    const types = await page.evaluate(KINDS_READ);
    await shot('presented-gallery');
    const lacks = [];
    // A plugin's type titled AWS credentials is a card of its own: told apart from the SDK's kinds by the words under its title and by the mark before it.
    const own = types.filter((type) => type.label === 'AWS credentials');
    if (own.length !== 1 || own[0].line !== `From ${ATLAS}`)
      lacks.push(
        `the gallery has ${JSON.stringify(own)} for the plugin's type titled AWS credentials (wanted one, saying From ${ATLAS} under its title)`,
      );
    else if (own[0].drawn !== ATLAS_SRC)
      lacks.push(
        `the card of the plugin's AWS credentials is drawn by ${JSON.stringify(own[0].drawn)} (wanted ${ATLAS_SRC}, the plugin's image)`,
      );
    await chooseKind(page, sheet, 'Engine login');
    await sleep(250);
    const form = await page.evaluate(FORM_READ, ENTRY_DIALOG);
    const fields = await page.evaluate((selector) => {
      const dialog = document.querySelector(selector);
      const read = (name) => {
        const label = [...dialog.querySelectorAll('label')].find(
          (candidate) => (candidate.textContent ?? '').replace(/\*$/, '').trim() === name,
        );
        const control =
          label === undefined ? null : document.getElementById(label.getAttribute('for') ?? '');
        return control === null
          ? null
          : {
              tag: control.tagName,
              value: control.value,
              example: control.getAttribute('placeholder'),
            };
      };
      return {
        address: read('Server address'),
        engine: read('Engine'),
        token: read('Access token'),
      };
    }, ENTRY_DIALOG);
    await shot('presented-form');
    if (form === null) lacks.push('the form of Engine login is not open');
    else {
      const labels = ['Name', 'Engine', 'Server address', 'Access token'];
      const sections = ['Credential', 'Server', 'Sign in'];
      if (form.labels.join('|') !== labels.join('|'))
        lacks.push(
          `the form's labels are ${JSON.stringify(form.labels)} (wanted the plugin's own, ${JSON.stringify(labels)}, a field with an order first)`,
        );
      if (form.sections.join('|') !== sections.join('|'))
        lacks.push(
          `the form's sections are ${JSON.stringify(form.sections)} (wanted ${JSON.stringify(sections)})`,
        );
      if (form.locks.join('|') !== 'Access token')
        lacks.push(`the locks stand beside ${JSON.stringify(form.locks)} (wanted Access token)`);
      if (
        !form.text.includes('Where the engine listens.') ||
        !form.text.includes('From your account page.')
      )
        lacks.push('the form does not say what its fields are for');
    }

    if (
      fields.address?.value !== 'https://127.0.0.1:8200' ||
      fields.address?.example !== 'https://host:8200'
    )
      lacks.push(
        `the address field is ${JSON.stringify(fields.address)} (wanted the declared default and example)`,
      );
    if (fields.engine?.tag !== 'SELECT' || fields.engine?.value !== 'kv')
      lacks.push(
        `the engine field is ${JSON.stringify(fields.engine)} (wanted a select that starts from its default)`,
      );
    if (fields.token?.value !== '' || fields.token?.example === 'never-an-example')
      lacks.push(
        `the token field is ${JSON.stringify(fields.token)} (a secret starts from nothing and is given no example)`,
      );
    if (lacks.length > 0) fail('scene.presented', lacks.join('; '));
    // The same plugin's words on the other surfaces: the connections' side says each slot by the title its plugin declares and what it is for, and the sheet that makes an issued credential says the issuer, its settings and the credential it reads by theirs.
    await sheet.getByRole('button', { name: 'Cancel', exact: true }).click();
    await page.getByRole('button', { name: 'Connections', exact: true }).click();
    await page
      .waitForSelector('[role="region"][aria-label="Connections"] tbody tr', { timeout: 4000 })
      .catch(() => undefined);
    await sleep(500);
    const cells = await page.evaluate(() => {
      const region = document.querySelector('[role="region"][aria-label="Connections"]');
      if (region === null) return null;
      const at = [...region.querySelectorAll('th')].findIndex(
        (head) => (head.innerText ?? '').trim() === 'Slot',
      );
      return at < 0
        ? null
        : [...region.querySelectorAll('tbody tr')].map((row) =>
            (row.children[at]?.innerText ?? '').replace(/\s+/g, ' ').trim(),
          );
    });
    const slotLacks = [];
    if (cells === null || cells.length === 0)
      slotLacks.push('the connections have no Slot column to read');
    else if (
      !cells.includes('API access') ||
      !cells.includes('Deploy hook') ||
      cells.includes('api') ||
      cells.includes('deploy')
    )
      slotLacks.push(
        `the Slot column says ${JSON.stringify([...new Set(cells)])} (wanted each slot by the title its plugin declares, API access and Deploy hook, and none by its name)`,
      );
    await page
      .locator('[role="region"][aria-label="Connections"] tbody tr')
      .filter({ hasText: 'API access' })
      .first()
      .getByRole('button', { name: /^Show details of/ })
      .click({ timeout: 3000 })
      .catch(() => undefined);
    await sleep(250);
    const slotDetail = await page.evaluate(() =>
      (document.querySelector('[data-cu-part="detail"]')?.innerText ?? '')
        .replace(/\s+/g, ' ')
        .trim(),
    );
    if (!slotDetail.includes('Reaches the deploy API.'))
      slotLacks.push(
        `the detail of a slot says "${slotDetail.slice(0, 200)}" (wanted what the slot is for, Reaches the deploy API.)`,
      );
    await shot('presented-slots');
    if (slotLacks.length > 0) fail('presented.slots', slotLacks.join('; '));
    await page
      .getByRole('tabpanel', { name: 'Credentials' })
      .getByRole('button', { name: 'Credentials', exact: true })
      .click();
    await page
      .getByRole('button', { name: 'New issued credential', exact: true })
      .click({ timeout: 4000 });
    await page.waitForSelector(`${ISSUED_DIALOG}[open]`, { timeout: 4000 });
    const issuerLacks = [];
    const titled = 'Delta Vault \u00b7 Short-lived tokens \u00b7 Bearer token';
    const opening = await page.evaluate(ISSUED_READ, ISSUED_DIALOG);
    const options =
      opening?.selects
        .find((select) => select.label.startsWith('Issuer'))
        ?.options.map((option) => option.label) ?? [];
    if (!options.includes(titled))
      issuerLacks.push(
        `the issuers are ${JSON.stringify(options)} (wanted ${titled}: the issuer by the title its plugin declares)`,
      );
    await page
      .locator(ISSUED_DIALOG)
      .getByLabel(/^Issuer/)
      .selectOption({ label: titled }, { timeout: 3000 })
      .catch(() => undefined);
    await sleep(500);
    const chosen = await page.evaluate(ISSUED_READ, ISSUED_DIALOG);
    const text = await page.evaluate(
      (selector) => (document.querySelector(selector)?.innerText ?? '').replace(/\s+/g, ' '),
      ISSUED_DIALOG,
    );
    const scope = chosen?.selects.find((select) => select.label.startsWith('Scope'));
    const login = chosen?.selects.find((select) => select.label.startsWith('Vault login'));
    if (
      !chosen?.fields.some((field) => field.startsWith('Audience')) ||
      scope?.value !== 'read' ||
      scope.options.map((option) => option.label).join('|') !== 'Read only|Read and write' ||
      login === undefined
    )
      issuerLacks.push(
        `the settings are ${JSON.stringify([chosen?.fields, chosen?.selects.map((select) => [select.label, select.value])])} (wanted Audience, a Scope that starts at Read only with its two choices, and the input as Vault login)`,
      );
    for (const line of [
      'Exchanges a Vault login for a token that expires.',
      'The service the token is for.',
      'What the token may do.',
      'The login the issuer signs in with.',
    ])
      if (!text.includes(line)) issuerLacks.push(`the sheet does not say "${line}"`);
    await shot('presented-issuer');
    if (issuerLacks.length > 0) fail('presented.issuer', issuerLacks.join('; '));
  } finally {
    await context.close();
  }

  return out;
}

/** What of a sheet is wider than its place: each element that scrolls sideways and holds more than it shows, and each label that ends past the sheet's edge. */
const OVERFLOW_READ = (selector) => {
  const dialog = document.querySelector(selector);
  if (dialog === null || !dialog.hasAttribute('open')) return null;
  const edge = dialog.getBoundingClientRect().right;
  const reach = (element) => {
    const range = document.createRange();
    range.selectNodeContents(element);
    return Math.max(element.getBoundingClientRect().right, range.getBoundingClientRect().right);
  };
  const sticking = (container) =>
    [...container.querySelectorAll('*')]
      .filter(
        (element) =>
          element.children.length === 0 &&
          reach(element) > container.getBoundingClientRect().left + container.clientWidth + 1,
      )
      .slice(0, 4)
      .map(
        (element) =>
          `${element.tagName.toLowerCase()}[${element.getAttribute('data-ov-part') ?? ''}] "${(element.textContent ?? '').slice(0, 10)}" to ${Math.round(reach(element))}`,
      );
  // WebKit reports a body's scroll width 8 px over its client width on a sheet that holds nothing wide (the same sheet, with ordinary labels): what scrolls sideways is what has something reaching past the container.
  const scrolls = [...dialog.querySelectorAll('*')]
    .filter(
      (element) =>
        element.scrollWidth > element.clientWidth + 1 &&
        ['auto', 'scroll'].includes(getComputedStyle(element).overflowX) &&
        sticking(element).length > 0,
    )
    .map(
      (element) =>
        `${element.tagName.toLowerCase()} ${element.scrollWidth} > ${element.clientWidth} (${sticking(element).join(', ')})`,
    );
  const past = [...dialog.querySelectorAll('label')]
    .filter(
      (label) =>
        label.getBoundingClientRect().right > edge + 1 || label.scrollWidth > label.clientWidth + 1,
    )
    .map((label) => (label.textContent ?? '').slice(0, 12));
  return { scrolls, past };
};

/** A plugin names a setting and an input of its issuer by one long word, the longest a label may be: the sheet that makes an issued credential holds it in the label's track and does not scroll sideways. */
async function longwordsSection(browser, engine, viewportName, viewport, origin, plant) {
  const { out, fail } = reporter(`${engine} ${viewportName}`);
  const { page, context, errors } = await scenePage(browser, origin, viewport, 'longwords');
  const shot = async (name) => {
    if (SHOTS === '') return;
    mkdirSync(SHOTS, { recursive: true });
    await page.mouse.move(1, 1);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${engine}-${viewportName}.png`) });
  };
  try {
    for (const error of errors) fail('page.error', `longwords: ${error}`);
    if (plant !== undefined) await plant(page);
    await sleep(200);
    await page
      .getByRole('button', { name: 'New issued credential', exact: true })
      .click({ timeout: 4000 });
    await page.waitForSelector(`${ISSUED_DIALOG}[open]`, { timeout: 4000 });
    const opening = await page.evaluate(ISSUED_READ, ISSUED_DIALOG);
    const issuer = opening?.selects
      .find((select) => select.label.startsWith('Issuer'))
      ?.options.map((option) => option.label)
      .find((label) => label.includes('tokens'));
    if (issuer === undefined)
      fail(
        'longwords.issued',
        `the issuers are ${JSON.stringify(opening?.selects.map((select) => [select.label, select.options.map((option) => option.label)]))} (wanted one that makes tokens, to read its settings)`,
      );
    else {
      await page
        .locator(ISSUED_DIALOG)
        .getByLabel(/^Issuer/)
        .selectOption({ label: issuer }, { timeout: 3000 });
      await sleep(500);
      const seen = await page.evaluate(OVERFLOW_READ, ISSUED_DIALOG);
      await shot('longwords-issued');
      if (seen === null || seen.scrolls.length > 0 || seen.past.length > 0)
        fail(
          'longwords.issued',
          `the sheet that makes an issued credential scrolls sideways in ${JSON.stringify(seen?.scrolls)} and has labels past its edge ${JSON.stringify(seen?.past)} (wanted a label of one long word broken in its track: nothing wider than its place)`,
        );
    }
  } finally {
    await context.close();
  }

  return out;
}

/** One run of a section in an engine: the failures it has. */
async function runSection(browser, engine, section, viewportName, plant, scenes, sink) {
  const viewport = NATIVE_VIEWPORTS[viewportName];
  if (section === 'scenes')
    return scenesSection(
      browser,
      engine,
      viewportName,
      viewport,
      origin,
      plant,
      scenes ?? SCENES,
      sink,
    );
  if (section === 'a11y')
    return a11ySection(
      browser,
      engine,
      viewportName,
      viewport,
      origin,
      plant,
      scenes ?? SCENES,
      axe,
    );
  if (section === 'keyboard')
    return keyboardSection(browser, engine, viewportName, viewport, origin, plant);
  if (section === 'idle')
    return idleSection(browser, engine, viewportName, viewport, origin, plant);
  if (section === 'reset')
    return resetSection(
      browser,
      engine,
      viewportName,
      viewport,
      origin,
      plant,
      scenes ?? RESET_FLOWS,
    );
  if (section === 'refusal')
    return refusalSection(browser, engine, viewportName, viewport, origin, plant);
  if (section === 'delete')
    return deleteSection(browser, engine, viewportName, viewport, origin, plant);
  if (section === 'entry')
    return entrySection(browser, engine, viewportName, viewport, origin, plant);
  if (section === 'multiline')
    return multilineSection(browser, engine, viewportName, viewport, origin, plant);
  if (section === 'polish')
    return polishSection(browser, engine, viewportName, viewport, origin, plant, axe);
  if (section === 'presented')
    return presentedSection(browser, engine, viewportName, viewport, origin, plant);
  if (section === 'longwords')
    return longwordsSection(browser, engine, viewportName, viewport, origin, plant);
  if (section === 'bind')
    return bindSection(browser, engine, viewportName, viewport, origin, plant, axe);
  if (section === 'connections')
    return connectionsSection(browser, engine, viewportName, viewport, origin, plant, axe);
  if (section === 'issued')
    return issuedSection(browser, engine, viewportName, viewport, origin, plant, axe);
  if (section === 'revocations')
    return revocationsSection(browser, engine, viewportName, viewport, origin, plant, axe);
  if (section === 'rail')
    return railSection(browser, engine, viewportName, viewport, origin, plant);
  return liveSection(browser, engine, viewportName, viewport, origin);
}

if (CONTROL === '') {
  const failures = [];
  for (const engine of engineNames) {
    const browser = await launch(engine);
    try {
      for (const [index, viewportName] of viewportNames.entries()) {
        for (const section of SECTIONS) {
          // The keyboard, the idle page and the live page do not depend on the viewport.
          if (index > 0 && ['keyboard', 'idle', 'live'].includes(section)) continue;
          const started = Date.now();
          const sink = {};
          // The reset's flows do not depend on the viewport either, but its dialog and its panels are laid out by it: the other viewports draw the one of a damaged store.
          const found = await runSection(
            browser,
            engine,
            section,
            viewportName,
            undefined,
            section === 'reset' && index > 0 ? ['damaged'] : undefined,
            sink,
          );
          report.runs[`${engine} ${viewportName} ${section}`] = {
            failures: found,
            seconds: Math.round((Date.now() - started) / 100) / 10,
          };
          failures.push(...found);
          console.log(
            `${engine} ${viewportName} ${section}: ${found.length === 0 ? 'ok' : `${found.length} failure(s)`} (${Math.round((Date.now() - started) / 100) / 10} s)`,
          );
        }
      }
    } finally {
      await browser.close();
    }
  }
  if (process.env.REPORT) writeFileSync(process.env.REPORT, JSON.stringify(report, null, 1));
  server.close();
  if (failures.length > 0) {
    console.log(`\n${failures.length} failure(s):\n${failures.join('\n')}`);
    process.exit(1);
  }
  console.log(
    `\nthe Credentials page drew ${SCENES.join(', ')} with the words and boxes it should, passed axe, was reached by Tab in its order, read nothing while idle or off the screen, followed a lease, and reset the store behind a typed phrase, in ${engineNames.join(' and ')} at ${viewportNames.join(' and ')}`,
  );
} else {
  const { section, scenes, named, allowed, plant } = CONTROLS[CONTROL];
  const engine =
    engineNames.length === 1 || process.env.ENGINES !== undefined ? engineNames[0] : 'chromium';
  const viewportName = viewportNames[0];
  // Side by side: the two pages do not depend on each other, and a step of the shard is held to the seconds of its table.
  const browsers = await Promise.all([launch(engine), launch(engine)]);
  try {
    const [clean, perturbed] = await Promise.all([
      runSection(browsers[0], engine, section, viewportName, undefined, scenes, {}),
      runSection(browsers[1], engine, section, viewportName, plant, scenes, {}),
    ]);
    const cleanFailures = clean.filter((line) => line.startsWith(named));
    const seen = perturbed.filter((line) => line.startsWith(named));
    const stray = perturbed.filter((line) => !allowed.some((name) => line.startsWith(name)));
    console.log(
      `\nwithout the perturbation (${engine}): ${cleanFailures.length === 0 ? `${named} holds` : cleanFailures[0]}\nwith it: ${perturbed.length === 0 ? 'no failure' : perturbed.join('\n         ')}`,
    );
    const detected = cleanFailures.length === 0 && seen.length > 0 && stray.length === 0;
    console.log(
      detected
        ? `\nNEGATIVE CONTROL "${CONTROL}": detected (${seen[0]})`
        : `\nNEGATIVE CONTROL "${CONTROL}": NOT DETECTED (clean: ${cleanFailures.length} ${named} failures; perturbed: ${seen.length}; others: ${stray.join(' | ')})`,
    );
    console.log(`its assertion, to remove with ASSERTION_OFF: ^${named.replace('.', '\\.')} `);
    if (process.env.REPORT)
      writeFileSync(
        process.env.REPORT,
        JSON.stringify({ control: CONTROL, clean, perturbed }, null, 1),
      );
    server.close();
    process.exit(detected ? 0 : 1);
  } finally {
    await Promise.all(browsers.map(async (browser) => browser.close()));
  }
}
