import { afterEach, beforeEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join } from "node:path";

// Run the real click path from outside the checkout. Only the package code is
// linked from the installation; both stores, the bar and HTTP are private fixtures.
const source = join(process.env.PI_CODING_AGENT_DIR || join(homedir(), ".pi/agent"), "npm/node_modules/@narumitw/pi-accounts");
const provider = "openai-codex";
const credential = (id: string) => ({
  type: "oauth", accountId: `tenant-${id}`, access: `canary-${id}`, refresh: "canary-refresh",
  expires: Date.now() + 3600000, extra: { note: "canary-note" },
});
const fixture = () => ({
  version: 1, retained: "canary-root",
  providers: {
    anthropic: { active: "other", accounts: { other: credential("other") } },
    [provider]: { retained: "canary-setting", accounts: {
      work: credential("work"), personal: credential("personal"), team: credential("team"),
    } },
  },
});
let dir: string, agent: string, store: string, auth: string, cache: string, net: string, log: string;
const save = (path: string, data: unknown) => writeFileSync(path, JSON.stringify(data), { mode: 0o600 });
const read = (path: string) => readFileSync(path, "utf8");
const script = (name: string, body: string) => writeFileSync(join(dir, "bin", name), `#!/usr/bin/env bash\nset -euo pipefail\n${body}\n`, { mode: 0o700 });

beforeEach(() => {
  dir = mkdtempSync(join(tmpdir(), "bar-codex-"));
  agent = join(dir, ".pi/agent");
  store = join(agent, "pi-accounts.json");
  auth = join(agent, "auth.json");
  cache = join(dir, ".cache/sketchybar");
  net = join(dir, "helpers/bin/net");
  log = join(dir, "bar");
  for (const path of ["bin", "helpers/bin", ".cache/sketchybar", ".pi/agent/npm/node_modules/@narumitw"]) {
    mkdirSync(join(dir, path), { recursive: true, mode: 0o700 });
  }
  symlinkSync(source, join(agent, "npm/node_modules/@narumitw/pi-accounts"));
  symlinkSync(join(import.meta.dir, "codex.ts"), join(dir, "helpers/codex.ts"));
  save(store, fixture());
  save(auth, { [provider]: credential("builtin") });
  const colors = "LABEL_COLOR ICON_COLOR ORANGE BLUE PURPLE GREEN RED YELLOW SPACE_INACTIVE SPACE_OCCUPIED BORDER_ACTIVE_COLOR".split(" ");
  save(join(cache, "net.json"), { colors: Object.fromEntries(colors.map(k => [k, k])) });
  save(join(cache, "claude.json"), [{ num: 8, active: true, usage: { seven_day: { utilization: 3 } } }]);
  script("sketchybar", 'printf "%s\\n" "$@" >> "$HOME/bar"');
  for (const name of ["ccswitch", "pmset", "ioreg"]) script(name, "exit 1");
  script("bun", 'exec "$REAL_BUN" --preload "$HOME/offline.ts" "$@"');
  writeFileSync(join(dir, "offline.ts"), `
    import { appendFileSync } from 'node:fs';
    globalThis.fetch = async (url, init) => {
      const headers = new Headers(init.headers);
      const id = headers.get('ChatGPT-Account-Id')?.replace(/^tenant-/, '');
      if (url !== 'https://chatgpt.com/backend-api/wham/usage' || init.redirect !== 'error' ||
          headers.get('Authorization') !== 'Bearer canary-' + id) throw Error('canary-request');
      appendFileSync(process.env.HOME + '/calls', id + '\\n');
      return Response.json({ extra: 'canary-body', rate_limit: {
        primary_window: { limit_window_seconds: 604800, used_percent: 63 },
        secondary_window: { limit_window_seconds: 18000, used_percent: 24 },
      }});
    };
  `);
  const build = Bun.spawnSync(["go", "build", "-o", net, "."], { cwd: join(import.meta.dir, "net") });
  expect(build.stderr.toString()).toBe("");
  expect(build.exitCode).toBe(0);
});

afterEach(() => rmSync(dir, { recursive: true, force: true }));

function run(...args: string[]) {
  writeFileSync(log, "");
  const result = Bun.spawnSync([net, ...args], { cwd: dir, env: {
    HOME: dir, PI_CODING_AGENT_DIR: agent, REAL_BUN: process.execPath,
    PATH: `${dir}/bin:${dir}/.local/bin:${process.env.PATH}:/opt/homebrew/bin:/usr/local/bin`,
    CCSWITCH_BIN: join(dir, "bin/ccswitch"),
  }});
  const output = read(log);
  const projection = [output, result.stdout, result.stderr, ...["codex.json"].map(file => {
    const path = join(cache, file);
    return existsSync(path) ? read(path) : "";
  })].join("\n");
  expect(projection).not.toMatch(/canary-|tenant-|access|refresh_token|accountId/);
  return { output, status: result.exitCode };
}

test("Codex popup uses Pi's default for new sessions and preserves the other settings", () => {
  const original = read(store), login = read(auth);
  const { output } = run("toggle");
  expect(output).toContain("% used · ● default for new Pi sessions");
  expect(output).toContain("label=#8 · 7d 3%  │  CX 1 · 5h 24% · 7d 63%");
  expect(output).not.toMatch(/Caffeine|Keep awake|net.row.sleep/);
  expect(read(store)).toBe(original);
  expect(read(auth)).toBe(login);
  expect(statSync(join(cache, "codex.json")).mode & 0o777).toBe(0o600);
  const ids = [...new Set(Array.from(output.matchAll(/ codex switch ([a-f0-9]{64})$/gm), m => m[1]))];
  expect(ids).toHaveLength(4);
  const switched = run("codex", "switch", ids[3]);
  expect(switched.status).toBe(0);
  expect(switched.output).toContain("CX 4 · 5h 24% · 7d 63%");
  const expected = JSON.parse(original);
  expected.providers[provider].active = "work";
  expect(JSON.parse(read(store))).toEqual(expected);
  expect(run("codex", "switch", ids[0]).status).toBe(0);
  expect(JSON.parse(read(store))).toEqual(JSON.parse(original));
  expect(read(auth)).toBe(login);
  expect(read(join(dir, "calls")).trim().split("\n").sort()).toEqual(["builtin", "personal", "team", "work"]);
}, 15000);
