---
'@omniviewdev/runtime': minor
---

The runtime exports the helpers that the host's Graph page draws with, in `@omniviewdev/runtime/ui/v2` for a plugin and in `@omniviewdev/runtime/api` for the host, so that a plugin's pages draw the same graph with the same code and the page and the plugin keep one copy.

- The scene of a neighbourhood as the kit's canvas draws it: `sceneOf`, `ghostOf`, `withGhost`, `hueOf`, `visualOf`, `idOfEdge` and the types `Scene`, `SceneNode`, `SceneEdge`, `SceneGhost`, `SceneKindFacet`, `SceneRelationshipFacet`, `SceneOptions`, `SceneWords` and `NamedResource`. A node that is a stub is not in the scene, and neither is a relationship that reaches it.
- The rows and the comparisons of the versions of one resource as the kit's list and diff draw them: `versionRowsOf`, `versionDetailOf`, `versionsCompare`, `defaultVersionRow`, `instantOfVersionRow`, `gapSpansOf`, `notedGroups`, `recordedOfVersion`, `versionAt` and the types `VersionRows`, `VersionRowEntry`, `VersionEntry`, `RemovalEntry`, `VersionCause`, `VersionCompare`, `VersionDetail`, `VersionWords`, `RecordedVersion`, `RecordedFact` and `RecordedWhen`.
- What a read made again does with what a page holds: `sameNeighbourhood`, `membersOf`, `axisChangesOf`, `joinTail`, `joinVersions` and `settledMillis`, which is the instant an answer is complete up to, in milliseconds since 1970.

Each helper is pure and reads the hub's answers as plain data. The `Read*` types name what it reads, and the classes the hub's model generates satisfy them. No helper says a word: the caller gives its own (`SceneWords` for a scene, `VersionWords` for the rows and the comparisons), so that the host and each plugin keep their own.

`@omniviewdev/runtime/ui/v2` and `@omniviewdev/runtime/api` now import `@omniviewdev/kit`: the helpers return the kit's data types and read its time and diff functions. A plugin that imports these entries already has the kit. The kit is an ES module only, so the two entries have no CommonJS file any more (their `exports` name no `require`), as `@omniviewdev/runtime/ui/testing` never had one. A consumer that `require`s either one must import it.
