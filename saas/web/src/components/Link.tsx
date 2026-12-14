import type { ReactNode } from "react";
import { buildHash } from "../app/router";

export function Link({
  to,
  query,
  className,
  children,
}: {
  to: string;
  query?: Record<string, string>;
  className?: string;
  children: ReactNode;
}) {
  return (
    <a className={className} href={buildHash(to, query)}>
      {children}
    </a>
  );
}
