# L8 proof: acting on linked resources

What L8 gives: a question before a destructive run or a delete names the resources that strong key links join to the target, a linked resource's row on a resource page offers that resource's actions, and the AWS plugin has actions for its instances and volumes.

## Proven by tests

| What | Test |
| --- | --- |
| Asked of the estate's EBS volume, the question's read names its PersistentVolume; asked of the PersistentVolume, it names the volume. The names, bodies and key declarations are the estate's, read by the host's own ingest. The claim is listed by one plugin of the test rig and the volume by a second. | `TestDeletingAVolumeOfTheEstateNamesItsClaimAndDeletingTheClaimNamesTheVolume` (`backend/pkg/plugin/resource`) |
| The question of a deletion holds what that read says, beside the dependents' count. | `TestDeleteReviewHoldsTheLinksOfItsTarget` (`backend/pkg/plugin/resource`) |
| The AWS plugin declares one destructive delete, of an available volume only, says what is lost, dry runs it first, deletes nothing when the dry run is refused or the volume is in use, sends a deletion with no clear answer once, and makes no call for another incarnation. | `pkg/plugin/resource/volume_actions_test.go` in `omniview-plugin-aws` |
| Links that could not be read are said to be not checked, and never hold back the question or the dependents' count. | `TestARefusedLinkReadIsNotChecked` (`backend/pkg/plugin/resource`), `TestASlowLinkReadKeepsTheCount` (`backend/pkg/actions`) |
| A row offers actions only on a strong link or on a declared reference that names one incarnation. | `ui-next/plugins/host/relationships/LinkedActions.test.tsx` |
| A power action of the AWS plugin is one dry run and one write, and a refused dry run makes no write. | `pkg/plugin/resource/power_actions_test.go` in `omniview-plugin-aws` |

## By hand

**It has not been run**, on floci or on a cluster. It needs a dev build, the Kubernetes and AWS plugins, an EKS cluster whose nodes are EC2 instances that may be rebooted, a connection to both, and a person at the consent window. floci gives no cluster whose nodes link to its instances.

| # | Do | Expect |
| --- | --- | --- |
| 1 | Open a Node's page, then its Relationships. | The EC2 instance is listed, from the AWS connection. |
| 2 | Open the menu of the instance's row and choose Reboot. | The consent window names the instance. Approving reboots it. Declining changes nothing. |
| 3 | Delete a disposable EBS volume that a PersistentVolume names, and decline. The volume must be `available`: no Pod uses its claim. | The question names the PersistentVolume. |
| 4 | Delete that PersistentVolume, and decline. | The question names the volume. |

## Limits

- The live walk reads only the plugins that answer within 5 s.
- A neighbourhood of more than 250 resources may be cut, and the question then says that only a part was read.
- Links are followed one hop.
- A resource that a weak or a conflicted link joins, or one the person cannot read, gets no action.
