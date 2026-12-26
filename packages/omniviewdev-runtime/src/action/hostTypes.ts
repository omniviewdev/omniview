import type { ActivityRecord, StartResourceActionRequest } from '../activity/types';
import type { AppError } from '../errors/types';
import type { AccessRoute, ActionRequest, ResourceReference, Value } from '../resource/v2/domain';

/** With no resource target, a nonempty route selects connection scope and an empty one selects plugin scope. */
export type HostActionRequest = ActionRequest | (
  Omit<ActionRequest, 'reference' | 'typeTarget'> & { reference?: never; typeTarget?: never }
);

type CatalogTracked = {
  /** Identifies the window's catalog observation, never authorizes the action. */
  readonly catalogToken?: string;
};

/** The object a person chose an item on, and by the name of a parameter the fact of it that the host fills there. Only a run on a borrowed connection takes one. */
export type ChosenObject = { readonly reference: ResourceReference; readonly fill: Readonly<Record<string, string>> };

export type HostStartResourceActionRequest = Omit<StartResourceActionRequest, 'request'> & { request: HostActionRequest; readonly chosen?: ChosenObject } & CatalogTracked;

export interface BulkActionRequest extends CatalogTracked {
  readonly requests: readonly ActionRequest[];
}

export interface RetryActionRequest extends CatalogTracked {
  readonly request: HostActionRequest;
  readonly retryOf: string;
}

export type HostActionBudgetRequest =
  | { readonly lane: 'unary' | 'stream'; readonly request: HostActionRequest }
  | { readonly lane: 'tracked'; readonly request: HostStartResourceActionRequest }
  | { readonly lane: 'bulk'; readonly request: BulkActionRequest }
  | { readonly lane: 'retry'; readonly request: RetryActionRequest };

export interface DeleteBatchTarget {
  readonly reference: ResourceReference;
}

export interface DeleteBatchRequest {
  readonly route: AccessRoute;
  readonly targets: readonly DeleteBatchTarget[];
}

export interface DeleteBatchWithdrawRequest {
  readonly token: string;
}

export type DeleteBatchOutcome = { readonly target: DeleteBatchTarget } & (
  | { readonly status: 'accepted'; readonly reference: ResourceReference }
  | { readonly status: 'failed' | 'uncertain' | 'skipped'; readonly error: AppError }
);

export interface DeleteBatchResult {
  readonly record: ActivityRecord;
  readonly outcomes: readonly DeleteBatchOutcome[];
}

export interface ConfirmExtensionCommandRequest {
  readonly point: string;
  readonly offer: string;
  readonly ownerGeneration: string;
  readonly contributorGeneration: string;
  readonly target: {
    readonly subject: string;
    readonly scopeKey: string;
    readonly connection?: string;
    readonly label?: string;
    /** The resource a menu of one is chosen on: the host reads it itself. */
    readonly resource?: { readonly plugin: string; readonly key: string };
  };
  readonly input: Readonly<Record<string, string | number | readonly string[]>>;
}

/** What the host answers for one action: its value, and the id of its record when the run goes on after the answer (a page's run of a streaming action). */
export type ActionAnswer = { readonly value: Value; readonly activityId?: string };

/** What the host asks before it runs a change (`actions.Question` in Go): the window draws it, and `id` is what the yes is sent back with. */
export type ActionQuestion = {
  readonly id: string;
  readonly title: string;
  readonly message?: string;
  readonly label: string;
  readonly destructive?: boolean;
  readonly typedName?: string;
  readonly dependents?: string;
  /** How many use what is deleted, where links that say so were read in time, and who. */
  readonly usedBy?: string;
  readonly usedByNames?: readonly string[] | null;
  /** What the host marks as a warning (a finalizer that blocks, another cluster): a yes given before the question does not stand against it. */
  readonly warning?: string;
  /** The host asks in a window of its own: this one draws nothing, and sends the question's id back at once. */
  readonly apart?: boolean;
  /** What the action is given that the title does not say: values the person did not enter. */
  readonly given?: readonly { readonly name: string; readonly value: string; readonly label?: string; readonly default?: boolean }[];
};

/** The person's yes to a run: `ask` puts the host's question to them, and `reviewed` says that the press that made the call was it already (the button of a form or of a review sheet). */
export type Approval = {
  readonly ask: (question: ActionQuestion) => Promise<boolean>;
  readonly reviewed?: boolean | undefined;
};
