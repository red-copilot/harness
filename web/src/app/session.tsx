import { useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../api/client";
import { useSession } from "../api/queries";
import { Panel, Skeleton } from "../components/ui";
import { SessionContext } from "./session-context";

export function SessionProvider({ children }: { children: ReactNode }) {
  const query = useSession();
  const queryClient = useQueryClient();
  const [submitting, setSubmitting] = useState(false);
  const [loginError, setLoginError] = useState<string | null>(null);
  const readonly = query.error instanceof ApiError && query.error.status === 404;
  const loginRequired = query.error instanceof ApiError && query.error.status === 401;

  const login = async (token: string) => {
    setSubmitting(true);
    setLoginError(null);
    try {
      const session = await api.login(token);
      queryClient.setQueryData(["session"], session);
      await queryClient.invalidateQueries();
    } catch (error) {
      setLoginError(error instanceof Error ? error.message : "登录失败");
    } finally {
      setSubmitting(false);
    }
  };

  const logout = async () => {
    await api.logout();
    queryClient.setQueryData(["session"], null);
    await queryClient.invalidateQueries();
  };

  const session = query.data && "actor" in query.data ? query.data : null;
  const can = (scope: string) => Boolean(session?.scopes.includes(scope));

  if (query.isLoading) {
    return (
      <div className="main">
        <Panel title="建立会话">
          <Skeleton lines={5} />
        </Panel>
      </div>
    );
  }
  if (loginRequired && !session) {
    return (
      <div className="login-shell">
        <form
          className="login-card"
          onSubmit={(event) => {
            event.preventDefault();
            const data = new FormData(event.currentTarget);
            void login(String(data.get("token") ?? ""));
          }}
        >
          <div className="brand">
            <span className="brand-mark" aria-hidden="true" />
            <div>
              <div className="brand-name">Red Harness</div>
              <div className="brand-sub">攻击工作台 · 控制面</div>
            </div>
          </div>
          <label>
            访问 token
            <input className="input" name="token" type="password" autoComplete="current-password" autoFocus required />
          </label>
          {loginError && <div className="error-box" role="alert">{loginError}</div>}
          <button className="btn primary" type="submit" disabled={submitting}>
            {submitting ? "验证中…" : "进入工作台"}
          </button>
          <p className="muted-note">token 只用于换取当前进程内的签名会话，不会写入 URL 或审计日志。</p>
        </form>
      </div>
    );
  }

  return (
    <SessionContext.Provider value={{ session, readonly, can, login, logout }}>
      {children}
    </SessionContext.Provider>
  );
}
