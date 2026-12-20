import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { isAbsolute } from "node:path";
import { createInterface } from "node:readline";
import { test } from "node:test";
import { FeedController } from "../../dist/feed.js";
import { fetchRecommendations, RecommendationHTTPError } from "../../dist/recommendations.js";

async function bounded(promise, ms, message) {
  let timer;
  try {
    return await Promise.race([promise, new Promise((_, reject) => {
      timer = setTimeout(() => reject(new Error(message)), ms);
    })]);
  } finally {
    clearTimeout(timer);
  }
}

test("compiled API and frontend client agree over loopback HTTP", { timeout: 45000 }, async (t) => {
  const binary = process.env.RECOMMENDATION_API_BINARY;
  assert.ok(binary && isAbsolute(binary), "Set RECOMMENDATION_API_BINARY to an absolute API binary path");
  const child = spawn(binary, [], {
    env: { HTTP_ADDR: "127.0.0.1:0", STORAGE_MODE: "memory", SYNTHETIC_EVENTS: "0" },
    stdio: ["ignore", "ignore", "pipe"],
  });
  const closed = new Promise((resolve) => {
    child.once("error", (error) => resolve({ error }));
    child.once("close", (code, signal) => resolve({ code, signal }));
  });
  t.after(async () => {
    child.kill("SIGTERM");
    let result;
    try {
      result = await bounded(closed, 15000, "API did not stop after SIGTERM");
    } catch (error) {
      child.kill("SIGKILL");
      await bounded(closed, 2000, "API did not stop after SIGKILL");
      throw error;
    }
    assert.ifError(result.error);
    assert.deepEqual(result, { code: 0, signal: null });
  });

  const lines = createInterface({ input: child.stderr, crlfDelay: Infinity });
  const listening = new Promise((resolve) => {
    lines.on("line", (line) => {
      const match = /\bINFO listening addr=(127\.0\.0\.1:\d+)$/.exec(line);
      if (match) resolve(`http://${match[1]}`);
    });
  });
  const origin = await bounded(Promise.race([
    listening,
    closed.then(() => { throw new Error("API exited before announcing its listener"); }),
  ]), 5000, "API did not announce its listener");
  const health = await fetch(`${origin}/healthz`, { signal: AbortSignal.timeout(3000) });
  assert.equal(health.status, 200);
  assert.deepEqual(await health.json(), { status: "ok" });

  // Node has no document origin; adapt only the known relative API route.
  const fetcher = (path, init) => {
    assert.equal(path, "/v1/recommendations");
    const timeout = AbortSignal.timeout(3000);
    const signal = init.signal ? AbortSignal.any([init.signal, timeout]) : timeout;
    return fetch(new URL(path, origin), { ...init, signal });
  };
  const request = { interests: ["bitcoin"], limit: 1 };
  const result = await fetchRecommendations(request, undefined, fetcher);
  assert.deepEqual(result, {
    strategy: "weighted-v1",
    items: [{ id: "btc-basics", title: "Bitcoin: how transactions work", score: 91.5,
      breakdown: { interest: 60, popularity: 22.5, freshness: 9 } }],
  });
  const cold = await fetchRecommendations({ limit: 2 }, undefined, fetcher);
  assert.equal(cold.strategy, "weighted-v1");
  assert.equal(cold.items.length, 2);
  assert.equal(cold.items[0].id, "wallet-safety");
  assert.ok(cold.items.every((item) => item.breakdown.interest === 0));
  await assert.rejects(fetchRecommendations({ limit: 0 }, undefined, fetcher),
    (error) => error instanceof RecommendationHTTPError && error.status === 400);

  const controller = new FeedController((value, signal) => fetchRecommendations(value, signal, fetcher));
  const states = [];
  try {
    await controller.load({ limit: 0 }, (state) => states.push(state));
    await controller.load(request, (state) => states.push(state));
    assert.deepEqual(states, [{ status: "loading" }, { status: "error" },
      { status: "loading" }, { status: "ready", response: result }]);
  } finally {
    controller.cancel();
  }
});
