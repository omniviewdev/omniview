# Visual pack contract

`sdk-visuals@1.json` is one surface of the SDK contract index (`schema/contract/index/v1.json`). Plugins produce `omniview.visuals/v1` packs. The host owns the strict decoder in `derived`, so the snapshot reflects its `packDocument` and nested wire types, not a second SDK definition. Dotted `json:` paths omit array indices and opaque provenance.

From the host root, run the drift test without the update variable to check the committed snapshot. To record reviewed additions:

```sh
GOWORK=off GOTOOLCHAIN=local OMNIVIEW_UPDATE_VISUAL_CONTRACT=1 go test ./backend/pkg/derived -run '^TestVisualPackContract$' -count=1
```

The first generation compares the pre-graph document with the full pack. Subsequent updates preserve each `since`, bump the revision once per batch of additions and reject removals or renames. Commit the generated diff; never delete or hand-edit the history.
