# What a later version may add to a view file

Omniview 0.37 is the first release that reads view files (`omniview.view/v1`, the contract's `host/view-document@1`), and an installed 0.37 keeps reading them as it does now. So this is fixed: **a view file from the future loses only the section that the host cannot read.**

## What a host does with what it does not know

| In the file | What happens |
| --- | --- |
| A kind of section, or a member, a cell, a unit or a role in a `facts`, `meters`, `table`, `tags` or `fields` section | That section is left out and the rest of the file is drawn. The plugin's page says what was not known, with "The section is left out." |

The whole file is refused, and the host draws its own Overview, where:

- anything is unknown in the `identity` or the `conditions` section: what a later version means there may change what is said of the whole object, and a person must not be shown less of what is wrong than the author asked for;
- the view itself has an unknown member, or is of another kind than `detail`;
- no section would be left;
- the file has a fault outside the sections that are left out. A section with a word of a later version is left out with all that is wrong in it; a broken section that has no such word is not guessed at;
- the file is not YAML, is not `omniview.view/v1`, or is over a bound.

The faults are listed on the plugin's page, each with its line and what to write: the first 64 of a plugin, and one line that counts the rest.

## What an author does

- To the author every unknown word is an error: `ov view check`, `ov plugin check` and `ov plugin pack` report it. Write what the `ov` you have knows.
- A section that uses a later version's words is not seen on an older Omniview. Where it must be seen, name the first release that reads them as `min_ide_version` in `plugin.yaml`. An older host then refuses to install or start the plugin, and says which Omniview it needs.

## For who changes the format

Within `omniview.view/v1`, add only inside the sections that can be left out. A new member of the view itself, or of `identity` or `conditions`, costs every older host the whole file, so it needs the same thought as a break. A break is a new major ([the contract](README.md)).
