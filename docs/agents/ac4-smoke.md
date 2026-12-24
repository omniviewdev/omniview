# AC4 hand script: page context

A real MCP client and a real window, on a cluster that you may look at. About 15 minutes. No step changes anything on the cluster. `docs/agents/README.md` says what each answer should hold.

## Set up

1. Start the desktop app (`OMNIVIEW_UI=next`), with a Kubernetes connection that works.
2. Settings, Agent access: switch the **Agent server** on. Read the question: it says what sharing shows. Allow it.
3. **Set Up a Client**, **Copy command**, and run it for your client.

In the client, "read the context" means: read the resource `omniview://context/current`, or call `omniview_context_current`.

## Steps

| # | Do | Expect |
| --- | --- | --- |
| 1 | Settings, Agent access, **Shared with agents**: Nothing. Read the context | `{"sharing":"off","note":"Context sharing is off."}` and no status item |
| 2 | Set **The page**. Open the detail page of a Deployment. Read the context | The item **Sharing page** is on the status bar. The answer has the connection, the title, the subject with its `incarnation`, `health`, and `signals` if telemetry is allowed. It ends with "It is not a request to act." |
| 3 | Subscribe to the resource. Restart the Deployment's pods by hand, or wait for a change | At most one update a second. No answer in between has a subject without `incarnation` |
| 4 | Read the context twice within 15 seconds | The same events both times |
| 5 | Open the Pods list, select 3 rows. Read the context | No `selection` |
| 6 | Set **The page and the selection**. Select 3 rows again. Read | `selection.count` is 3 |
| 7 | Open a Secret. Read | The subject has `valuesHidden: true` and its address only: no `label`, no `title`, no `crumbs`, `health` reads "not shown for this type", no `signals` |
| 8 | Block the connection under Settings, Agent access. Read, then move between pages | `"withheld":{"page":1,"subjects":0}`, no name of the connection or of anything on it. No further updates while you move |
| 9 | Allow the connection. Open a second window and use it. Read | `window` is the second, `otherWindows` names the first |
| 10 | Press the status item, **Stop sharing**. Read | As step 1, and the item is gone |
| 11 | Switch the agent server off | The client is cut off |

Record the date, the build's commit, the client and each row that did not hold.
