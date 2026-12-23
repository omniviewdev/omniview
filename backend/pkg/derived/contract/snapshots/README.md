# Visual pack contract

`sdk-visuals@1.json` is one surface of the SDK contract index (`schema/contract/index/v1.json`). Plugins produce `omniview.visuals/v1` packs. The SDK's `pkg/visuals` owns the strict decoder, so the snapshot reflects its `visuals.Document` and nested wire types. Dotted `json:` paths omit array indices and opaque provenance.

From the host root, run the drift test without the update variable to check the committed snapshot. To record reviewed additions:

```sh
GOWORK=off GOTOOLCHAIN=local OMNIVIEW_UPDATE_VISUAL_CONTRACT=1 go test ./backend/pkg/derived -run '^TestVisualPackContract$' -count=1
```

The first generation compares the pre-graph document with the full pack. Subsequent updates preserve each `since`, bump the revision once per batch of additions and reject removals or renames. Commit the generated diff; never delete or hand-edit the history.
