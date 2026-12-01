import { defineConfig } from "astro/config";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig({
  // Set ASTRO_SITE to the public origin when deploying.
  site: process.env.ASTRO_SITE,
  vite: { plugins: [tailwindcss()] },
  markdown: {
    shikiConfig: { theme: "vesper", wrap: false },
  },
});
