---
'@omniviewdev/runtime': minor
---

The runtime exports the helpers that the host's Graph page draws with, in `@omniviewdev/runtime/ui/v2` for a plugin and in `@omniviewdev/runtime/api` for the host, so that a plugin's pages draw the same graph with the same code and the page and the plugin keep one copy.

- The scene of a neighbourhood as the kit's canvas draws it: `sceneOf`, `ghostOf`, `withGhost`, `hueOf`, `visualOf`, `idOfEdge` and the types `Scene`, `SceneNode`, `SceneEdge`, `SceneGhost`, `SceneKindFacet`, `SceneRelationshipFacet`, `SceneOptions`, `SceneWords` and `NamedResource`. A node that is a stub is absent from the scene, and so is a relationship that reaches it, unless the page supplies the stub words (`SceneWords.stub`).
- The rows and the comparisons of the versions of one resource as the kit's list and diff draw them: `versionRowsOf`, `versionDetailOf`, `versionsCompare`, `defaultVersionRow`, `instantOfVersionRow`, `gapSpansOf`, `notedGroups`, `recordedOfVersion`, `versionAt` and the types `VersionRows`, `VersionRowEntry`, `VersionEntry`, `RemovalEntry`, `VersionCause`, `VersionCompare`, `VersionDetail`, `VersionWords`, `RecordedVersion`, `RecordedFact` and `RecordedWhen`.
- What a read made again does with what a page holds: `sameNeighbourhood`, `membersOf`, `axisChangesOf`, `joinTail`, `joinVersions` and `settledMillis`, which is the instant an answer is complete up to, in milliseconds since 1970.

Each helper is pure and reads the hub's answers as plain data. The `Read*` types name what it reads, and the classes the hub's model generates satisfy them. No helper says a word: the caller gives its own (`SceneWords` for a scene, `VersionWords` for the rows and the comparisons), so that the host and each plugin keep their own.

The functions of the kit that a helper calls are the caller's too, as `kit` (`GraphKit`): `parseInstant` for `settledMillis`, `joinTail`, `joinVersions`, `versionAt`, `defaultVersionRow` and `versionRowsOf`, `diffRecords` for `versionRowsOf`, `versionDetailOf` and `versionsCompare`, and `justBefore` for `instantOfVersionRow`. A caller passes the kit's own, `{ parseInstant, justBefore, diffRecords }` from `@omniviewdev/kit`. The two entries name the kit's types and import nothing of the kit at run time, because the kit carries a stylesheet: they stay loadable without it, and keep their CommonJS files.
