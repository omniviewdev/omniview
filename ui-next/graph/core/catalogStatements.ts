// Keep these queries independent of the answer reader. The history double needs to identify
// catalog requests while a test is still constructing the runtime API that supplies the reader.

/** The statement that reads which kinds carry which label keys. */
export const CARRIERS_STATEMENT = 'CALL graph.catalog({facet: \'labelKeys\'}) YIELD kind, label, count RETURN kind, label, count';

/** The statement that reads how kinds are joined, with the sense each relationship reads in. */
export const JOINS_STATEMENT = 'CALL graph.catalog({facet: \'edgeTypes\', sense: true}) YIELD type, src_kind, dst_kind, inverse, count, exact RETURN type, src_kind, dst_kind, inverse, count, exact';
