# PostgreSQL

The elephant logo, Slonik. Id `postgresql`; drawn for the kind of credential that is a PostgreSQL login.

## Source

- Artwork: https://wiki.postgresql.org/wiki/Logo, "Single-color elephant", SVG, as downloaded on 2026-12-09 and not edited:
  - `PostgreSQL_logo.1color_blue.svg`, sha256 `ecb961c8aa4a3c70a1ebdcc538992c13c3874aec00baa5598e0421f3d632f6c0` (from https://wiki.postgresql.org/images/9/90/PostgreSQL_logo.1color_blue.svg), for a light surface.
  - `PostgreSQL_logo.1color_white.svg`, sha256 `485f67262d0ed5938878e84fa36b55d2a8683b7acdd0344f9211d71f8e0b7eff` (from https://wiki.postgresql.org/images/7/72/PostgreSQL_logo.1color_white.svg), for a dark surface.
- The three-colour version is not used: the project offers it too, but a one-colour version "blue (on lighter backgrounds) or white (on sufficiently dark backgrounds)" is what the Identity Guidelines ask for on a surface of one colour.
- Files are in `packages/kit/src/components/BrandMark/artwork/`.

## Guideline

- Trademark Policy (last updated November 20, 2024): https://www.postgresql.org/about/policies/trademarks/
- Identity Guidelines: https://wiki.postgresql.org/wiki/Identity_Guidelines
- Owner: the PostgreSQL Community Association of Canada. Contact for questions or approval: board@lists.postgres.ca.

## Rules followed

- "The marks should not be modified in any way without prior approval": the files are the owner's, byte for byte, and are drawn by an `<img>` of them; nothing recolours, crops, masks, outlines or animates them. A test holds the sha256.
- "The Elephant Logo (Slonik) must appear in one of the forms below": the one-colour blue and one-colour white versions of the project's own page.
- The owner's white version is published with its own blue field (a white elephant on a blue square, in the SVG and in the PNG alike) and is drawn as it is: the field is part of the artwork, so it is not removed. The blue version has none.
- Blue on light surfaces, white on dark: the version follows the theme's colour scheme (`BrandMark.module.css`; a test holds the list of light themes to the themes of the kit).
- "They should not be presented with other trademarks or logos": the mark is alone in its box, and `BrandMark` has no way to place it over or beside another mark. The Credentials page draws it in the tile of the kind; the plugin's own mark is a separate cell of the row.
- Fair use that needs no approval: a statement that software "runs on, with" PostgreSQL. The mark is drawn only for a kind of credential for a PostgreSQL login, a credential for software that works with PostgreSQL, beside the kind's name; never for another database, and never as Omniview's own mark, in a product or business name, or in a domain.
- No implied affiliation: it is decoration (hidden from assistive technology), 16 px (20 px in a card), a secondary mark beside the kind's name.
- The attribution line is in `packages/kit/NOTICE`: "Postgres, PostgreSQL and the Slonik Logo are trademarks or registered trademarks of the PostgreSQL Community Association of Canada, and used with their permission."

## Open points for the owner

- The policy says to follow the mark with ® "wherever practicable"; at 16 px it is not, and the attribution is in NOTICE only, not on a screen.
- The policy lists no use of the logo by name among the fair uses; it reads as allowing the logo in its published forms for software that works with PostgreSQL. If that reading is not sure enough, ask the board.
- The wiki file page names no copyright licence for the artwork (its "Licence" field reads "?"); the use rests on the trademark policy.
- The Identity Guidelines say a turtle logo is used in place of the elephant in Japan. The kit has no locale and draws the elephant everywhere.
