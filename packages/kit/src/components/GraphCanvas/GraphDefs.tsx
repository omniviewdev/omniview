import styles from './GraphShapes.module.css';

export type GraphDefsProps = {
  /** The id the hatch pattern is given: a node last seen before a gap is filled with it (`GraphNodeShape`'s `hatchId`). Unique in the document. */
  readonly hatchId: string;
  /** The monochrome pictures of the scene, each with the id of the mask made from it (`GraphNodeShape`'s `maskId`). A picture is drawn through its own alpha, in the colour of the glyph. */
  readonly masks?: ReadonlyArray<readonly [src: string, id: string]> | undefined;
};

/**
 * What the shapes of a scene refer to by id, to be drawn once inside the svg they are in (or in a hidden svg beside them): the hatching of a node last seen before a gap, and a mask for each monochrome picture. The ids
 * are the caller's, since the document may hold several graphs.
 */
export function GraphDefs({ hatchId, masks = [] }: GraphDefsProps) {
  return (
    <defs>
      <pattern
        id={hatchId}
        width={5}
        height={5}
        patternUnits="userSpaceOnUse"
        patternTransform="rotate(45)"
      >
        <line className={styles.hatchLine} x1={0} y1={0} x2={0} y2={5} />
      </pattern>
      {masks.map(([src, id]) => (
        <mask
          key={id}
          id={id}
          maskUnits="userSpaceOnUse"
          x={-8}
          y={-8}
          width={16}
          height={16}
          mask-type="alpha"
        >
          {/* The mode a CSS mask asks in (KindTile.tsx, `Mask`): another one makes WebKit drop the picture the tiles have. */}
          <image
            crossOrigin="anonymous"
            href={src}
            x={-8}
            y={-8}
            width={16}
            height={16}
            preserveAspectRatio="xMidYMid meet"
          />
        </mask>
      ))}
    </defs>
  );
}
