import assert from "node:assert/strict";
import { test } from "node:test";
import { FeedController } from "../dist/feed.js";

const empty = { strategy: "weighted-v1", items: [] };

for (const outcome of ["resolve", "reject"]) {
  test(`deadline settles a noncooperative request and ignores late ${outcome}`, async (t) => {
    t.mock.timers.enable({ apis: ["setTimeout"] });
    let finish, fail, signal;
    let attempts = 0;
    const controller = new FeedController((_, value) => {
      if (++attempts === 2) return Promise.resolve(empty);
      signal = value;
      return new Promise((resolve, reject) => { finish = resolve; fail = reject; });
    });
    const states = [];
    const publish = (state) => states.push(state);
    const pending = controller.load({}, publish);
    t.mock.timers.tick(4999);
    assert.equal(signal.aborted, false);
    assert.deepEqual(states, [{ status: "loading" }]);
    t.mock.timers.tick(1);
    await pending;
    assert.equal(signal.reason.name, "TimeoutError");
    assert.deepEqual(states, [{ status: "loading" }, { status: "error" }]);
    await controller.load({}, publish);
    if (outcome === "resolve") finish(empty);
    else fail(new Error("late private failure"));
    await Promise.resolve();
    assert.deepEqual(states, [{ status: "loading" }, { status: "error" },
      { status: "loading" }, { status: "empty", response: empty }]);
  });
}

test("cancel settles a pending load without publishing an error", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let signal;
  const states = [];
  const controller = new FeedController((_, value) => {
    signal = value;
    return new Promise(() => {});
  }, 10);
  const pending = controller.load({}, (state) => states.push(state));
  controller.cancel();
  await pending;
  t.mock.timers.tick(10);
  assert.equal(signal.reason.name, "AbortError");
  assert.deepEqual(states, [{ status: "loading" }]);
});

test("completed or failed loads clear the deadline", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  for (const succeeds of [true, false]) {
    let signal;
    const controller = new FeedController(async (_, value) => {
      signal = value;
      if (!succeeds) throw new Error("private failure");
      return empty;
    }, 10);
    await controller.load({}, () => {});
    t.mock.timers.tick(10);
    assert.equal(signal.aborted, false);
  }
});

test("rejects invalid deadline configuration", () => {
  for (const value of [0, -1, 1.5, NaN, Infinity, 2147483648]) {
    assert.throws(() => new FeedController(undefined, value), RangeError);
  }
});
