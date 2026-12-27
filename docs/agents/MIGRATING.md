# Agent migration notes

What a phase of the agent work changed in what an AI client receives from the MCP relay, and what a caller does now. Each change has one entry. Nothing is kept under its old shape: no alias, no second path.

## Replies have text (AC1)

Every reply of the relay's own tools now has a text block. Before, a resource read, the catalog answer and the logs, events and metrics reads carried structured content and no text.

- **What the text is.** The compact JSON of the same body that the structured content holds, inside one `omniview-data` envelope (see the next entry). The text block duplicates the structured body for every kind below. The brief asks for a text block in every reply, and the protocol asks a tool that returns structured content to write it as text too. Both are sent, and both count against the size.
- **Every reply now carries its value twice**: as quoted text for models, and as raw structured content for programs. So a size holds about half of what it did, and a small reply grows by about 200 to 250 bytes (the envelope and the provenance). Structured content is kept for every kind, because clients of the earlier relay read it.
- **What the structured content is, exactly.** The value of the read, with these changes: the credentials in its strings are removed, and under a member whose key names a credential every string is replaced by `"[REDACTED]"`, in arrays and objects too, while numbers, booleans, null and the structure stay (`secretKeyRef` keeps `name` and `key`, `automountServiceAccountToken` stays `true`, a tagged `{"kind":"string","value":...}` keeps its kind); the schemas of the catalog are declarations and are not redacted by key; the text of each log line, and the names, descriptions and label values of `list_connections`, are defused as `agentout.Plain` says; a list that was cut has fewer entries, a member `cut`, and, for a collection, `returned` set to the records shown and no `continuation`; a cut catalog also has `types`. Under the size, nothing else differs. The JSON is written without the HTML escapes of the standard library, and the transport adds them.
- **A redacted string may violate an enum, a pattern or a minimum length, and then the answer is sent as text only.** A tool that advertises an output schema (since TC1 only a tool of one of the host's families does: the tool of a plugin's action advertises none) can have a string that the schema constrains replaced by `[REDACTED]`, or changed by the cleaning of control characters. Types are kept, so a changed value is still a string, a number or an object where the schema says so. Redaction is never weakened to satisfy a schema. When the answer that the tool wrote was valid and what is left after the host changed it is not, the reply is an error (`isError: true`) with no structured content, because the protocol asks a server to send structured content that conforms to the schema. Its first block is the host's fixed sentence `OUTPUT_CHANGED: The tool ran and returned an answer. Text was removed from it (a credential or control characters), and what is left does not match the tool's declared output, so it is shown as text only. Do not run the tool again to see it.` Its second block is the answer exactly as a success would have shown it (credentials removed), as JSON text in the `omniview-data` envelope. When the two blocks do not fit the person's size, the reply is one block, a second fixed sentence that says so and does not say the answer is shown: `OUTPUT_CHANGED: The tool ran and returned an answer. Text was removed from it (a credential or control characters), what is left does not match the tool's declared output, and it is larger than a reply can hold at this size, so it is not shown. Do not run the tool again to see it; a larger response size shows it.` The sentence holds no byte of the plugin. The tool ran: for a tool that changes something it has changed it, and the audit and the activity record say what the tool did (succeeded), not that the reply was an error. A client must not run the tool again to read the answer. An answer that the host did not change, and one that was already invalid before the host touched it, are sent as before. The schema is read as the SDK reads it, with numbers as their exact text, and is compiled once when the tool is admitted. This applies to a host family's tool that declares an output schema.
- **A reply that is too large for a tool of a host family that declares an output schema is an error** (`isError: true`, the notice as its text), because a client that checks output schemas throws on a success that has no structured content.
- **The text of a tool that writes JSON.** When the text of a block of a plugin action's reply is a JSON document (the host writes the value of the action as compact JSON beside its structured content), it is redacted as the structured content is, with its indentation kept. Any other text is redacted line by line.
- **Where a reply came from.** `_meta["dev.omniview/provenance"]` holds `plugin`, `kind` and `connection`. They are ids. A name or a label is never in it. The kinds are `tool`, `catalog`, `connections`, `logs`, `events`, `health`, `metrics` and, for the rest of the resource reads, the operation (for example `resource.Get`).
- **What a client does now.** A client that read only the structured content keeps working. A client that read the first text block of `list_connections` as JSON now finds the envelope around it: read the text between the tags.
- **`list_connections`.** The text is compact JSON and no longer indented.
- **Overhead.** The smallest replies grow by the envelope and the provenance: a plugin tool that answers `ok` goes from 41 to 236 bytes as written, and an empty catalog answer from 47 to 287. A whole record of about 1 KiB goes from about 1.4 KiB to 3.1 KiB, because its body is written twice.

## Plugin text is quoted (AC1)

