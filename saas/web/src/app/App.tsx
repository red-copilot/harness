import { useEffect, useState } from "react";
import { useHealth, usePresets, useRuns } from "../api/queries";
import { parseRoute, type Route } from "./router";
import { DashboardPage } from "../features/dashboard/DashboardPage";
import { NewRunPage } from "../features/wizard/NewRunPage";
import { RunDetailPage } from "../features/runs/RunDetailPage";
import { RunListPage } from "../features/runs/RunListPage";
import { SettingsPage } from "../features/settings/SettingsPage";
import { TargetsPage } from "../features/targets/TargetsPage";
import { EmptyState, ErrorBox, Panel, Skeleton } from "../components/ui";

function useHashRoute(): { route: Route; hash: string } {
  const [hash, setHash] = useState(window.location.hash || "#/");
  useEffect(() => {
    const onHash = () => setHash(window.location.hash || "#/");
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);
  return { route: parseRoute(hash), hash };
}

export function App() {
  const { route } = useHashRoute();
  const health = useHealth();
  const runs = useRuns();
  const presets = usePresets();

  const active = (runs.data ?? []).filter((run) => run.live).length;

  const isActive = (name: string, extra = false) =>
    route.name === name || extra ? "active" : "";

  return (
    <div className="shell">
      <a href="#/runs" className="skip-link">
        跳到主要内容
      </a>
      <aside className="sidebar">
        <div className="brand">
          <div className="brand-mark">RH</div>
          <div className="brand-text">
            <strong>Red Harness</strong>
            <span>轻量控制台</span>
          </div>
        </div>
        <nav className="nav" aria-label="主导航">
          <a href="#/" className={isActive("dashboard")}>
            控制台
          </a>
          <a href="#/runs" className={isActive("runs", route.name === "run")}>
            行动列表
            <span className="nav-count">{active > 0 ? `${active} live` : ""}</span>
          </a>
          <a href="#/new" className={isActive("new")}>
            新建行动
          </a>
          <a href="#/targets" className={isActive("targets")}>
            目标
          </a>
          <a href="#/settings" className={isActive("settings")}>
            设置与审计
          </a>
        </nav>
        <div className="side-foot">
          <div>
            <span
              className={`live-dot${health.data?.status === "ok" ? "" : " off"}`}
            />
            {health.data ? `schema ${health.data.schema} · ${health.data.mode}` : "连接中…"}
          </div>
          <div style={{ marginTop: 6 }}>
            预设 {presets.data?.length ?? 0} · v{health.data?.version ?? "—"}
          </div>
        </div>
      </aside>

      <main className="main" id="main">
        {route.name === "dashboard" && <DashboardPage />}
        {route.name === "runs" && <RunListPage query={route.query} />}
        {route.name === "run" && route.runId && (
          <RunDetailPage
            key={route.runId}
            runId={route.runId}
            tab={route.tab ?? "overview"}
            query={route.query}
          />
        )}
        {route.name === "new" && <NewRunPage query={route.query} />}
        {route.name === "targets" && <TargetsPage />}
        {route.name === "settings" && <SettingsPage />}
        {route.name === "not-found" && (
          <Panel title="页面不存在">
            <EmptyState title="未找到该路由" action={<a className="btn primary" href="#/">返回控制台</a>}>
              检查地址，或返回控制台继续。
            </EmptyState>
          </Panel>
        )}
        {import.meta.env.DEV && health.error && (
          <div style={{ marginTop: 16 }}>
            <ErrorBox error={health.error} onRetry={() => void health.refetch()} />
          </div>
        )}
        {import.meta.env.DEV && health.isLoading && <Skeleton lines={2} />}
      </main>
    </div>
  );
}
