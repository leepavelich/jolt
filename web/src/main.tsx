import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { store } from "./lib/appStore";
import "./styles/index.css";

let theme = "";
const applyTheme = () => {
  const t = store.getState().theme;
  if (t !== theme) {
    theme = t;
    document.documentElement.dataset.theme = t;
  }
};
applyTheme();
store.subscribe(applyTheme);

void store.init();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