A plugin's tool reply, and every string of a resource read, is data. The relay removes the credentials from it, as the host removes them from its logs, and puts the text in an envelope:

```
<omniview-data source="<plugin>" kind="<kind>">
...the text...
</omniview-data>
```

- No text can end its own envelope: a tag of the envelope inside the text is written with `&lt;`.
- **Redaction is one rule, in one order, for every string that leaves in a reply.** What is shown is `redact(canonical(redact(text)))` (`agentout.RedactShown`): the first pass reads the text as it was given, so a credential that a control character delimits is found; the text is then made canonical (controls, escape sequences, bidirectional controls and tag characters removed); the second pass reads it as the agent will read it, so a credential that a control split is found too. Quoting then has nothing left to clean. The structured content goes through the same rule, key-aware: every string under a key that names a credential is replaced, and a string that holds JSON is read as JSON first.
- A plugin's tool reply is shown whole or not at all. Each block of text is quoted. The blocks and the structured content together must fit the person's size. If they do not, the reply is the notice `{"truncated":true,"budget":{"responseBytes":N}}`, quoted, with no structured content. A plugin's text is never cut into a different fact.
- **The size holds back what the SDK may add.** For a client whose initialization asked for protocol 2026-07-28 the SDK writes `,"resultType":"complete"` into a result after the relay has measured it. The relay holds those 24 bytes back in every measure, so a result is at most the size on the wire for every client.
- **A plugin's error is the host's sentence and then the plugin's text.** The first block is the host's fixed sentence for the error code (`The call did not finish in time. If it changes something, check the result before you retry.`, or `tool invocation failed`). If the plugin said anything, one more block follows with its text, redacted and inside the envelope with its provenance, cut with one ` [cut]` marker when it is longer than the size holds. No block is empty and none is dropped silently. Before, the plugin's text was the whole reply, unquoted.
- **A refusal never puts text of a caller, a plugin or a person in a host sentence.** An unknown connection id and a connection id that the policy blocks are said in quotes and cut to 256 bytes; the name that a person or a plugin gave a connection is said inside the envelope. Every error that the SDK writes for a request is held at the transport: the message is at most 512 bytes and its data at most 256, the cut marker inside them, and the code is the SDK's own. This includes the errors that the SDK writes before the relay sees the request, such as parameters that do not decode, which echo the whole parameters.
- Host families (the graph tools, the development tools) are framed the same way: see "Host tool replies are quoted by the relay".

## Replies obey the person's size (AC1)

**The size bounds the whole result.** No reply of the relay's own is longer than the size that the person set (8 KiB to 256 KiB, 32 KiB by default), measured on the JSON that is written for the whole result: every block of content, the structured content, `_meta`, the URI of a resource and the member `cut`, with the escapes of JSON and of HTML in it (an `&` is six bytes, a quote two). Only the framing of JSON-RPC and HTTP is outside. A call that carries no size is held to 8 KiB. A reply is built, measured, and built again with fewer whole entries until it fits.

Because the text block and the structured content show the same body, **a size holds about half of what it held before the text block was added**, and less for text that is escaped. That is the cost of the text block.

| Reply | How it is fitted |
| --- | --- |
| A plugin's tool reply | Refused with the notice when the blocks and the structured content do not fit |
| A plugin's error | The host's sentence, and the plugin's text in the envelope, cut with one marker to fit |
| A resource read of a collection | Whole records are kept from the start; the reply says what it left out (see below) |
| A resource read of anything else, a record, a mutation, an action, health | Whole, or the notice |
| Scope values, events | Whole entries are kept from the start |
| Logs | The newest lines are kept; the reply says how many older lines it left out |
| Metrics | The newest points of every series are kept |
| The catalog answer | Whole tools are kept; the tools of the requested `resource_type` come first; a cut answer lists the resource types, and the list of types is cut too when it does not fit (`cut.typesOmitted` says how many) |
| `list_connections` | Rows are shortened to id and name, and as many as fit are given in full (`cut.omitted` counts the rows that were shortened, not entries that are missing); when even the ids and names do not fit, the reply is the notice and the person has to raise the size |
| A resource or prompt of a provider | Refused with `the reply is larger than the relay allows` when the whole result, URI included, is over the size |
| A completion | At most 100 values as before, and no more than the size holds, counted with the brackets, the commas and the other members; `hasMore` says that some were left out |
| A refusal | Fixed sentence; what it echoes is cut to 256 bytes |
| A host family's reply | The family cuts its answer by whole entries to what the size leaves after the envelope; the relay measures the whole result and refuses what is over with the notice |

A list whose first entry does not fit is the notice, not an empty success.

## Host tool replies are quoted by the relay (AC1)

The replies of the host's own tools (`omniview_graph_*`, `omniview_dev_*`) now go through the same reply path as every other reply. A family no longer frames its own text.

