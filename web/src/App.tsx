import { useEffect, useState } from "react";
import { RunSidebar } from "./components/RunSidebar";
import { RunDetail } from "./components/RunDetail";

// The selected run is kept in the URL hash so a link to a run is shareable and
// a reload lands on the same one.
function readHash(): string | null {
  const value = window.location.hash.replace(/^#\/?/, "").trim();
  return value === "" ? null : decodeURIComponent(value);
}

export function App() {
  const [selected, setSelected] = useState<string | null>(readHash);
  const [refreshToken] = useState(0);

  useEffect(() => {
    const onHashChange = () => setSelected(readHash());
    window.addEventListener("hashchange", onHashChange);
    return () => window.removeEventListener("hashchange", onHashChange);
  }, []);

  const select = (runID: string) => {
    window.location.hash = `/${encodeURIComponent(runID)}`;
    setSelected(runID);
  };

  return (
    <div className="app">
      <RunSidebar
        selected={selected}
        onSelect={select}
        refreshToken={refreshToken}
      />
      <main className="main">
        {selected ? (
          <RunDetail runID={selected} />
        ) : (
          <div className="empty">Select a run to inspect its exploration graph.</div>
        )}
      </main>
    </div>
  );
}
