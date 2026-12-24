import { expect, it } from "vitest";
import { splitImage } from "./ImageName";

it.each([
  ["nginx", "", "nginx", ""],
  ["postgres:16-alpine", "", "postgres", ":16-alpine"],
  ["grafana/grafana:11.3.0", "", "grafana/grafana", ":11.3.0"],
  ["ghcr.io/home-assistant/home-assistant:2024.11", "ghcr.io/", "home-assistant/home-assistant", ":2024.11"],
  ["localhost/app", "localhost/", "app", ""],
  ["registry.lan:5000/team/app", "registry.lan:5000/", "team/app", ""],
  [`redis@sha256:${"a".repeat(64)}`, "", "redis", `@sha256:${"a".repeat(12)}`],
  [`redis:7@sha256:${"a".repeat(64)}`, "", "redis", ":7"],
])("splits %s", (image, registry, repo, version) => {
  expect(splitImage(image)).toEqual({ registry, repo, version });
});
