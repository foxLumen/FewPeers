import { defineConfig } from "@playwright/test";
import { existsSync } from "node:fs";

const webkit = process.env.FEWPEERS_TEST_WEBKIT === "1";
const systemChrome = !webkit && existsSync("/Applications/Google Chrome.app");

export default defineConfig({
  testDir: ".",
  testMatch: /(?:dialogues|desktop|evidence|account-startup|current|choices|compact|workflow)\.mjs$/,
  reporter: [["list"]],
  outputDir: "../build/test-results",
  // Simultaneous cold starts of system Chrome can collide in the macOS loader.
  workers: systemChrome ? 1 : 2,
  fullyParallel: false,
  timeout: 25000,
  expect: { timeout: 6000 },
  use: {
    browserName: webkit ? "webkit" : "chromium",
    channel: systemChrome ? "chrome" : undefined,
    headless: true,
    locale: "zh-CN",
    viewport: { width: 1280, height: 820 },
    screenshot: "only-on-failure",
  },
});