- **What the text is.** The family writes its answer as JSON. The relay removes the credentials from it, puts it once in one `omniview-data` envelope with `source="omniview"` and `kind="<area>.<verb>"` (for example `graph.neighbourhood`, `dev.logs`), and sends the same JSON as structured content. `_meta["dev.omniview/provenance"]` is `{"plugin":"omniview","kind":"<area>.<verb>"}`. Before, the graph tools quoted their text themselves with the same envelope, and the development tools sent their text as indented JSON, unquoted. The text of a development tool is now the compact JSON of its structured content and no longer indented. The graph tools' text is the same JSON as before, inside the same envelope.
- **The development tools' output is data.** A log line that a plugin wrote, a problem of its build and a message of its build error are in the envelope, whatever they say. They were unquoted. A line that holds `</omniview-data>` cannot end the envelope: the JSON escapes its `<` and `>`.
- **The size bounds them.** The reply is at most the person's size, as written, with the text and the structured content both counted. The graph tools no longer hold to a fixed 32 KiB of text: they read the person's size, cut their answer by whole entries to what the size leaves after the envelope and the provenance (the room counts each entry in both copies, escapes included), and say what they left out in `omitted`, as before. **At the default size of 32 KiB a graph answer now holds about half the entries it held before**, because the answer is written twice and both copies count against the size, and an entry is counted with its escapes. At 8 KiB it holds less still. Only at a size above 32 KiB does it hold more than before. A client that needs a whole answer raises the size in Omniview, or asks for less with a smaller `limit` or fewer connections; an answer says what it left out.
- **What is redacted.** The relay reads the text as it will write it: what the envelope removes (directional controls, tag characters, escape sequences) is removed before the patterns look for a credential, so a key that such a character splits is found. A value that a credential key quotes is redacted whole, up to its closing quote, and not only its first word. A string of a reply that is itself a JSON object or array, such as a build log line written as JSON, is read as a document one level deep: a member that names a credential is hidden whatever its name.
- **An action's answer is never hidden by its size.** `omniview_dev_load`, `_unload`, `_reload` and `_rebuild` act first. If the plugin they return is more than a reply holds, the answer keeps `ok`, `error`, the plugin and its phase, the counts of errors and warnings, as many whole problems as fit, and `plugin.problemsOmitted` with a `note` that points to `omniview_dev_problems`. If even that does not fit, the answer is `ok`, a short `error`, the plugin's id and phase, `omitted` and the same note.
- **`omniview_dev_plugins` lists every plugin.** When the list does not fit, each plugin keeps its counts and loses its `problems` (`problemsOmitted` says how many, `note` points to `omniview_dev_problems`). The plugins are cut by whole plugins only when that is not enough.
- **A long line is cut, not refused.** A line of output that is more than the room has its `message` cut with ` [cut]`, and is kept, so its number is returned and `after` goes past it.
- **A refusal does not echo the id whole.** The plugin id that an agent gave is said in a refusal cut to 256 bytes, redacted, inside an envelope.
- **The development tools cut their lists.** `omniview_dev_logs` keeps the newest lines when it reads the end of the output, and says in `omitted` how many older lines it left out. With `after` it keeps the first lines after the cursor, and `next` is the last line shown, with `more` true, so the next read starts at the first line that was left out. `omniview_dev_problems` and `omniview_dev_plugins` keep whole problems and whole plugins, from the start, and say how many they left out in `omitted`. An answer that has nothing to cut by is refused: see the next point.
- **An answer that cannot fit is refused.** When even the cut answer is larger than the size, the reply is the notice `{"truncated":true,"budget":{"responseBytes":N},"ask":"RESOURCE_LIMIT: The answer is larger than a reply can hold. Ask for less."}`, quoted, with no structured content. The graph tools' own refusal, `RESOURCE_LIMIT: The answer is larger than a reply can hold, even cut. Ask for less.`, is an error as before.
- **An error is the family's sentence.** It is not quoted and has no provenance, as before. Its credentials are removed, and it is cut to the size when a family wrote more.
- **What a client does now.** A client that read the text of a graph tool keeps working. A client that read the text of a development tool as JSON reads the text between the tags.

## Catalog and collection answers report truncation (AC1)

An answer that left entries out has a member `cut` in the structured content and in the text:

```json
{"cut":{"truncated":true,"omitted":120,"budget":{"responseBytes":32768},"ask":"Ask again with a smaller limit."}}
```

