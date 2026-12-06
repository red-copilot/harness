import { Component, type ErrorInfo, type ReactNode } from "react";

interface Props {
  children: ReactNode;
}

interface State {
  error: Error | null;
}

export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error("工作台渲染失败", error, info);
  }

  render() {
    if (this.state.error) {
      return (
        <div className="main">
          <div className="error-box" role="alert">
            <div>
              <strong>页面渲染失败</strong>
              <p>{this.state.error.message}</p>
            </div>
            <button className="btn" onClick={() => window.location.reload()}>
              重新加载
            </button>
          </div>
        </div>
      );
    }
    return this.props.children;
  }
}
