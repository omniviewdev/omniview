import type { AccessRoute, ResourceAddress } from '../resource/v2/reference';

// What the helpers of this folder read of the hub's answers (`graphquery`, whose classes are generated in `bindings/`), written as plain data. A window holds the answer as decoded JSON, not as the generated classes: an enum is its string, a list is never changed
// by the reader, and a field the hub leaves out is absent. Each type here is the part of the model that one helper reads, so that the generated classes, the types a window declares of the same answers and a plain object in a test all satisfy it. `read.test.ts`
// checks at compile time that the generated classes do.

/** How a resource's name stands now: `live` (the same object holds it), `historical` (another object holds it) or `removed`. The values of the hub's `NodeState`. */
export type ReadNodeState = 'live' | 'historical' | 'removed';

/** Why a version ended. A version that is still current has none. The values of the hub's `EndReason`. */
export type ReadEndReason = '' | 'changed' | 'removed' | 'recreated' | 'absent';

/** What the host records of the labels and the facts of a type: `sensitive` records none of either. The values of a recorded type's `details`. */
export type ReadDetails = 'recorded' | 'undeclared' | 'sensitive';

/** The reference of a resource: its address and, when the history knows it, the incarnation. */
export type ReadReference = {
  readonly address: ResourceAddress;
  readonly incarnation?: string | null;
};

/** A resource of an answer: the plugin, the route of its connection, the key of its address, and its reference. A stub, which stands for a resource the caller may not read, has no reference. */
export type ReadResource = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly reference?: ReadReference | null;
  readonly addressKey: string;
};

/** One resource of a neighbourhood. `stub` is set on a node that stands for a resource the caller may not read: it names a plugin and a type and no resource. */
export type ReadNode<Resource extends ReadResource = ReadResource> = {
  readonly resource: Resource;
  /** Signed: negative for what is reached by following relationships up, positive down. */
  readonly depth: number;
  /** The model's enum also has a zero value, `''`, which the hub never sends: a node with it is read as one that is not live. */
  readonly state: ReadNodeState | '';
  readonly unresolved: boolean;
  readonly stub?: { readonly plugin: string; readonly type: string } | null;
  /** Only the facts the request named. A missing fact has no entry. */
  readonly attributes?: Readonly<Record<string, unknown>>;
  /** The relationships that begin at the resource by a key that nothing the host knows holds. Set only in a current read that follows keys, and only where that is known. */
  readonly unanswered?: readonly string[];
  /** The open findings on a live resource: how many, and the highest step of the severity scale. The hub adds it only to a current read by the person's own window, and says no identity or evidence. */
  readonly findings?: { readonly count: number; readonly severity: string } | null;
};

/** A relationship between two nodes of a neighbourhood: `source` and `target` index its `nodes`, and it reads from the first to the second. */
export type ReadEdge = {
  readonly source: number;
  readonly target: number;
  readonly type: string;
  readonly label?: string;
  readonly from: string;
  readonly to: string;
  /** How the relationship was stored. The hub has already swapped the ends of an inverse relationship. */
  readonly sense?: 'forward' | 'inverse' | 'symmetric' | '';
  readonly origin?: 'stored' | 'keys' | 'live' | '';
  /** The rule and keys behind a link. A withheld key value is empty. */
  readonly via?: {
    readonly kind: string;
    readonly value: string;
    readonly rule: string;
    readonly strength: string;
    readonly with?: { readonly kind: string; readonly value: string } | null;
  } | null;
  readonly conflict?: boolean;
  /** Facts of the relationship itself. They can distinguish edges with the same ends and type. */
  readonly attributes?: Readonly<Record<string, unknown>>;
};

/** A population: the resources of one type in one scope, which a read says it could not observe. */
export type ReadPopulation = { readonly type: string; readonly scope: string };

/** The resources around one resource and the relationships between them. The first node is the resource that was asked about. */
export type ReadNeighbourhood<Resource extends ReadResource = ReadResource> = {
  readonly nodes: readonly ReadNode<Resource>[];
  readonly edges: readonly ReadEdge[];
  readonly coverage: {
    readonly unobserved: readonly ReadPopulation[];
    /** The types of which the host knows every resource of a connection, for the connections of what has something `unanswered`. */
    readonly listed?: ReadonlyArray<{
      readonly plugin: string;
      readonly connection: string;
      readonly types: readonly string[];
    }>;
  };
  readonly truncation: { readonly truncated: boolean; readonly causes: readonly string[] };
  /** The instant the answer is complete up to, empty or absent when the history cannot say. */
  readonly settled?: string;
};

/** A change in a page of changes: when the host noticed it and, when it noticed it only after a gap, where the gap starts. */
export type ReadChange = { readonly at: string; readonly atGap: string };

/** A page of changes, things and links apart. */
export type ReadChanges = {
  readonly nodes: readonly ReadChange[];
  readonly edges: readonly ReadChange[];
  readonly truncation: { readonly causes: readonly string[] };
  readonly settled?: string;
};

/** One version of a resource, as the history recorded it. */
export type ReadVersion = {
  /** When the host noticed the version begin, and the start of the gap it began in, empty when the host saw it begin. */
  readonly from: string;
  readonly fromGap: string;
  /** Empty while the version is current, and then so is `toGap`. */
  readonly to: string;
  readonly toGap: string;
  readonly incarnation: string;
  /** The labels whose values the history holds. */
  readonly labels: { readonly [key: string]: string | undefined };
  /** The keys of the labels the resource carried and whose values the history does not hold. */
  readonly withheldLabels: readonly string[];
  /** The projection the host chose to record: a JSON object, or null for none. */
  readonly attributes: unknown;
  readonly endReason: ReadEndReason;
  readonly sourceRevision: string;
  readonly eventTime: string;
  readonly endEventTime: string;
};

/** An interval in which a population was not observed. */
export type ReadGap = { readonly from: string; readonly to: string };

/** What a coverage read says of the populations it was asked about. */
export type ReadCoverageResult = {
  readonly populations: readonly { readonly gaps: readonly ReadGap[] }[];
};