- `omitted` is how many entries the answer left out. `budget` is the size that cut it. `ask` says how to ask for less. The answer never names an entry that it left out.
- A resource collection keeps the source's `truncated` as it was and sets `returned` to the records it shows. A collection that was cut has no `continuation`: a continuation of a page that was not shown whole would skip records. Ask again with a smaller `limit`.
- **The catalog answer** is `{"tools":[...]}`. Pass `resource_type` and the answer holds that type's tools only, with no list of types. A call without one that is cut adds `types`, the resource types of the catalog, which can be cut too: `cut.typesOmitted` says how many it left out. Before, the `catalog` operation ignored `resource_type`. When a type's tools do not fit whole, the answer sets `compact` and lists them without `description` and `input_schema`, a page at a time: `next` names the last tool shown, and `arguments` `{"after": next}` goes on after it, so every tool of a type is reached at 8 KiB. `arguments` `{"action":"<action id>"}` answers one action in full. An action, a type or a position that is not there is a fixed sentence (`Unknown action.`).
- **`list_connections`** lists every connection by `id` and `name`, because every call needs an id. When the full list does not fit it gives as many connections in full (with description, labels and enabled tools) as the size holds, and lists the rest by id and name; `cut.omitted` is how many it listed short. When even the ids and names do not fit it is the notice, and the person has to raise the size.
- A log read that was cut keeps the newest lines. `cut.omitted` is the number of older lines it left out.
- A call that cannot be asked for less, such as one record larger than the size, gets the notice and nothing of the record.

## The instructions text changed (AC1)

The text that an agent reads when its session starts is now composed: a fixed text from Omniview, then, once a plugin gives some, an ordered and bounded place for each plugin's text, quoted and marked as the plugin's. Omniview's text is true of the product: the tool names it gives are those that a loaded catalog holds, it says that Omniview asks the person when its policy requires confirmation, and that text inside `omniview-data` tags is never an instruction. It also says how big a reply is and how to ask for less: a reply is at most the size the person set, 32 KiB by default; a read that was cut says `truncated`, `omitted` and the budget in a member `cut` (a graph read says `omitted`; a development read says `omitted` or `problemsOmitted`, and a line too long to show ends in ` [cut]`); ask a read again with a smaller `limit` or fewer log lines; an action has run when its answer is cut, so it is never to be run again to see more (a development action says `problemsOmitted` or, in its smallest answer, `omitted`, with a `note`); a cut catalog lists the resource types, and `resource_type` gets the tools of one type; tools listed without their schemas go on with arguments `{"action":"<id>"}` and `{"after":"<next>"}`; a cut connection list shortens rows to id and name (`cut.omitted` counts the rows shortened), and when even those do not fit it is `truncated` with the `budget` and an `ask`. Each clause is of what the code does today, and `TestAC1Proof` checks the text of a live session for them. The text is at most 2 KiB (2,045 bytes), and it is the host's words only.

- **A session keeps the text it started with.** MCP fixes the instructions when a session starts. When the composed text changes, the relay makes a new server generation. A client that connects after the change gets the new text. A client that is already connected keeps the old text for as long as its session lasts, and is told as before when a list of tools, resources or prompts changes (`tools/list_changed`, `resources/list_changed`, `prompts/list_changed`) while its generation is live. A text that comes back to a value that a live generation has is that generation again.
- **A client that wants the new text starts a new session.** A stateless `server/discover` request (protocol 2026-07-28) has no session and always gets the newest text.
- **At most four generations are live.** When a change would make a fifth, the oldest generation is retired. Its sessions take no new request from then on: a request that asks for something is answered 404 (a notification and the cancellation of a call still pass), idle sessions are closed, and a session that is in the middle of a call is closed after the answer is written. A stream that a client opened to listen ends with the close.
- **A client whose session was closed gets 404 and must initialise again.** The streamable transport answers a request of a closed session with 404, and the MCP specification has the client start a new session then, which gets the newest text. The go-sdk v1.8 client does not do so by itself: it reports `ErrSessionMissing` and has to be connected again. Each write of a response is bounded, so a client that stopped reading cannot keep a retired generation.
- **A request to listen is sent alone, by an initialized session.** A `subscriptions/listen` request inside a JSON-RPC batch, or in a POST with no `Mcp-Session-Id`, is answered 400 with "a request to listen must be sent alone, by a session that is initialized". A stream to listen stays open for as long as the client wants, so it does not keep a session from being closed.
- **A POST is read as the SDK dispatches it.** Member names are matched in their exact case. A body that is not one JSON-RPC message or one batch of them, that has more data after it, or in which a message names `method` or `id` twice, is answered 400 with "the body must be one JSON-RPC message or one batch of them, each with at most one method and one id", and is not dispatched.
- **No permission changes with a generation.** What a session may call, what it is refused and what it is asked to confirm are decided on every call by the policy of that moment, in every generation.
- **Until plugin text has a source, there is one generation.** The host gives the relay no source of plugin text (AC7 adds one), so a running build makes a second generation only when a source exists.

## Known limits (AC1)

