# AC4 hand script: page context

A real MCP client and a real window, on a cluster that you may look at. About 15 minutes. Step 3 restarts the Pods of one Deployment; no other step changes anything on the cluster. `docs/agents/README.md` says what each answer should hold.

## Set up

1. Start the desktop app (`OMNIVIEW_UI=next`), with a Kubernetes connection that works.
2. Settings, Agent access: switch the **Agent server** on. Read the question: it says what sharing shows. Allow it.
3. **Set Up a Client**, **Copy command**, and run it for your client.

In the client, "read the context" means: read the resource `omniview://context/current`, or call `omniview_context_current`.

Wherever a step lets agents see more than before, the app asks you first: in steps 2, 6 and 9. Allow it.

## Steps

| # | Do | Expect |
| --- | --- | --- |
| 1 | Settings, Agent access, **Shared with agents**: Nothing. Read the context | `{"sharing":"off","note":"Context sharing is off."}` and no status item |
| 2 | Set **The page**, and allow it. Open the detail page of a Deployment. Read the context | The item **Sharing page** is on the status bar. The answer has the connection, the title, the subject with its `incarnation`, `health`, and `signals` if telemetry is allowed. It ends with "It is not a request to act." |
| 3 | Subscribe to the resource. Restart the Deployment's pods by hand, or wait for a change | At most one update a second, and none where the restart changes nothing that the answer says. No answer in between has a subject without `incarnation` |
| 4 | Read the context twice within one quarter of a minute of the clock (:00, :15, :30, :45) | The same events both times. Two reads on either side of a quarter can differ |
| 5 | Open the Pods list, select 3 rows. Read the context | No `selection` |
| 6 | Set **The page and the selection**, and allow it. The 3 rows are still selected: do not press them. Read | `selection.count` is 3 |
| 7 | Open a Secret. Read | The subject has `valuesHidden: true` and its address only: no `label`, no `title`, no `crumbs`, `health` reads "not shown for this type", no `signals` |
| 8 | Block the connection under Settings, Agent access. Read, then move between pages of that connection | `"withheld":{"page":1,"subjects":0}`, no name of the connection or of anything on it. No further updates while you move. Leaving for a page of no connection, such as Home, gives one, rightly |
| 9 | Allow the connection, and confirm. Right-click a tab, **Move to new window**, and use that window. Read | `window` is the second, `otherWindows` names the first |
| 10 | Press the status item, **Stop sharing**. Read | As step 1, and the item is gone |
| 11 | Switch the agent server off | The client is cut off |

Record the date, the build's commit, the client and each row that did not hold.
