import assert from "node:assert/strict";
import { test } from "node:test";
import { fetchRecommendations, RecommendationHTTPError, RecommendationProtocolError } from "../dist/recommendations.js";

const max = 256 * 1024;
const encoder = new TextEncoder();
const feed = { strategy: "weighted-v1", items: [] };
const json = JSON.stringify(feed);
const headers = { "Content-Type": "application/json" };
const fetchResponse = (response, signal) => fetchRecommendations({}, signal, async () => response);

function streamed(chunks, extraHeaders = {}) {
  let canceled = false;
  const body = new ReadableStream({
    pull(controller) {
      if (chunks.length === 0) controller.close();
      else controller.enqueue(chunks.shift());
    },
    cancel() { canceled = true; },
  }, { highWaterMark: 0 });
  return {
    response: new Response(body, { headers: { ...headers, ...extraHeaders } }),
    wasCanceled: () => canceled,
  };
}

test("accepts a valid response at the exact byte budget across chunks", async () => {
  const bytes = encoder.encode(json.padEnd(max, " "));
  const { response } = streamed([bytes.subarray(0, 17), bytes.subarray(17)]);
  assert.deepEqual(await fetchResponse(response), feed);
  assert.equal(response.body.locked, false);
});

test("rejects an oversized chunk and cancels the unread stream without trusting Content-Length", async () => {
  const { response, wasCanceled } = streamed([encoder.encode(json), new Uint8Array(max), encoder.encode("unread")], { "Content-Length": "1" });
  await assert.rejects(fetchResponse(response), RecommendationProtocolError);
  assert.equal(wasCanceled(), true);
  assert.equal(response.body.locked, false);
});

test("counts UTF-8 bytes rather than characters and accepts split multibyte sequences", async () => {
  const unicodeFeed = { ...feed, strategy: "学習" };
  const bytes = encoder.encode(JSON.stringify(unicodeFeed));
  const { response } = streamed(Array.from(bytes, (byte) => Uint8Array.of(byte)));
  assert.deepEqual(await fetchResponse(response), unicodeFeed);
  const oversized = JSON.stringify({ ...feed, strategy: "学".repeat(max / 2) });
  assert.ok(oversized.length < max);
  await assert.rejects(fetchResponse(new Response(oversized, { headers })), RecommendationProtocolError);
});

test("rejects missing bodies and malformed UTF-8", async () => {
  await assert.rejects(fetchResponse(new Response(null, { headers })), RecommendationProtocolError);
  const bytes = encoder.encode(JSON.stringify({ ...feed, strategy: "x" }));
  bytes[bytes.indexOf(120)] = 255;
  await assert.rejects(fetchResponse(new Response(bytes, { headers })), RecommendationProtocolError);
});

test("preserves stream failures and releases the reader lock", async () => {
  const failure = new TypeError("connection reset");
  const response = new Response(new ReadableStream({
    pull(controller) { controller.error(failure); },
  }), { headers });
  await assert.rejects(fetchResponse(response), (error) => error === failure);
  assert.equal(response.body.locked, false);
});

test("cancels unused error bodies while preserving the public error type", async () => {
  for (const [status, contentType, errorType] of [[503, "application/json", RecommendationHTTPError], [200, "text/html", RecommendationProtocolError]]) {
    let canceled = false;
    const response = new Response(new ReadableStream({ cancel() { canceled = true; } }), {
      status, headers: { "Content-Type": contentType },
    });
    await assert.rejects(fetchResponse(response), errorType);
    assert.equal(canceled, true);
  }
});

test("preserves caller cancellation during a streamed read", async () => {
  const controller = new AbortController();
  let reading;
  const started = new Promise((resolve) => { reading = resolve; });
  const response = new Response(new ReadableStream({
    start(stream) { controller.signal.addEventListener("abort", () => stream.error(controller.signal.reason), { once: true }); },
    pull() { reading(); },
  }, { highWaterMark: 0 }), { headers });
  const pending = fetchResponse(response, controller.signal);
  await started;
  controller.abort();
  await assert.rejects(pending, { name: "AbortError" });
  assert.equal(response.body.locked, false);
});
