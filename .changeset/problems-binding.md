---
'@omniviewdev/runtime': minor
---

`useBinding` reads `{ source: 'problems', filter?, limit? }`: the rows that a search of the Problems list answers, told again when the list changes. A plugin's page reads the problems of its own plugin only. `@omniviewdev/runtime/ui/v2` exports `ProblemsBinding`, `ProblemsAnswer`, `ProblemRow` and `ProblemSubject`. A host that predates it refuses the source.
