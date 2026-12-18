export interface RecommendationRequest {
  interests?: readonly string[];
  limit?: number;
}

export interface ScoreBreakdown {
  interest: number;
  popularity: number;
  freshness: number;
}

export interface Recommendation {
  id: string;
  title: string;
  score: number;
  breakdown: ScoreBreakdown;
}

export interface RecommendationResponse {
  strategy: string;
  items: Recommendation[];
}

export class RecommendationHTTPError extends Error {
  constructor(readonly status: number) {
    super(`Recommendation request failed (HTTP ${status})`);
    this.name = "RecommendationHTTPError";
  }
}

export class RecommendationProtocolError extends Error {
  constructor() {
    super("Invalid recommendation response");
    this.name = "RecommendationProtocolError";
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isText(value: unknown): value is string {
  return typeof value === "string" && value.trim().length > 0;
}

function isPoints(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 && value <= 100;
}

function isRecommendation(value: unknown): value is Recommendation {
  if (!isRecord(value) || !isRecord(value.breakdown)) return false;
  const { interest, popularity, freshness } = value.breakdown;
  return isText(value.id) && isText(value.title) && isPoints(value.score)
    && isPoints(interest) && isPoints(popularity) && isPoints(freshness);
}

function isResponse(value: unknown): value is RecommendationResponse {
  return isRecord(value) && isText(value.strategy) && Array.isArray(value.items)
    && value.items.length <= 50 && value.items.every(isRecommendation)
    && new Set(value.items.map((item) => item.id)).size === value.items.length;
}

// Use a relative URL so the future UI can share the API origin via a local proxy.
// Callers own cancellation; no hidden retries or user identifiers are added.
export async function fetchRecommendations(
  request: RecommendationRequest,
  signal?: AbortSignal,
  fetcher: typeof fetch = globalThis.fetch,
): Promise<RecommendationResponse> {
  const response = await fetcher("/v1/recommendations", {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    credentials: "omit",
    redirect: "error",
    body: JSON.stringify({ interests: request.interests, limit: request.limit }),
    signal,
  });
  if (!response.ok) throw new RecommendationHTTPError(response.status);
  const mediaType = response.headers.get("content-type")?.split(";")[0]?.trim().toLowerCase();
  if (mediaType !== "application/json") throw new RecommendationProtocolError();
  let body: unknown;
  try {
    body = await response.json();
  } catch (error) {
    if (error instanceof SyntaxError) throw new RecommendationProtocolError();
    throw error;
  }
  if (!isResponse(body)) throw new RecommendationProtocolError();
  return body;
}
