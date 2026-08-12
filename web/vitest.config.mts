import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    coverage: {
      provider: "v8",
      reporter: ["text"],
      // Statement coverage is the same metric enforced for the Go backend.
      // The initial measured baseline is 35.85%; this floor deliberately
      // requires the tested source to remain above 35.9%.
      thresholds: {
        statements: 35.9,
      },
    },
  },
});
