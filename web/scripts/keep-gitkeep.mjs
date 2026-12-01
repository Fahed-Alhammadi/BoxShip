// vite's emptyOutDir removes dist/.gitkeep; the embed needs dist to be non-empty.
import { writeFileSync } from "node:fs";
writeFileSync(new URL("../../internal/webui/dist/.gitkeep", import.meta.url), "");
