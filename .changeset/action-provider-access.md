---
'@omniviewdev/runtime': minor
---

**BREAKING for readers of `ActionAvailability.when` and `ActionAvailability.representation`.** Both become optional: the SDK omits them when an action declares only the provider arm, so a descriptor can now carry `provider` and no conditions. A plugin that reads them must check that they are present before it uses them (`availability.when ?? []`, `availability.representation !== undefined`). `ActionAvailability` also gains `provider?: ActionProviderAccess` (`{ operations }`). This is the repository's breaking form for 0.x: a minor, with this line and the migration above.

The arm is advisory. The host asks the plugin once when a person opens a menu, for the actions of that menu that declare it, and shows an item as disabled until the plugin says `allowed`. It can only disable an item or say why; the host's own checks, and a second question to the plugin at run time, decide every run. The client for the question (`accessActions`) is host only: it is not exported through `ui/v2`.

`AppError` gains `providerAccess?: AppErrorProviderAccess` (`{ reason?, denied, targets }`), set on a `FORBIDDEN` error when a plugin said that the person's credential does not allow the action. `detail` stays the host's own words; `reason` is the plugin's sentence, cleaned and at most 200 characters, to be shown as quoted data under the plugin's name. A plugin page that reads an error sees the new member and nothing else changes for it.

The surface snapshot `host/ui-runtime@2` moves to the next revision with the new names and members.