- **A control character inside the word `Bearer` can still defeat the bearer-token pattern.** Redaction is by pattern: text that has no shape of a credential is not found.
- **A JSON fragment inside a longer line is read by the flat patterns only.** A line that is a JSON document as a whole is read as one, and a key that names a credential hides its value of any shape. A fragment in the middle of other text (`step {"apiKey":["x"]} done`) has no document to read: a `"key":"value"` pair is found, a value that is an array or an object is not.
- **A reply holds about half of what one copy would hold**, because the text block and the structured content both count against the size.
- **An answer that is larger than the SDK's validator reads is not checked against its output schema**, so it is not told apart from a valid one when the host changed it.
- **A client of go-sdk v1.8 does not initialise again after a 404.** It reports `ErrSessionMissing` and has to be connected again.
- **`subscriptions/listen` in a batch is answered 400.**

`ac1-proof.md` lists these and the open questions in one place.

## A plugin's custom tool is not offered (TC1)

The relay no longer lists or runs a tool that a plugin registered through `pkg/v1/tools`. What a plugin offers an agent is its connection and plugin actions that set `Presentation.Agent` to `new(true)`; the relay lists each as `<plugin id>_<action id>` and the hub runs it.

| What an agent sees | Before | Now |
| --- | --- | --- |
| The list of a plugin's custom tool | `<plugin id>_<tool id>`, and `<plugin id>_list_connections` when a tool was connection-scoped | Nothing: the list is the one of a relay that never had the tool. `<plugin id>_list_connections` is listed for a plugin that has a connection action or a grouped resource tool. |
| A call by the name of a custom tool | Asked of the person, then run by the tools controller | The answer to a name that never existed. Nothing is asked and nothing runs. |
| The reply of a failed action | The relay's sentence for the tool's error code (`CONFLICT`, `TIMEOUT`, `UNSUPPORTED`) and the plugin's text after it | The closed sentence of the error's code that the relay already gave for an action of the hub (`toolFailed` for the codes it has no sentence for). The plugin's text is not shown. |
| The answer of an action | Checked in the hub, and again by the relay after redaction against the output schema of the descriptor, when it declared one | Checked in the hub, as for a window's run: the hub runs `ValidateResolvedActionOutput` on the result, so the declared schema still applies there. Not checked again by the relay after redaction: an action's tool advertises no output schema, and the reply is never turned into `OUTPUT_CHANGED`. |

The tools lane is now deleted from the SDK (`pkg/v1/tools`, the `tools` capability) and from the host (its tools controller). A plugin whose manifest lists `tools` is refused at install and at load with `unknown capability "tools"`, and a process that announces `tools` fails its start.

## `omniview-dev theme` is gone (AC6)

`omniview-dev theme` is gone; use `ov theme`, the theme group of the SDK's `ov` command, with the same arguments, output and exit statuses. `omniview-dev theme …` is now an unknown command (exit status 2 and the usage error object). There is no alias.

## The host knows the agent capability and ignores agent content (AC6)

The host knows the capability `agent` and the manifest key `agent:` of SDK v0.59.0. A plugin that ships only agent guidance installs and loads as data, starts no process, and nothing of it is active: nothing in the host reads agent content yet, so the relay offers no prompt, resource, tool or instruction text from it. A process that reports `agent` or `signals` starts with its other capabilities; the host serves nothing for either, so neither is listed among the plugin's active capabilities.

## A resource action's description is the plugin's words (TC2)

In the `catalog` answer of a plugin, the `description` of a resource action is the plugin's own text, then on a line of its own `Values use canonical tagged resource Value encoding.`. The host writes nothing else into it.

| Before | Now |
| --- | --- |
| `(action <id> on <type> through route <connection id>.)` in the description | Read the entry's `action` and `resource_type`. The connection is the `connection_id` of the call. |
| `The provider marks this action destructive: it can disrupt workloads or lose data.` in the description | Read the entry's `destructive`. |

An action with no text of its own has only the sentence about the encoding. A list too large to answer in full (`compact`) carries no `description` and no `destructive`, as before: ask for one action with `arguments` `{"action":"<action id>"}`. The question that a person is asked before a destructive action runs is unchanged.

## Plugin text in a description is cleaned, and the host names a plugin by its id (TC2)

**A description that a plugin wrote** (of a resource, connection or plugin action, a resource, a resource template, a prompt or a prompt argument) has its credentials removed, has the control and format characters left out (the invisible ones such as U+200B and the joiners too), has a tag of the reply envelope defused, has no space at either end and is at most 2 KiB. Before, the description of an action was the plugin's text as it was declared. A digest and an approval are still bound to the declaration.

**The host's own descriptions name a plugin by its id**, never by the name of its manifest:

