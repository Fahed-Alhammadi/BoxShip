import { emptySpec } from "../../api/spec";
import type { Template, TemplatesResponse } from "../../api/types";

// Test fixtures for the template pages.

export const nginxTemplate: Template = {
  id: "aaaaaaaaaaaa",
  type: "container",
  title: "Nginx",
  description: "Web server",
  note: "<b>not bold</b> plain text",
  categories: ["Web server"],
  platform: "linux",
  administratorOnly: false,
  env: [
    { name: "MODE", label: "Mode", description: "", default: "fast", preset: false, select: [
      { text: "Fast", value: "fast", default: true },
      { text: "Safe", value: "safe" },
    ] },
    { name: "GREETING", label: "Greeting", description: "Shown on the page", default: "hi", preset: false },
    { name: "FIXED", label: "Fixed", description: "", default: "keep", preset: true },
  ],
  containerSpec: {
    ...emptySpec(),
    image: "nginx:stable-alpine",
    name: "nginx",
    env: ["MODE=fast", "GREETING=hi", "FIXED=keep"],
    ports: [{ hostIp: "", hostPort: 8080, containerPort: 80, protocol: "tcp" }],
    mounts: [{ type: "volume", source: "nginx-html", target: "/usr/share/nginx/html", readOnly: false, tmpfsSizeBytes: 0 }],
    restart: { name: "unless-stopped", maxRetries: 0 },
    network: "",
    cmd: null,
    entrypoint: null,
    aliases: null,
    capAdd: null,
    capDrop: null,
    devices: null,
  },
};

export const wordpressTemplate: Template = {
  id: "bbbbbbbbbbbb",
  type: "stack",
  title: "WordPress with MariaDB",
  description: "WordPress and its database",
  note: "",
  categories: ["CMS"],
  platform: "linux",
  administratorOnly: false,
  env: [{ name: "DB_PASSWORD", label: "Database password", description: "", default: "", preset: false }],
  repository: { url: "https://github.com/Fahed-Alhammadi/BoxShip", stackfile: "templates/stacks/wordpress/compose.yaml" },
};

export const redisTemplate: Template = {
  id: "cccccccccccc",
  type: "container",
  title: "Redis",
  description: "Key-value store",
  note: "",
  categories: ["Database"],
  platform: "linux",
  administratorOnly: true,
  env: null,
  containerSpec: { ...emptySpec(), image: "redis:7-alpine" },
};

export function templatesResponse(templates: Template[], extra: Partial<TemplatesResponse> = {}): TemplatesResponse {
  return { source: { url: "", fetchedAt: null, error: "" }, skipped: 0, templates, ...extra };
}
