import { useEffect, useState } from "react";
import { FeedController, type FeedState } from "./feed.js";

const topics = ["bitcoin", "ethereum", "solana", "development", "security", "beginner"] as const;

export function FeedView({ state, onRetry }: { state: FeedState; onRetry: () => void }) {
  if (state.status === "error") {
    return <div><p role="alert">Recommendations are temporarily unavailable.</p><button type="button" onClick={onRetry}>Retry</button></div>;
  }
  if (state.status === "loading") {
    return <p role="status">Loading recommendations...</p>;
  }
  if (state.status === "empty") {
    return <p role="status">No recommendations found.</p>;
  }
  return (
    <>
      <p role="status">{state.response.items.length} recommendations. Strategy: {state.response.strategy}.</p>
      <p>Scores are relevance points out of 100, not probabilities or investment advice.</p>
      <ol aria-label="Ranked recommendations">
        {state.response.items.map((item) => (
          <li key={item.id}>
            <article>
              <h3>{item.title}</h3>
              <p>Score: {item.score.toFixed(2)} / 100</p>
              <dl>
                <dt>Interest</dt><dd>{item.breakdown.interest.toFixed(2)}</dd>
                <dt>Popularity</dt><dd>{item.breakdown.popularity.toFixed(2)}</dd>
                <dt>Freshness</dt><dd>{item.breakdown.freshness.toFixed(2)}</dd>
              </dl>
            </article>
          </li>
        ))}
      </ol>
    </>
  );
}

export function App() {
  const [controller] = useState(() => new FeedController());
  const [interests, setInterests] = useState<readonly string[]>([]);
  const [state, setState] = useState<FeedState>({ status: "loading" });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    void controller.load({ interests, limit: 10 }, setState);
    return () => controller.cancel();
  }, [controller, interests, attempt]);

  function toggle(topic: string) {
    controller.cancel();
    setState({ status: "loading" });
    setInterests((previous) => previous.includes(topic)
      ? previous.filter((interest) => interest !== topic)
      : [...previous, topic]);
  }

  function retry() {
    controller.cancel();
    setState({ status: "loading" });
    setAttempt((previous) => previous + 1);
  }

  return (
    <main>
      <h1>Digital asset learning feed</h1>
      <p>This demonstration uses fictional content metadata and no personal or trading data.</p>
      <fieldset>
        <legend>Choose interests</legend>
        <p>Leave all unchecked for cold-start recommendations.</p>
        {topics.map((topic) => (
          <label key={topic} style={{ display: "block" }}>
            <input type="checkbox" checked={interests.includes(topic)} onChange={() => toggle(topic)} /> {topic}
          </label>
        ))}
      </fieldset>
      <section aria-labelledby="feed-heading">
        <h2 id="feed-heading">Recommendations</h2>
        <FeedView state={state} onRetry={retry} />
      </section>
    </main>
  );
}
