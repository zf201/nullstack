import { QueryClientProvider } from "@tanstack/preact-query";
import { render } from "preact";
import { App } from "./App";
import { createQueryClient } from "./lib/query";
import "./styles.css";

const root = document.getElementById("app");
if (!root) throw new Error("index.html has no #app");

// The client keeps what the API has answered, for all components. lib/query.ts has
// its settings.
render(
  <QueryClientProvider client={createQueryClient()}>
    <App />
  </QueryClientProvider>,
  root,
);
