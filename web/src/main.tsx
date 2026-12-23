import "@fontsource-variable/onest";
import "./style.css";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { I18n } from "./i18n";
import { applyTheme } from "./theme";

applyTheme();
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <I18n>
      <App />
    </I18n>
  </StrictMode>,
);
