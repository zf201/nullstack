import { defineConfig } from "@hey-api/openapi-ts";

// Makes src/api: functions and types for each operation, and the options for useQuery
// and useMutation. null gen runs it, and writes no file if it fails. Do not edit src/api
// by hand.
export default defineConfig({
  input: "../api/openapi.json",
  output: "src/api",
  plugins: ["@hey-api/client-fetch", "@hey-api/typescript", "@hey-api/sdk", "@tanstack/preact-query"],
});
