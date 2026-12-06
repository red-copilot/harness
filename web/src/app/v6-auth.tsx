import { useMemo, useState, type ReactNode } from "react";
import { createV6Client } from "../api/v6-client";
import { V6AuthContext } from "./v6-auth-context";

export const V6_TOKEN_STORAGE_KEY = "harness_v6_token";

function storedToken(): string {
  try {
    return sessionStorage.getItem(V6_TOKEN_STORAGE_KEY) ?? "";
  } catch {
    return "";
  }
}

export function V6AuthProvider({ children }: { children: ReactNode }) {
  const [token, setTokenState] = useState(storedToken);
  const [credentialVersion, setCredentialVersion] = useState(1);

  const setToken = (value: string) => {
    const next = value.trim();
    setTokenState(next);
    setCredentialVersion((version) => version + 1);
    try {
      if (next) sessionStorage.setItem(V6_TOKEN_STORAGE_KEY, next);
      else sessionStorage.removeItem(V6_TOKEN_STORAGE_KEY);
    } catch {
      // Storage can be unavailable in hardened/privacy modes; the in-memory
      // token remains usable for the current page lifetime.
    }
  };

  const clearToken = () => setToken("");

  const client = useMemo(() => createV6Client({ token }), [token]);

  return (
    <V6AuthContext.Provider
      value={{
        token,
        configured: Boolean(token),
        credentialVersion,
        client,
        setToken,
        clearToken,
      }}
    >
      {children}
    </V6AuthContext.Provider>
  );
}
