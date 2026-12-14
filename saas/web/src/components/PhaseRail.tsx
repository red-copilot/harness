const PHASES = [
  { id: "queued", label: "queued" },
  { id: "provisioning", label: "provisioning" },
  { id: "running", label: "running" },
  { id: "verifying", label: "verifying" },
  { id: "terminal", label: "terminal" },
];

export function PhaseRail({
  phase,
  outcome,
}: {
  phase: string;
  outcome?: string;
}) {
  const order = PHASES.findIndex((item) => item.id === phase);
  const activeIndex = order === -1 ? 0 : order;
  return (
    <div className="phase-rail" aria-label={`阶段：${phase}`}>
      {PHASES.map((item, index) => {
        let cls = "seg";
        if (index < activeIndex) cls += " done";
        if (index === activeIndex) {
          if (item.id === "terminal") {
            if (outcome === "succeeded") cls += " ok";
            else if (outcome) cls += " failed";
            else cls += " current";
          } else {
            cls += " current";
          }
        }
        return (
          <div key={item.id} className={cls}>
            {item.label}
          </div>
        );
      })}
    </div>
  );
}
