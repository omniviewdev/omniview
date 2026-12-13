import type { ActivityRecord, StartResourceActionRequest } from '../activity/types';
import type { AppError } from '../errors/types';
import type { AccessRoute, ActionRequest, ResourceReference } from '../resource/v2/domain';

/** With no resource target, a nonempty route selects connection scope and an empty one selects plugin scope. */
export type HostActionRequest = ActionRequest | (
  Omit<ActionRequest, 'reference' | 'typeTarget'> & { reference?: never; typeTarget?: never }
);

export type HostStartResourceActionRequest = Omit<StartResourceActionRequest, 'request'> & { request: HostActionRequest };

export interface BulkActionRequest {
  readonly requests: readonly ActionRequest[];
}

export interface RetryActionRequest {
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
  readonly expectedRevision?: string;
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
  };
  readonly input: Readonly<Record<string, string | number | readonly string[]>>;
}
