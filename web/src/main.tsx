import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./app/App";
import { Providers } from "./app/providers";
import { SessionProvider } from "./app/session";
import { V6AuthProvider } from "./app/v6-auth";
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
      <V6AuthProvider>
        <SessionProvider>
          <App />
        </SessionProvider>
      </V6AuthProvider>
    </Providers>
  </StrictMode>,
);
