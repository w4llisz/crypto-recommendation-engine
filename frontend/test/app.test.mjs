import assert from "node:assert/strict";
import { test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { App, FeedView } from "../dist/App.js";

const render = (state) => renderToStaticMarkup(createElement(FeedView, { state, onRetry: () => {} }));

test("initial app renders labeled native interest controls and loading status", () => {
  const html = renderToStaticMarkup(createElement(App));
  assert.match(html, /<legend>Choose interests<\/legend>/);
  assert.equal((html.match(/type="checkbox"/g) ?? []).length, 6);
  assert.match(html, /<label[^>]*><input[^>]*type="checkbox"[^>]*\/> bitcoin<\/label>/);
  assert.match(html, /role="status">Loading recommendations/);
});

test("loading, empty and retryable error are distinct", () => {
  assert.match(render({ status: "loading" }), /Loading recommendations/);
  assert.match(render({ status: "empty", response: { strategy: "cold_start", items: [] } }), /No recommendations found/);
  const error = render({ status: "error" });
  assert.match(error, /role="alert"/);
  assert.match(error, /<button type="button">Retry<\/button>/);
});

test("ready results preserve ranking and expose each score component as text", () => {
  const html = render({ status: "ready", response: { strategy: "personalized", items: [
    { id: "first", title: "First & <script>", score: 91.5, breakdown: { interest: 60, popularity: 22.5, freshness: 9 } },
    { id: "second", title: "Second", score: 50, breakdown: { interest: 30, popularity: 15, freshness: 5 } },
  ] } });
  assert.match(html, /<ol aria-label="Ranked recommendations">/);
  assert.ok(html.indexOf("First &amp; &lt;script&gt;") < html.indexOf("Second"));
  assert.ok(html.includes("First &amp; &lt;script&gt;"));
  assert.ok(!html.includes("<script>"));
  assert.match(html, /Score: 91\.50 \/ 100/);
  assert.match(html, /<dt>Interest<\/dt><dd>60\.00<\/dd>/);
  assert.match(html, /<dt>Popularity<\/dt><dd>22\.50<\/dd>/);
  assert.match(html, /<dt>Freshness<\/dt><dd>9\.00<\/dd>/);
});
