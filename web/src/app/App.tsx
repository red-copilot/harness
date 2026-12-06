import { useEffect } from "react";
import { ErrorBoundary } from "./ErrorBoundary";
import { buildHash, useHashRoute } from "./router";
import { useSessionContext } from "./session-context";
import { DashboardPage } from "../features/dashboard/DashboardPage";
import { RunDetailPage } from "../features/runs/RunDetailPage";
import { RunListPage } from "../features/runs/RunListPage";
import { TargetsPage } from "../features/targets/TargetsPage";
import { NewRunPage } from "../features/wizard/NewRunPage";
import { ReportsPage } from "../features/reports/ReportsPage";
import { SettingsPage } from "../features/settings/SettingsPage";
import { ProjectCreatePage } from "../features/projects/ProjectCreatePage";
import { ProjectDetailPage } from "../features/projects/ProjectDetailPage";
import { ProjectListPage } from "../features/projects/ProjectListPage";
import { t } from "../i18n";

export function App() {
  const route = useHashRoute();
  const { session, readonly, can, logout } = useSessionContext();

  useEffect(() => {
    if (route.name === "run") {
      document.title = `${route.runId} · Red Harness`;
    } else if (route.name === "project") {
      document.title = `${route.projectId} · 项目 · Red Harness`;
    } else {
      document.title = `${route.name} · Red Harness`;
    }
  }, [route]);

  const nav = [
    { name: "dashboard", label: t.nav.dashboard, href: buildHash({ name: "dashboard", query: {} }) },
    { name: "projects", label: "项目", href: buildHash({ name: "projects", query: {} }) },
    { name: "runs", label: t.nav.runs, href: buildHash({ name: "runs", query: {} }) },
    { name: "targets", label: "目标", href: buildHash({ name: "targets", query: {} }) },
    { name: "new", label: "新建行动", href: buildHash({ name: "new", query: {} }) },
    { name: "reports", label: "报告", href: buildHash({ name: "reports", query: {} }) },
    { name: "settings", label: "设置", href: buildHash({ name: "settings", query: {} }) },
  ];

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
              <div className="brand-sub">{readonly ? "攻击工作台 · 只读" : `攻击工作台 · ${session?.role ?? "控制面"}`}</div>
            </div>
          </div>
          <nav className="nav" aria-label="主导航">
            {nav.map((item) => (
              <a
                key={item.name}
                className="nav-link"
                aria-current={
                  route.name === item.name ||
                  (item.name === "runs" && route.name === "run") ||
                  (item.name === "projects" && (route.name === "project" || route.name === "project-create"))
                    ? "page"
                    : undefined
                }
                href={item.href}
              >
                {item.label}
              </a>
            ))}
          </nav>
          <div className="sidebar-foot">
            {readonly ? <span>只读控制台</span> : <span>{session?.actor} · {session?.role}</span>}
            {can("runs:write") && <a href="#/new">启动新行动</a>}
            {session && <button className="link-button" onClick={() => void logout()}>退出</button>}
            <span>数据来自 harness serve</span>
          </div>
        </aside>
        <main className="main" id="main">
          {route.name === "dashboard" && <DashboardPage />}
          {route.name === "projects" && <ProjectListPage />}
          {route.name === "project-create" && <ProjectCreatePage query={route.query} />}
          {route.name === "project" && (
            <ProjectDetailPage projectId={route.projectId} tab={route.tab} query={route.query} />
          )}
          {route.name === "runs" && <RunListPage />}
          {route.name === "run" && (
            <RunDetailPage runId={route.runId} tab={route.tab} query={route.query} />
          )}
          {route.name === "targets" && <TargetsPage />}
          {route.name === "new" && <NewRunPage query={route.query} />}
          {route.name === "reports" && <ReportsPage />}
          {route.name === "settings" && <SettingsPage />}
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
