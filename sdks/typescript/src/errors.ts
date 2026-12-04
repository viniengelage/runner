/** An error answered by the runner's API. */
export class RunnerError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = 'RunnerError';
  }
}

/**
 * Throw from a handler when retrying cannot help (invalid payload, record
 * deleted). The handler answers 422 and the runner fails the job for good.
 */
export class PermanentError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'PermanentError';
  }
}

/**
 * Throw from a handler to ask for a retry after a given time (a provider said
 * "come back in 30s"). The handler answers 503 with Retry-After.
 */
export class RetryLaterError extends Error {
  constructor(
    readonly afterSeconds: number,
    message = `retry in ${afterSeconds}s`,
  ) {
    super(message);
    this.name = 'RetryLaterError';
  }
}
