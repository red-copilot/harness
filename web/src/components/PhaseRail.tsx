const PHASES = ["queued", "provisioning", "running", "verifying", "terminal"] as const;
const LABELS: Record<string, string> = {
  queued: "排队",
  provisioning: "供给",
  running: "执行",
  verifying: "验证",
  terminal: "终结",
};

export function PhaseRail({ phase }: { phase: string }) {
  const index = PHASES.indexOf(phase as (typeof PHASES)[number]);
  const active = index === -1 ? PHASES.length - 1 : index;
  return (
    <div className="phase-rail" aria-label={`阶段：${LABELS[phase] ?? phase}`}>
      {PHASES.map((step, position) => {
        const className =
          position < active ? "phase-step done" : position === active ? "phase-step active" : "phase-step";
        return (
          <span key={step} className={className}>
            <span className="phase-dot" />
            {LABELS[step]}
          </span>
        );
      })}
    </div>
  );
}