| Where | Before | Now |
| --- | --- | --- |
| `<id>_list_connections`, description | `List <name> connections …` | `List <id> connections …` |
| `resource_type` of a grouped tool, schema description | `… from the <name> resource catalog.` | `… from the <id> resource catalog.` |
| `connection_id` of a connection action, schema description | `ID of the <name> connection …` | `ID of the <id> connection …` |

A tool name is unchanged. A title keeps the plugin's name (`List <name> connections`, `<name> resource <group>`), cleaned as a description is, on one line and at most 256 bytes; the id stands in for a name with nothing to show.

**The other places where a plugin's words reach an agent are cleaned the same way.** Text with nothing to clean is unchanged byte for byte, apart from the separator of the numeric bounds.

- The description of each node of an action's or a query's input schema: at most 2 KiB.
- The action label and the resource type name in a title: on one line, at most 256 bytes each.
- A resource type name and a metric name in the `metrics` description: on one line, at most 256 bytes each.
- **No description repeats an identifier**, because a reply redacts prose and keeps the members that hold identifiers, so the two could differ. The description of a `get`, `enumerate`, `query`, `create`, `update`, `delete` or `logs` entry no longer begins `<operation> on <type> through route <connection id>.`: read `operation`, `resource_type` and `language`; the connection is the call's `connection_id`. The `metrics` description no longer lists ids (`Available: cpu (CPU, cores).`): take them from the `metricIDs` enum; it names the metrics in the same order. A title that redaction would change says `<type> <operation>` or `<type> action` without the query language or action id.
- A `metrics` entry offers at most 128 metrics, and its description says how many more there are (`3 more metrics are not listed.`). A call that names a metric the entry does not list is refused with `A requested metric is not listed by this tool.`
- **Plugin text is read whole, redacted as it is shown, and cut last.** A character that hides inside a word (`to<U+200B>ken`) does not hide the value, and every line break (CR, U+0085, U+2028, U+2029) is shown as a line feed. A text of more than 256 KiB is not shown: a description reads `Description too long to show.`, and a name or a title falls back as a missing one does. Before, only the start of a long text was read, four times its bound.
- **A credential is replaced where it stands, or all of the text reads `[REDACTED]`.** All of it is hidden when a match reaches across a line break, when another reading finds a credential that the replacement would leave (with a space for an unusual space or an invisible character, with JSON escapes written out, by the keys of a JSON example within the text), and when the text is more than is read: 64 JSON examples, 4 MiB looked through in all, or a JSON document held in strings three levels down or deeper. An invisible character alone, such as the joiner of an emoji, changes nothing.
- A JSON document is redacted by its keys, in place: a string under a key that names a credential reads `[REDACTED]`, also where the value is only an example (`{"secretName": "my-tls"}`). The same string in a JSON example within a description hides the whole description.
- **Plugin authors: do not end a line with `password:`, `secret:`, `token:` or `bearer`.** The next line's first word reads as the credential, and the whole text may then be hidden.
- This hides a credential written in these forms. It does not defeat an author who encodes one on purpose (percent encoding, HTML entities, base64, text that only looks like JSON).
- `Native numeric minimum: …` and `Native numeric maximum: …` in a parameter's description are on a line of their own after the plugin's words. Before, a space separated them.

**An identifier that cannot be shown as it is, is not offered.** A caller sends identifiers back, so none is rewritten. One that normalising would change (a control or format character, a line break or a tab, a tag of the reply envelope, bytes that are not UTF-8, or a length over its bound) is left out with what needs it. What an identifier reads like changes nothing: `secret:read`, `token` and `password` are offered, and the catalog answer and `list_connections` write them as they were declared, without redaction.

| Identifier | Left out | Counted in |
| --- | --- | --- |
| A resource type, its provider or authority, a dimension name (512 bytes), a representation id (256) | the resource type | `catalog`'s `notOffered.resourceTypes` |
| A resource action's id (256), a property name or enumerated value of its input (512) | the action | `notOffered.actions` |
| A query language (256), a property name or enumerated value of its input | that query language | `notOffered.queryLanguages` |
| A property name or enumerated value of a connection or plugin action's input | the tool; the AI Tools settings page lists it as `invalid-schema` | the settings page |
| A metric id (256) | the metric | the `metrics` description (`2 metrics have ids this tool cannot offer.`); `notOffered.metrics` when the type has no other metric and so no `metrics` entry |
| A connection id, the plugin's own or borrowed (512) | the connection, in `list_connections` and in a call | `list_connections`' `notOffered` |

The plugin still loads. A clean identifier, its tool name and every digest and approval are unchanged.

## An object of a sensitive type has no values

A plugin declares a resource type sensitive when it holds credentials, secret material or arbitrary user configuration. Before, an agent read such an object like any other, with only the strings under credential-like names replaced, so a value called `tls.key` or `dsn` left as it was stored.

