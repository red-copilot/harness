interface BadgeProps {
  value: string;
  label?: string;
}

// Badge colouring is driven by the phase/outcome vocabulary the Go API returns,
// so a new terminal outcome degrades to a neutral badge instead of breaking.
export function Badge({ value, label }: BadgeProps) {
  const className = `badge ${value}`;
  return <span className={className}>{label ?? value}</span>;
}
