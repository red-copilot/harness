import type { ReactNode } from "react";
import { toneForState } from "./format";

export function Badge({
  value,
  label,
  tone,
}: {
  value?: string;
  label?: string;
  tone?: "ok" | "bad" | "warn" | "info" | "accent" | "plain" | "";
}) {
  const text = label ?? value ?? "—";
  const cls = tone === undefined ? toneForState(value) : tone;
  return <span className={`badge ${cls}`}>{text}</span>;
}

export function Panel({
  title,
  hint,
  actions,
  children,
  flush,
}: {
  title?: ReactNode;
  hint?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
  flush?: boolean;
}) {
  return (
    <section className="panel">
      {(title || actions) && (
        <div className="panel-head">
          <h2>
            {title}
            {hint && <span className="hint"> · {hint}</span>}
          </h2>
          {actions}
        </div>
      )}
      <div className={`panel-body${flush ? " flush" : ""}`}>{children}</div>
    </section>
  );
}

export function Stat({
  label,
  value,
  sub,
}: {
  label: string;
  value: ReactNode;
  sub?: ReactNode;
}) {
  return (
    <div className="stat">
      <div className="label">{label}</div>
      <div className="value">{value}</div>
      {sub && <div className="sub">{sub}</div>}
    </div>
  );
}

export function ErrorBox({
  error,
  onRetry,
}: {
  error: unknown;
  onRetry?: () => void;
}) {
  const message =
    error instanceof Error ? error.message : String(error ?? "unknown error");
  return (
    <div className="error-box" role="alert">
      <span className="wrap">{message}</span>
      {onRetry && (
        <button className="btn sm" type="button" onClick={onRetry}>
          重试
        </button>
      )}
    </div>
  );
}

export function Skeleton({ lines = 4 }: { lines?: number }) {
  return (
    <div className="skeleton" aria-busy="true" aria-label="加载中">
      {Array.from({ length: lines }, (_, index) => (
        <span
          key={index}
          style={{ width: `${index === lines - 1 ? 55 : 100}%` }}
        />
      ))}
    </div>
  );
}

export function EmptyState({
  title,
  children,
  action,
}: {
  title: string;
  children?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="empty">
      <strong>{title}</strong>
      {children && <div>{children}</div>}
      {action && <div style={{ marginTop: 12 }}>{action}</div>}
    </div>
  );
}

export function Tabs<T extends string>({
  tabs,
  active,
  onChange,
}: {
  tabs: { id: T; label: string; badge?: ReactNode }[];
  active: T;
  onChange: (id: T) => void;
}) {
  return (
    <div className="tabs" role="tablist">
      {tabs.map((tab) => (
        <button
          key={tab.id}
          type="button"
          role="tab"
          aria-selected={tab.id === active}
          className={tab.id === active ? "active" : ""}
          onClick={() => onChange(tab.id)}
        >
          {tab.label}
          {tab.badge !== undefined && <span className="muted"> {tab.badge}</span>}
        </button>
      ))}
    </div>
  );
}