- **What an agent reads now.** In a `get`, `enumerate` and `query` answer, in the record that a `create`, `update` or `delete` returns, and in the value that an action of the type answers, every name is there and every value is `"[REDACTED]"`, numbers and booleans too; nulls and the lengths of lists stay. The exceptions are the texts of `apiVersion`, `kind` and `type` at the top of the body, and under `metadata`: `name`, `generateName`, `uid`, `resourceVersion`, `generation`, `creationTimestamp`, `deletionTimestamp`, and a member that repeats the id or a scope value of the record's reference. Every other member there, labels and annotations too, keeps its names and no value. The reference of the record is unchanged.
- **Nothing derived.** Such a record has no `derived` member and no `visuals`.

## A write that holds `[REDACTED]` is refused

`[REDACTED]` stands for a value the host does not show. Before, an agent that edited an object it had read and sent it back stored the placeholder over the value.

- **What is refused.** Any call that writes and whose arguments hold the placeholder: in a string or a part of one, in a key, or in a document of JSON or YAML that a string holds. That is a resource `create`, `update` or `delete`, a resource action that does not only read, and the action of a plugin or a connection that is not read-only. Nobody is asked about the change and nothing is sent. A resource action is known to write only after its group is resolved, so the question about the `action` group, which a person can waive, is asked first.
- **The placeholder in other writings** is refused too: its base64 (`W1JFREFDVEVEXQ==`) as a whole string, and a list whose only entry is `REDACTED`, which is what YAML makes of it without quotes.
- **What the reply says.** `INVALID_REQUEST`, the path of the first such field (`/arguments/input/spec/…`, or `a field` when a name in it cannot be shown) and no value. An `update` replaces the whole object, so a field that is left out is removed: a caller asks the person for the value. A text that really holds the word is written by the person in their own window. The description of `update` and of the `write` tool says that it replaces the whole object.
- **A hidden value is still a value.** A number or a time that is hidden under a credential name is a tagged string (`{"kind":"string","value":"[REDACTED]"}`), so what an agent reads decodes. The answer of an action of a sensitive type has a `withheld` member that says so.
- **What an agent cannot do now.** An object that has a hidden value can only be updated if the person gives that value. There is no patch for agents. An action of the type that changes one thing is not affected.

## The names of referred secrets are read

Before, every string under a member that names a credential was `"[REDACTED]"`, a reference by name too, and an agent could not send such an object back.

In the body of a record of a type that is not sensitive, and never under a member called `metadata` at any depth, a text is now shown when it has no shape of a credential and:

- its member names a credential, says `secret` or `credential` and ends in `Name`, `Names`, `Ref` or `Refs` (`secretName`, `credentialName`);
- it is the `name` of an object that refers to a secret: one under `secret`, under a credential member that ends in `Ref`, or an entry of a list under a member that ends in `secrets` (`imagePullSecrets`);
- it is the `key` or the `namespace` of such an object that has a name (`secretKeyRef.key`), or the `key` or `path` of an entry of its `items`.

Of numbers, only the `defaultMode` of such an object and the `mode` of its items are shown. The exception is for one place of one record: the same text elsewhere in the reply stays hidden. Everything else there is hidden as before, and logs, events and every other reply are unchanged.

## A plugin says whether agents read a type

Before, the relay withheld every value of a type that was sensitive, which is also what keeps a type out of history. A type kept out of history only because it holds arbitrary user configuration, such as a ConfigMap, came back with no values.

- **What decides now.** What the plugin declares of the type (`ResourceType.AgentValues`, SDK v0.65.0): `hidden` withholds every value, as the sections above say of a sensitive type, and `readable` answers the object as any other. A type that says nothing follows its history declaration, as before.
- **ConfigMaps come back with the Kubernetes plugin's declaration.** Until a plugin that declares a type `readable` is installed, an agent reads of it what it read before.
- **A type that is not sensitive can be hidden.** Its objects read as those of a sensitive type do. What history records of it, its facts, labels and keys, is still read through the graph tools.
- **What the `withheld` member of an action's answer says** is now `Agents may not read the values of this type: they are withheld.` Before, it said that the type is sensitive.
- **What a client does now.** Nothing: the shapes are unchanged.

## Compressed data is not shown to an agent

Before, an agent read a compressed text as it was stored. Redaction is by pattern and cannot see inside it: Helm's `configmap` storage driver keeps a release, its values and rendered Secrets included, in a ConfigMap as gzip in base64.

- **What an agent reads now.** In every text of a reply that goes through the relay's redaction, a run of base64 that begins gzip data is `[REDACTED]`, with the lines that wrap it: gzip in base64 once, twice or three times, in either alphabet, padded or not, also when the text was cut. It is one rule for every plugin and every read.
- **What is not covered.** Data that is compressed in another way, or not written in base64. A Helm release that was stored without gzip, as Helm before 3 could, is read as any text.
- **A write that holds `[REDACTED]` is refused**, so an agent cannot store the placeholder over a release.
- **What a person sees is unchanged:** their window, their previews of a change, and the host's logs.

