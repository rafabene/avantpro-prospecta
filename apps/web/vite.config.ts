import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// O alvo do proxy é a API **da vez**: o `make dev` usa a 8080 (o default), e o e2e manda a dele
// pela variável — assim o front de teste nunca aponta para a API de quem está trabalhando.
const api = process.env.API_URL ?? "http://localhost:8080";

// Proxy em dev para não depender de CORS: /api e /health vão para a API em Go.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 5173,
    proxy: {
      "/api": { target: api, changeOrigin: false },
      "/health": { target: api, changeOrigin: false },
    },
  },
});
