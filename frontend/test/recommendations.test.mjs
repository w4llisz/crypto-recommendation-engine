import assert from "node:assert/strict";
import { test } from "node:test";
import {
  fetchRecommendations,
  RecommendationHTTPError,
  RecommendationProtocolError,
} from "../dist/recommendations.js";

const item = {
  id: "btc-basics",
  title: "Bitcoin: how transactions work",
  score: 91.5,
  breakdown: { interest: 60, popularity: 22.5, freshness: 9 },
};
const feed = { strategy: "weighted-v1", items: [item] };
const respond = (body) => async () => Response.json(body);

test("posts the typed request and preserves the ranking explanation", async () => {
  const controller = new AbortController();
  const result = await fetchRecommendations({ interests: ["bitcoin"], limit: 2 }, controller.signal,
    async (url, init) => {
      assert.equal(url, "/v1/recommendations");
      assert.equal(init.method, "POST");
      assert.equal(init.credentials, "omit");
      assert.equal(init.redirect, "error");
      assert.equal(init.headers["Content-Type"], "application/json");
      assert.equal(init.headers.Accept, "application/json");
      assert.equal(init.signal, controller.signal);
      assert.deepEqual(JSON.parse(init.body), { interests: ["bitcoin"], limit: 2 });
      return Response.json(feed);
    });
  assert.deepEqual(result, feed);
});

test("allows cold start and an empty catalog without inventing defaults", async () => {
  const empty = { strategy: "weighted-v1", items: [] };
  const result = await fetchRecommendations({}, undefined, async (_, init) => {
    assert.equal(init.body, "{}");
    return Response.json(empty);
  });
  assert.deepEqual(result, empty);
});

test("preserves HTTP status without exposing server error text", async () => {
  for (const status of [400, 413, 415, 503]) {
    await assert.rejects(
      fetchRecommendations({}, undefined, async () => new Response("internal details", { status })),
      (error) => error instanceof RecommendationHTTPError && error.status === status
        && !error.message.includes("internal details"),
    );
  }
});

test("rejects malformed JSON and unexpected media types", async () => {
  for (const response of [
    new Response("{", { headers: { "Content-Type": "application/json" } }),
    new Response(JSON.stringify(feed), { headers: { "Content-Type": "text/html" } }),
  ]) {
    await assert.rejects(fetchRecommendations({}, undefined, async () => response), RecommendationProtocolError);
  }
});

test("rejects invalid response shapes and score data", async () => {
  for (const body of [
    null,
    { strategy: "", items: [] },
    { strategy: "weighted-v1", items: null },
    { ...feed, items: [null] },
    { ...feed, items: [{ ...item, score: "91.5" }] },
    { ...feed, items: [{ ...item, score: 101 }] },
    { ...feed, items: [{ ...item, id: "" }] },
    { ...feed, items: [{ ...item, breakdown: { interest: 60 } }] },
    { ...feed, items: [item, item] },
    { ...feed, items: Array.from({ length: 51 }, (_, i) => ({ ...item, id: String(i) })) },
  ]) {
    await assert.rejects(fetchRecommendations({}, undefined, respond(body)), RecommendationProtocolError);
  }
});

test("preserves network errors and caller cancellation", async () => {
  const networkError = new TypeError("network unavailable");
  await assert.rejects(fetchRecommendations({}, undefined, async () => { throw networkError; }),
    (error) => error === networkError);
  const controller = new AbortController();
  const pending = fetchRecommendations({}, controller.signal, (_, init) => new Promise((_, reject) => {
    init.signal.addEventListener("abort", () => reject(init.signal.reason), { once: true });
  }));
  controller.abort();
  await assert.rejects(pending, { name: "AbortError" });
});

test("does not mask cancellation while reading the response body", async () => {
  const controller = new AbortController();
  controller.abort();
  const response = {
    ok: true,
    headers: new Headers({ "Content-Type": "application/json" }),
    json: async () => { throw controller.signal.reason; },
  };
  await assert.rejects(fetchRecommendations({}, controller.signal, async () => response), { name: "AbortError" });
});
