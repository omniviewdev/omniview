---
'@omniviewdev/runtime': patch
---

Omniview reads a plugin's view files (`capabilities: [views]`, `views.files`, format `omniview.view/v1`, plugin SDK v0.84.0). A file is read when the plugin starts, again after an update, and after an edit in a linked folder; it is withdrawn when the plugin stops, is turned off or is uninstalled. A file that is not taken is listed on the plugin's page with the file, the line, the place in it and what to write. A section that uses a word of a later version is left out and said there, and the rest of the file is drawn. A view of another plugin's type is not taken yet. The page of an object whose type the plugin draws no page for is drawn from the file.
