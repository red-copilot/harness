import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { PhaseRail } from "./PhaseRail";

describe("PhaseRail", () => {
  it("marks the current phase", () => {
    const { container } = render(<PhaseRail phase="running" />);
    const active = container.querySelector(".phase-step.active");
    expect(active?.textContent).toContain("执行");
    expect(screen.getByLabelText("阶段：执行")).toBeInTheDocument();
  });

  it("treats an unknown phase as terminal", () => {
    const { container } = render(<PhaseRail phase="weird" />);
    const active = container.querySelector(".phase-step.active");
    expect(active?.textContent).toContain("终结");
  });
});
