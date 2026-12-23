# V5 proof and smoke script

A hand run of schema pages and apply. **It has not been run.** It needs a dev build, a throwaway cluster and a person at the consent window.

## Set up

1. Create a kind cluster named `rm-v5-<pid>`. Use no other cluster.
2. Install two custom resource definitions: one with printer columns, one without. Create one object of each.
3. Add a second user that may not list custom resource definitions.
4. Start a dev build with the Kubernetes plugin, and connect to the cluster.

## Steps

| # | Do | Expect |
| --- | --- | --- |
| 1 | Open the Kubernetes sidebar, then Custom resources. Open both lists. | Both are listed. The first shows its printer columns. The second shows name, namespace and age. No row waits for a schema. |
| 2 | Open an object of each. | The overview shows status, conditions and one tree for each other top-level field. Raw is read-only. Long values end in `…`. |
| 3 | Edit the first object as a form. Review, Continue, approve. | Read-only fields are not offered. The review lists only the field you changed. The consent window lists the change. History shows the run of `omniview/resource.apply.v1`. |
| 4 | Change the object with `kubectl`, then edit a stale copy as YAML. | The review or the run says the object changed. The draft is kept. |
| 5 | On a server older than 1.18, press Review. | "The server has not checked this change." |
| 6 | Open a Deployment's editor tab, change replicas, Save. Then do it again and decline. | The consent window asks with the change list. Approving changes the Deployment. Declining says "Not approved" and keeps the draft. |
| 7 | Open an action with parameters, such as Scale. | The dialog draws the form, and Preview works. |
| 8 | Connect as the second user and open a custom resource list. | No columns from the definitions. The host's list gives no reason for that; note whether anything else on screen does. |
| 9 | Delete the cluster `rm-v5-<pid>`, and no other. | |

Record which steps were not run, and why.
