import { useEffect } from "react";
import { ErrorBoundary } from "./ErrorBoundary";
import { useHashRoute } from "./router";
import { DashboardPage } from "../features/dashboard/DashboardPage";
import { RunDetailPage } from "../features/runs/RunDetailPage";
import { RunListPage } from "../features/runs/RunListPage";
import { t } from "../i18n";

export function App() {
  const route = useHashRoute();

  useEffect(() => {
    if (route.name === "run") {
      document.title = `${route.runId} · Red Harness`;
    } else if (route.name === "runs") {
      document.title = `${t.nav.runs} · Red Harness`;
    } else {
      document.title = `${t.nav.dashboard} · Red Harness`;
    }
  }, [route]);

  return (
    <ErrorBoundary>
      <a className="skip-link" href="#main">
        跳到主内容
      </a>
      <div className="app">
        <aside className="sidebar">
          <div className="brand">
            <span className="brand-mark" aria-hidden="true" />
            <div>
              <div className="brand-name">Red Harness</div>
              <div className="brand-sub">攻击工作台 · 只读</div>
            </div>
          </div>
          <nav className="nav" aria-label="主导航">
            <a className="nav-link" aria-current={route.name === "dashboard" ? "page" : undefined} href="#/">
              {t.nav.dashboard}
            </a>
            <a
              className="nav-link"
              aria-current={route.name === "runs" || route.name === "run" ? "page" : undefined}
              href="#/runs"
            >
              {t.nav.runs}
            </a>
          </nav>
          <div className="sidebar-foot">
            <span>只读控制台</span>
            <span>数据来自 harness serve</span>
          </div>
        </aside>
        <main className="main" id="main">
          {route.name === "dashboard" && <DashboardPage />}
          {route.name === "runs" && <RunListPage />}
          {route.name === "run" && (
            <RunDetailPage runId={route.runId} tab={route.tab} query={route.query} />
          )}
          {route.name === "notfound" && (
            <div className="empty">
              <h3>页面不存在</h3>
              <p className="mono-id">{route.path}</p>
              <p style={{ marginTop: 12 }}>
                <a className="btn" href="#/">
                  返回控制台
                </a>
              </p>
            </div>
          )}
        </main>
      </div>
    </ErrorBoundary>
  );
}
