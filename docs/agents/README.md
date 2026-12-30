# Agents and the page you have open

An AI client that is connected to Omniview's agent server can ask what you are looking at. It reads `omniview://context/current`, or calls the tool `omniview_context_current`. Both give the same answer, and neither changes anything.

The rule: **the page never widens what an agent may read.** The answer only says where you are. Every name and value in it passes the same switches as a direct read by the agent.

## What an agent sees

Only while the agent server is on and you have answered what it may be told. The answer can hold:

| Part | What it says |
| --- | --- |
| Page | The kind of page, the plugin, the page's title and breadcrumbs |
| Connection | Its id and name |
| Subject and focus | The resource, resource type or connection that the page is about, and the row or node you pressed: the address, and the label that the page shows |
| Selection | How many rows are selected and the first of them. Only when you share "The page and the selection" |
| Scope | The namespaces or other scope values that the page is read in |
| Panel | Which tool of the bottom panel is shown, and its resource or connection. Never its output or its title |
| Unsaved | Whether the page has unsaved edits. Not the edits |
| Health | For the resource in front of you: how many checks found a problem, how severe, and the ids and titles of up to 5 of them. Never the sentence or the evidence of a finding |
| Signals | For the resource in front of you: up to 6 current values, and up to 5 recent events of severity warning or worse. Only where the agent may read telemetry |

It also says which window it speaks of, the names of your other visible windows, and when it was read. The window is the one you used last. An answer is at most 8 KiB. What does not fit is cut, and counted.

An agent that subscribes is told when its own answer changes, at most once a second.

## How to turn it off

| To stop | Do this |
| --- | --- |
| All of it, now | Press the **Sharing page** or **Sharing selection** item on the status bar, then **Stop sharing** |
| All of it, or only the selection | Settings, Agent access, **Shared with agents**: Nothing, The page, or The page and the selection |
| One connection | Set the connection to **Blocked** under Settings, Agent access |
| Everything an agent can do | Switch the **Agent server** off |

The policy also has switches that the new interface does not show: the tools of one connection, such as its telemetry tools, and each plugin. What you set of them in the current interface's AI tools settings holds here too. With a connection's telemetry tools off, the answer has no signals of it. Check results stay: they are not telemetry.

With sharing off the answer is `{"sharing":"off","note":"Context sharing is off."}` and nothing else, and Omniview holds no record of your page. Turning it back on shows only what you have open from then on. Stopping does not take back what an agent has already read.

The default level is **The page**. An installation whose agent server was already on shares nothing until you answer the notice that asks.

## What stays hidden

- **A blocked connection, a switched-off plugin, a connection that Omniview does not know.** The answer holds no id, name, title or resource of it: only `"withheld":{"page":1,…}`. The three read the same, and a subscriber is not told when you move around there.
- **A connection whose resources the agent may not read** (a preset of none, or the read tools switched off). The agent is told the connection, the plugin, the kind of page, whether the page has unsaved edits and which tool the bottom panel shows, and nothing that is on the connection.
- **A type whose values are hidden from agents**, such as a Secret. The agent is told the address of the object (provider, type, scope and id) and no label, part, title, breadcrumb, health or signal.
- **What you type.** No search text, no form content, no editor content, no terminal or log output.
- **Credentials and compressed data** in titles, labels and event messages are removed. An id that would have to be changed to be shown is left out and counted.
- **But not at once what a source answered before you changed it.** After a source is edited, signed out or reconnected, an agent can get the earlier answer for up to 15 seconds.

Omniview keeps the record in memory, one per window. It is not written to disk, logged or traced. Each read by an agent is in the audit log, without its content.

What came of reading the signals of a resource for an agent is also kept in memory, so that an agent that asks again does not make the cluster answer again: the names of up to 6 signals with their values, and at most 5 events, credentials removed, each reason and message cut to 512 bytes. What could not be read is kept as the word for why, never the source's own text. It is dropped at the end of the 15 seconds in which it was read, also when you switch sharing off in between. It is shown only after the same permissions are asked again, so a permission that you take away holds at once.

## What is wrong now

`omniview_problems_search` gives an agent the rows of the Problems list, causes first, and takes the list's own search (`docs/problems/SEARCH.md`). `omniview_problems_get` gives one problem: its causes with why, and the problems under it. Neither changes anything.

- A problem of a blocked connection, of a connection that is no longer listed, of a switched-off plugin, of a resource that the agent may not read or of a type whose values are hidden is not in the answer: no row, name or count. A cause that is left out this way leaves its problems standing by themselves.
- A run or a resource whose type cannot be told is left out. Of a connection that the agent may see and not read, only the row of the connection itself is given.
- With a plugin's content switched off, a row says how severe and about what, and none of the plugin's words.
- What a check of a plugin that is switched off for agents found on another's connection is left out, and a row that names its checks says none of its words.
- A search reads what the answer shows: it finds no word that is hidden or redacted.
- What a page of a window reported is not given, its alerts among it. The name of a sign-in that several connections share is not given.
- Every answer says which connections were looked at, and what was not: an empty list says nothing of anything else.
- A page is 50 rows, 200 at most, cut to the size you set for a reply and counted.

## What this cannot promise

- A name is shown as you see it. If you put a secret in a resource name, a connection name or a namespace, an agent that may read it sees it.
- An event message of a resource that the agent may read is the cluster's own text. Omniview removes credentials that it can recognise, and a secret of no known shape stays.
- Whether a check fires can depend on an object or a metric that the agent may not read.
- A plugin page runs in the same window as Omniview's own code. A hostile plugin can send a false record, or stop the record from being updated. It cannot make any call of an agent succeed that would fail without the record.
- Current values and events shown to an agent can be up to 15 seconds old.

## For plugin authors

There is nothing to implement, and Omniview sends a plugin nothing for this. What your plugin already declares decides what an agent sees.

- **Hide a type's values.** Set `AgentValues` to hidden on the resource type, or mark its history sensitive and leave `AgentValues` unset. Agents then get the address of an object and nothing else of it. A type that Omniview holds no declaration of is treated the same way.
- **Titles, breadcrumbs, labels and part names** of your pages are shown to agents that may read the connection. Do not put values of a resource in them. Where your plugin's agent content is off, an agent gets neither the title, the breadcrumbs, the names of your signals, the titles of your checks, or the reason and message of your events. The names and labels of resources stay.
- **Check titles** are shown, so keep them static. Finding sentences and evidence are not.
- **Signals** come from the providers that your plugin or the person has bound, as your pages read them. For agents, the signals of one object (their list, their values and the events) are read at most once in each 15-second step of the clock, whether a read is answered, refused, fails or does not end in time. A call that the agent cancels does not count, and neither does a read that passes a limit of Omniview. Agents with other permissions are read for apart. One case differs: where your plugin fails the list of its signals and another source serves the resource too, your plugin is asked for the list twice in the step.
- **A custom page** has no subject. An agent is told your plugin, the title and breadcrumbs, the connection, the scope, the bottom panel, and the row or node that the page says it has in focus.
- Ids, scope values and type names that hold control characters or look like credentials are never shown rewritten. The subject that holds one is left out.
