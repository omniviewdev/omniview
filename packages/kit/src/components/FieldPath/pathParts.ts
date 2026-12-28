/** A dotted object path in the pieces that give way apart. Joined, with the key in its brackets, they are the path. */
export type FieldPathParts = {
  /** The containers above the key's holder, or above the leaf where there is no key, with their trailing dot. */
  readonly lead: string;
  /** The name that holds the key: `annotations` of `annotations[a/b]`. */
  readonly holder: string;
  readonly bracket: boolean;
  /** The key up to its last slash, with it. */
  readonly domain: string;
  readonly key: string;
  /** Between the key and the leaf, with both dots. */
  readonly mid: string;
  readonly leaf: string;
};

/** The last key in brackets is the one the path is about; a dot inside brackets separates nothing. */
export function parsePath(path: string): FieldPathParts {
  let depth = 0;
  let open = -1;
  let close = -1;
  let dotBefore = -1;
  let dot = -1;
  let opening = -1;
  for (let index = 0; index < path.length; index += 1) {
    const character = path[index];
    if (character === '[') {
      if (depth === 0) {
        opening = index;
      }

      depth += 1;
    } else if (character === ']' && depth > 0) {
      depth -= 1;
      if (depth === 0) {
        open = opening;
        close = index;
        dotBefore = dot;
      }
    } else if (character === '.' && depth === 0) {
      dot = index;
    }
  }

  if (open < 0) {
    return {
      lead: path.slice(0, dot + 1),
      holder: '',
      bracket: false,
      domain: '',
      key: '',
      mid: '',
      leaf: path.slice(dot + 1),
    };
  }

  const inside = path.slice(open + 1, close);
  const slash = inside.lastIndexOf('/') + 1;
  const after = path.slice(close + 1);
  const last = after.lastIndexOf('.') + 1;
  return {
    lead: path.slice(0, dotBefore + 1),
    holder: path.slice(dotBefore + 1, open),
    bracket: true,
    domain: inside.slice(0, slash),
    key: inside.slice(slash),
    mid: after.slice(0, last),
    leaf: after.slice(last),
  };
}

/** How wide a piece is drawn; `leaf` is the strong face. Absent: its characters, in a face of one column each. */
export type PieceWidth = (text: string, leaf?: boolean) => number;

const columns: PieceWidth = (text) => text.length;

/**
 * The pieces as they are drawn in `room` (in the unit of `width`): each gives way whole, to one ellipsis, in order (the containers, what
 * lies between the key and the leaf, the holder, the key's domain), then the key is cut at its end. The leaf is never cut here (the box
 * ellipsizes one that alone is too wide). One pass: nothing is asked again of what was drawn.
 */
export function fitPath(
  parts: FieldPathParts,
  room: number,
  width: PieceWidth = columns,
): FieldPathParts {
  let { lead, holder, domain, key, mid } = parts;
  const { bracket, leaf } = parts;
  const over = () =>
    width(lead) +
    width(holder) +
    (bracket ? width('[]') : 0) +
    width(domain) +
    width(key) +
    width(mid) +
    width(leaf, true) -
    room;

  if (over() > 0 && lead.length > 1) {
    lead = '…';
  }

  if (over() > 0 && mid.length > 2) {
    mid = '….';
  }

  if (over() > 0 && bracket && (holder.length > 1 || lead !== '')) {
    holder = holder === '' ? '' : '…';
    lead = holder === '' ? lead : '';
  }

  if (over() > 0 && domain.length > 2) {
    domain = '…/';
  }

  const excess = over();
  if (excess > 0 && key.length > 2) {
    // By characters (a pair of code units is never split), the longest start that fits with its ellipsis, one at the least.
    const characters = Array.from(key);
    const spare = width(key) - excess;
    let kept = 1;
    let most = characters.length - 1;
    while (kept < most) {
      const half = Math.ceil((kept + most) / 2);
      if (width(`${characters.slice(0, half).join('')}…`) <= spare) {
        kept = half;
      } else {
        most = half - 1;
      }
    }

    key = `${characters.slice(0, kept).join('')}…`;
  }

  return { lead, holder, bracket, domain, key, mid, leaf };
}
