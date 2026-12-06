import { createContext, useContext } from "react";
import type { V6Client } from "../api/v6-client";

export interface V6AuthContextValue {
  token: string;
  configured: boolean;
  credentialVersion: number;
  client: V6Client;
  setToken: (token: string) => void;
  clearToken: () => void;
}

export const V6AuthContext = createContext<V6AuthContextValue | null>(null);

export function useV6Auth(): V6AuthContextValue {
  const value = useContext(V6AuthContext);
  if (!value) throw new Error("V6AuthProvider is missing");
  return value;
}
