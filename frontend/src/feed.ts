import { fetchRecommendations, type RecommendationRequest, type RecommendationResponse } from "./recommendations.js";

export type FeedState =
  | { status: "loading" }
  | { status: "ready"; response: RecommendationResponse }
  | { status: "empty"; response: RecommendationResponse }
  | { status: "error" };

type LoadRecommendations = (
  request: RecommendationRequest,
  signal: AbortSignal,
) => Promise<RecommendationResponse>;

// One controller per feed. A new load supersedes the previous one, even if
// the transport ignores cancellation. Cancel on component cleanup.
export class FeedController {
  private active?: AbortController;

  constructor(
    private readonly fetchFeed: LoadRecommendations = fetchRecommendations,
    private readonly timeoutMs = 5000,
  ) {
    if (!Number.isInteger(timeoutMs) || timeoutMs < 1 || timeoutMs > 2147483647) {
      throw new RangeError("Invalid feed timeout");
    }
  }

  cancel(): void {
    const previous = this.active;
    this.active = undefined;
    previous?.abort();
  }

  private async fetchWithDeadline(request: RecommendationRequest, current: AbortController): Promise<RecommendationResponse> {
    const { signal } = current;
    let onAbort = () => {};
    const timer = setTimeout(() => {
      current.abort(new DOMException("Recommendation request timed out", "TimeoutError"));
    }, this.timeoutMs);
    try {
      // Settle the feed even if an injected transport ignores the signal.
      // Attach both handlers so late transport failures are observed.
      return await new Promise<RecommendationResponse>((resolve, reject) => {
        onAbort = () => reject(signal.reason);
        signal.addEventListener("abort", onAbort, { once: true });
        signal.throwIfAborted();
        this.fetchFeed(request, signal).then(resolve, reject);
      });
    } finally {
      clearTimeout(timer);
      signal.removeEventListener("abort", onAbort);
    }
  }

  async load(request: RecommendationRequest, publish: (state: FeedState) => void): Promise<void> {
    const previous = this.active;
    const current = new AbortController();
    this.active = current;
    try {
      previous?.abort();
      if (this.active !== current) return;
      publish({ status: "loading" });
      if (this.active !== current) return;
      let state: FeedState;
      try {
        const response = await this.fetchWithDeadline(request, current);
        state = response.items.length === 0
          ? { status: "empty", response }
          : { status: "ready", response };
      } catch {
        // Never expose raw network or server errors in the UI.
        state = { status: "error" };
      }
      if (this.active === current) publish(state);
    } finally {
      if (this.active === current) this.active = undefined;
    }
  }
}
