---
'@omniviewdev/runtime': patch
---

What a plugin asks of another plugin's connections is held pair by pair: `requires.connections` may be written as `grants`, and an operation of one grant never reaches a type of another. A required connection is granted whole or the plugin does not start; an optional one loses only the pairs the owner does not export. A lent read of a type that the owner does not offer says so, beside `not_lent`.