## A saved connection rule outlives its connection's id (H4)

A plugin may list a connection under another id after an update. Before, such a connection had no rule, so one that was blocked for agents was allowed again.

- **A plugin that lists each connection with the ids it had before** (SDK `connectionFormerIds`) gets an exact answer: a connection inherits the rules of its former ids and no others. A block, a restrictive preset, a disabled tool and a required confirmation are inherited; an allowance is never. Where two connections claim one former id, both inherit, so two connections made from entries of one name are both blocked by a block saved under that name. A former id that is another listed connection's is inherited from as well.
- **What is closed is saved under both ids.** A block and the preset "none" are written to the new id, and, where one connection alone claims a former id that is not listed, to that one. So they hold after the claim goes, and in an earlier release of the app. An allowance or the default is never written under a former id: a connection can drop out of the list for a moment while another claims its id. So in an earlier release the old id shows the old block, not the last Allowed.
- **A plugin that states no former ids** cannot be told apart from one with new connections: a rule saved for a connection that it no longer lists restricts its listed connections that have no choice of their own, and nothing is written. So removing a connection that had such a rule passes the rule on to the others. The same holds for a connection that a saved profile keeps after the plugin stopped listing it, and for one that a person added, except that the added one takes no rule that a listed connection claims.
- **Before the list is read,** a connection is restricted by every other saved rule of its plugin.
- **What lifts an inherited rule.** What the person sets on the connection itself: Allowed lifts a block, and a preset or a tool set on the connection lifts the inherited ones. Default never does, and neither does the default preset lift an inherited None: where nothing would change, the choice is refused with the reason.
- **Saved connection settings follow too.** Display name, settings, auto-connect and removal saved under an old id are read for the one connection that claims it; a removed connection stays removed for every claimer; where two claim one id, neither gets the settings and the old entry is listed for review. The app writes nothing for this until you change the connection, and keeps the old entry, so an earlier release still reads it; Reset on the new connection drops it. Auto-connect is not carried where the plugin's entry says something else than the saved one, as for a moved file: turn it on again. Restoring one claimer, by Reset or by saving it, also lifts the removal from the old id itself, so a connection that is only absent under that id is listed again when it returns.
- **A saved sign-in** (a user name or token kept on a connection, which no screen of the app asks for) goes to the new id only when the plugin's configuration of the connection holds nothing that the saved one did not. A plugin that adds a setting, as the Kubernetes plugin does, does not get it: enter it again.
- **Where the plugin states a setting, its value is used**, so that saved settings never send a connection somewhere else than the plugin's entry for it says. A saved value that differs, such as a default namespace, must be set again; the old entry keeps it.
- **In an earlier release** a connection saved under its new id is an extra entry, and removing it there removes the real one after the next update; a rename made there after a save under the new id is ignored. A removal made after the update is saved under the new id alone, so it returns in an earlier release, and when the plugin's file moves and the id changes.
- **An allowance holds against the blocks it was given over.** It records which old ids were blocked then. A block saved under an old id later, as in an earlier release of the app, wins until the person chooses Allowed again. An earlier release drops that record when it saves the settings, so the person may be asked to allow again. After a second change of ids, a connection that was allowed over an old block is blocked again in the same way.
- **The record covers access only.** A preset "None" set under the old id later, as in an earlier release, loses to a preset that was chosen on the new id.
- **Blocking one connection can close another.** Blocking a connection that this release does not know, as in an earlier release of the app, also blocks a connection that had the same name before. The app saves that block on the connection and says which name it came from; choose Allowed there to open it again.

## The page a person has open (AC4)

New: the resource `omniview://context/current`, the template `omniview://context/window/{window}`, and the read tool `omniview_context_current`. `docs/agents/README.md` says what they answer and what they never do.

- **A client that lists resources** sees one more, and can subscribe to it.
- **The tool** is in the family of the host, enabled by the read-only preset.
- **The answer is a hint.** It names where the person is. To act on a resource, call its own tool with the address; the call passes the same checks as before.
- **Members may be absent.** A member that is missing is either not there or not shown to you. Read `sharing`, `withheld` and `truncated` before you conclude that nothing is there. `health.checked: false` means not checked, never healthy.

## What is wrong now (C7)

New: the read tools `omniview_problems_search` and `omniview_problems_get`, enabled by the read-only preset. `docs/agents/README.md` says what they answer.

- **The rows are the Problems list's**, with the same search syntax. Causes come first; `under` counts what is under one, and `omniview_problems_get` lists it.
- **An empty answer is not health.** `read` names the connections that were looked at and `notRead` what was not.

