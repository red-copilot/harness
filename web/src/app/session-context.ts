import { createContext, useContext } from "react";
import type { Session } from "../api/types";

export interface SessionContextValue {
  session: Session | null;
  readonly: boolean;
  can: (scope: string) => boolean;
  login: (token: string) => Promise<void>;
  logout: () => Promise<void>;
}

export const SessionContext = createContext<SessionContextValue | null>(null);

export function useSessionContext(): SessionContextValue {
  const value = useContext(SessionContext);
  if (!value) throw new Error("SessionProvider is missing");
  return value;
}
