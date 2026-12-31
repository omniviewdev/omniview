import { graphLenses, type GraphLens } from '@omniviewdev/runtime/api';

/** The frames and folds of ownership, with every relationship in the ranks. Around one object most relationships are not of ownership. Left out of the ranks, they would join cards of one column, and their lines would have to go round the others. */
export const AROUND: GraphLens = {
  ...graphLenses.ownership,
  spine: ['hierarchy', 'flow', 'reference', 'placement'],
};

/** A graph of a page's own object is of one object, and says its shape in ranks: it draws no frame of a scope, a network or an owner. */
export const OF_OBJECT: GraphLens = { ...AROUND, groupBy: [] };
