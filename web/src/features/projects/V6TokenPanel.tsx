import { useState } from "react";
import { useV6Auth } from "../../app/v6-auth-context";
import { Panel } from "../../components/ui";

export function V6TokenPanel({ compact = false }: { compact?: boolean }) {
  const { configured, setToken, clearToken } = useV6Auth();
  const [value, setValue] = useState("");
  const [saved, setSaved] = useState(false);

  return (
    <Panel
      title="v6 API 令牌"
      actions={configured ? <span className="badge accent">已配置</span> : <span className="badge warn">未配置</span>}
    >
      <form
        className="stack"
        onSubmit={(event) => {
          event.preventDefault();
          if (!value.trim()) return;
          setToken(value);
          setValue("");
          setSaved(true);
        }}
      >
        {!compact && (
          <p className="muted-note">
            Project API 使用独立 bearer token。token 仅保存在当前标签页的 sessionStorage，关闭标签页即清除，不写入 URL、查询参数或操作员审计。
          </p>
        )}
        <label className="stack" style={{ gap: 6 }}>
          <span style={{ color: "var(--muted)", fontSize: 12 }}>Bearer 令牌</span>
          <input
            className="input"
            type="password"
            name="v6-token"
            autoComplete="off"
            spellCheck={false}
            placeholder={configured ? "输入新 token 可替换当前值" : "粘贴 v6 read/consumer/admin token"}
            value={value}
            onChange={(event) => {
              setValue(event.target.value);
              setSaved(false);
            }}
          />
        </label>
        <div className="row">
          <button className="btn primary" type="submit" disabled={!value.trim()}>保存令牌</button>
          {configured && (
            <button
              className="btn ghost danger"
              type="button"
              onClick={() => {
                clearToken();
                setValue("");
                setSaved(false);
              }}
            >
              清除
            </button>
          )}
          {saved && <span className="muted-note">已保存在当前标签页。</span>}
        </div>
      </form>
    </Panel>
  );
}
