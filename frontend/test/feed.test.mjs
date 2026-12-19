import assert from "node:assert/strict";
import { test } from "node:test";
import { FeedController } from "../dist/feed.js";

const empty = { strategy: "weighted-v1", items: [] };
const ready = {
  strategy: "weighted-v1",
  items: [{ id: "demo", title: "Synthetic lesson", score: 10,
    breakdown: { interest: 0, popularity: 5, freshness: 5 } }],
};

function deferred() {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

test("publishes loading then ready or empty with the original response", async () => {
  for (const response of [ready, empty]) {
    const states = [];
    const request = { interests: ["bitcoin"], limit: 2 };
    const controller = new FeedController(async (value, signal) => {
      assert.equal(value, request);
      assert.equal(signal.aborted, false);
      return response;
    });
    await controller.load(request, (state) => states.push(state));
    assert.deepEqual(states, [{ status: "loading" },
      { status: response.items.length ? "ready" : "empty", response }]);
  }
});

test("sanitizes failures and supports an explicit retry", async () => {
  const states = [];
  let attempts = 0;
  const controller = new FeedController(async () => {
    if (++attempts === 1) throw new Error("private diagnostic");
    return ready;
  });
  const publish = (state) => states.push(state);
  await controller.load({}, publish);
  await controller.load({}, publish);
  assert.deepEqual(states, [{ status: "loading" }, { status: "error" },
    { status: "loading" }, { status: "ready", response: ready }]);
  assert.equal(attempts, 2);
});

for (const outcome of ["resolve", "reject"]) {
  test(`superseded request cannot publish a late ${outcome}`, async () => {
    const old = deferred();
    const next = deferred();
    const signals = [];
    const states = [];
    const controller = new FeedController((_, signal) => {
      signals.push(signal);
      return signals.length === 1 ? old.promise : next.promise;
    });
    const publish = (state) => states.push(state);
    const first = controller.load({ interests: ["bitcoin"] }, publish);
    const second = controller.load({ interests: ["ethereum"] }, publish);
    assert.equal(signals[0].aborted, true);
    assert.equal(signals[1].aborted, false);
    old[outcome](outcome === "resolve" ? ready : new Error("late failure"));
    await first;
    assert.deepEqual(states, [{ status: "loading" }, { status: "loading" }]);
    next.resolve(empty);
    await second;
    assert.deepEqual(states.at(-1), { status: "empty", response: empty });
    assert.equal(states.length, 3);
  });
}

test("cleanup aborts and suppresses updates even for a noncooperative transport", async () => {
  const pending = deferred();
  let signal;
  const states = [];
  const controller = new FeedController((_, value) => {
    signal = value;
    return pending.promise;
  });
  const load = controller.load({}, (state) => states.push(state));
  controller.cancel();
  controller.cancel();
  assert.equal(signal.aborted, true);
  pending.resolve(ready);
  await load;
  assert.deepEqual(states, [{ status: "loading" }]);
});

test("cleanup during loading prevents starting the transport", async () => {
  let calls = 0;
  const controller = new FeedController(async () => { calls++; return ready; });
  await controller.load({}, () => controller.cancel());
  assert.equal(calls, 0);
});

test("a publisher exception is not mistaken for a network error", async () => {
  const controller = new FeedController(async () => ready);
  const error = new Error("publisher failed");
  const states = [];
  await assert.rejects(controller.load({}, (state) => {
    states.push(state.status);
    if (state.status === "ready") throw error;
  }), (value) => value === error);
  assert.deepEqual(states, ["loading", "ready"]);
});

test("a late result cannot overwrite an already completed newer load", async () => {
  const old = deferred();
  let calls = 0;
  const states = [];
  const controller = new FeedController(() => ++calls === 1 ? old.promise : Promise.resolve(empty));
  const publish = (state) => states.push(state);
  const first = controller.load({}, publish);
  await controller.load({}, publish);
  old.resolve(ready);
  await first;
  assert.deepEqual(states, [{ status: "loading" }, { status: "loading" },
    { status: "empty", response: empty }]);
});
