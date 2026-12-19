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

  constructor(private readonly fetchFeed: LoadRecommendations = fetchRecommendations) {}

  cancel(): void {
    const previous = this.active;
    this.active = undefined;
    previous?.abort();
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
        const response = await this.fetchFeed(request, current.signal);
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
