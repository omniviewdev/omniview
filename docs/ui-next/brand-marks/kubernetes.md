# Kubernetes

The Kubernetes icon (the ship's wheel in a blue heptagon), colour version. Id `kubernetes`; drawn for the built-in kinds of credential that are Kubernetes logins: a bearer token and a client certificate for a cluster.

## Source

- Artwork: https://github.com/cncf/artwork/tree/main/projects/kubernetes, "icon", "color", SVG, as downloaded on 2026-12-13 and not edited:
  - `kubernetes-icon-color.svg`, sha256 `ff5427cfeeff39e82834ab1b4fe3ed61fc08596225a17eed56adc04f7cc1f712` (from https://raw.githubusercontent.com/cncf/artwork/main/projects/kubernetes/icon/color/kubernetes-icon-color.svg).
- The owner also publishes black and white icons. They are not used: the colour icon (blue heptagon, white wheel) is the project's own mark, has its own colour, and reads on a light and a dark surface alike, so one file serves every theme.
- The horizontal and stacked logos carry the word and are not used: the icon alone is the mark of a tile.
- File is in `packages/kit/src/components/BrandMark/artwork/`.

## Guideline

- Kubernetes Branding Guidelines: https://github.com/kubernetes/kubernetes/blob/master/logo/usage_guidelines.md
- Linux Foundation Trademark Usage: https://www.linuxfoundation.org/legal/trademark-usage
- CNCF artwork licence note: https://github.com/cncf/artwork/blob/main/LICENSE.md
- Owner: The Linux Foundation. The guideline: "All artwork is made available under the Linux Foundation trademark usage guidelines": "Certain marks of The Linux Foundation have been created to enable you to communicate compatibility or interoperability of software or products. In addition to the requirement that any use of a mark to make an assertion of compatibility must, of course, be accurate, the use of these marks must avoid confusion regarding The Linux Foundation's association with the product. The use of the mark cannot imply that The Linux Foundation or its projects are sponsoring or endorsing the product." Modification is granted only "for non-commercial uses such as t-shirts and stickers".
- The Certified Kubernetes marks are a different, conformance-only set (https://github.com/cncf/artwork/tree/main/projects/kubernetes/certified-kubernetes). They are not used.

## Rules followed

- No modification: the file is the owner's, byte for byte, and is drawn by an `<img>` of it; nothing recolours, crops, masks, outlines or animates it. A test holds the sha256.
- An accurate assertion of compatibility: the mark is drawn only for a kind of credential that is for Kubernetes (`k8s.token`, `k8s.client-cert` in `ui-next/shell/credentials-page/core/brands.ts`), never for a generic bearer token or certificate, and never for a product that only runs on Kubernetes.
- No implied sponsorship or endorsement: it is decoration (hidden from assistive technology), 16 px (20 px in a card), the secondary mark beside the kind's name; it is never used as Omniview's own mark, in a product name or in a domain, and the plugin's own mark is a separate cell.
- Alone in its box: `BrandMark` has no way to place it over or beside another mark.
- Colour: the owner's colour version on every theme, never tinted. Its blue is `#326ce5`.
- The attribution is in `packages/kit/NOTICE`.

## Open points for the owner

- The guideline text above is quoted from the Kubernetes repository; the Linux Foundation page is general, and the "marks created to enable you to communicate compatibility" sentence is read as covering the Kubernetes icon, as the Kubernetes guideline itself says. If that reading is not sure enough, ask the Linux Foundation (https://www.linuxfoundation.org/legal/trademark-usage).
- The plugin-vocabulary guard (decision A13) refuses the word in the kit; the owner's exception for built-in credential kinds is held in `packages/kit/eslint/vocabulary.mjs` (`BRAND_MARK_ALLOWANCE`, `BRAND_KIND_ALLOWANCE`), for the files of the mark set and the page's mapping only, with a test that the word is refused everywhere else.
