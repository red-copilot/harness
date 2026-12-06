import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./app/App";
import { Providers } from "./app/providers";
import { SessionProvider } from "./app/session";
import "./design/tokens.css";
import "./design/base.css";
import "./design/app.css";

const root = document.getElementById("root");
if (!root) {
  throw new Error("missing #root element");
}

createRoot(root).render(
  <StrictMode>
    <Providers>
      <SessionProvider>
        <App />
      </SessionProvider>
    </Providers>
  </StrictMode>,
);
