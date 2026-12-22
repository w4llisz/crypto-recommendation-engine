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

const MAX_RESPONSE_BYTES = 256 * 1024;

async function readBoundedJSON(response: Response, signal?: AbortSignal): Promise<unknown> {
  if (!response.body) throw new RecommendationProtocolError();
  const reader = response.body.getReader();
  let complete = false;
  try {
    const bytes = new Uint8Array(MAX_RESPONSE_BYTES);
    let length = 0;
    while (true) {
      signal?.throwIfAborted();
      const { done, value } = await reader.read();
      signal?.throwIfAborted();
      if (done) {
        complete = true;
        break;
      }
      // Count actual decoded body bytes, not the untrusted Content-Length header.
      if (value.byteLength > bytes.length - length) throw new RecommendationProtocolError();
      bytes.set(value, length);
      length += value.byteLength;
    }
    try {
      return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes.subarray(0, length)));
    } catch {
      throw new RecommendationProtocolError();
    }
  } finally {
    // Cleanup is best effort; a slow cancellation must not delay the error.
    if (!complete) void reader.cancel().catch(() => {});
    reader.releaseLock();
  }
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
  if (!response.ok) {
    void response.body?.cancel().catch(() => {});
    throw new RecommendationHTTPError(response.status);
  }
  const mediaType = response.headers.get("content-type")?.split(";")[0]?.trim().toLowerCase();
  if (mediaType !== "application/json") {
    void response.body?.cancel().catch(() => {});
    throw new RecommendationProtocolError();
  }
  const body = await readBoundedJSON(response, signal);
  if (!isResponse(body)) throw new RecommendationProtocolError();
  return body;
}
