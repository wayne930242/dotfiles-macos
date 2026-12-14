import { afterEach, beforeEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, symlinkSync, utimesSync, writeFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join } from "node:path";
import { windows } from "./codex";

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
  script("bun", 'printf "%s\\n" "$@" >> "$HOME/argv"\n"$REAL_BUN" --preload "$HOME/offline.ts" "$@" | tee -a "$HOME/projection"');
  writeFileSync(join(dir, "offline.ts"), `
    import { appendFileSync } from 'node:fs';
    globalThis.fetch = async (url, init) => {
      const headers = new Headers(init.headers);
      const id = headers.get('ChatGPT-Account-Id')?.replace(/^tenant-/, '');
      if (url !== 'https://chatgpt.com/backend-api/wham/usage' || init.redirect !== 'error' ||
          headers.get('Authorization') !== 'Bearer canary-' + id) throw Error('canary-request');
      appendFileSync(process.env.HOME + '/calls', id + '\\n');
      if (id === 'team') return new Response('canary-limit', { status: 429 });
      if (id === 'bad') throw Error('canary-network');
      return Response.json({ extra: 'canary-body', rate_limit: {
        primary_window: { limit_window_seconds: 604800, used_percent: 63, reset_at: Math.floor(Date.now()/1000) + 7200 },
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
  return invoke("", ...args);
}

function invoke(sender: string, ...args: string[]) {
  writeFileSync(log, "");
  const result = Bun.spawnSync([net, ...args], { cwd: dir, timeout: 12000, env: {
    SENDER: sender,
    HOME: dir, PI_CODING_AGENT_DIR: agent, REAL_BUN: process.execPath,
    PATH: `${dir}/bin:${dir}/.local/bin:${process.env.PATH}:/opt/homebrew/bin:/usr/local/bin`,
    CCSWITCH_BIN: join(dir, "bin/ccswitch"),
  }});
  const output = read(log);
  const projection = [output, result.stdout, result.stderr, ...[join(cache, "codex.json"), join(dir, "argv"), join(dir, "projection")]
    .map(path => existsSync(path) ? read(path) : "")].join("\n");
  expect(projection).not.toMatch(/canary-|tenant-|access|refresh_token|accountId/);
  return { output, status: result.exitCode };
}

test("Codex popup uses Pi's default for new sessions and preserves the other settings", () => {
  const original = read(store), login = read(auth);
  const { output } = run("toggle");
  expect(output).toContain("label=● Default for new Pi sessions");
  expect(output).toContain("label=#8 · 7d 3% │ CX 1 · 7d 63% · 5h 24%");
  expect(output).not.toMatch(/Caffeine|Keep awake|net.row.sleep/);
  expect(output).toContain(`label=${"team".padEnd(24)}rate limited`);
  expect(output).toMatch(/label=Pi login {16}7d  63% ↻\S+ +5h  24%/);
  expect(output).toContain("label.color=YELLOW");
  expect(output).toContain(" claude switch 8");
  expect(output).toContain(" claude dashboard");
  expect(read(store)).toBe(original);
  expect(read(auth)).toBe(login);
  expect(statSync(join(cache, "codex.json")).mode & 0o777).toBe(0o600);
  const ids = [...new Set(Array.from(output.matchAll(/ codex switch ([a-f0-9]{64})$/gm), m => m[1]))];
  expect(ids).toHaveLength(4);
  const switched = run("codex", "switch", ids[3]);
  expect(switched.status).toBe(0);
  expect(switched.output).toContain("CX 4 · 7d 63% · 5h 24%");
  const expected = JSON.parse(original);
  expected.providers[provider].active = "work";
  expect(JSON.parse(read(store))).toEqual(expected);
  expect(run("codex", "switch", ids[0]).status).toBe(0);
  expect(JSON.parse(read(store))).toEqual(JSON.parse(original));
  expect(read(auth)).toBe(login);
  run("toggle"); // close, then reopen after changing the default in Pi
  save(store, expected);
  expect(run("toggle").output).toContain("CX 4 · 7d 63% · 5h 24%");
  expect(read(join(dir, "calls")).trim().split("\n").sort()).toEqual(["builtin", "personal", "team", "work"]);
}, 15000);

test("a stale click follows the same account, never the old row or a replacement", () => {
  const { output } = run("toggle");
  const ids = [...new Set(Array.from(output.matchAll(/ codex switch ([a-f0-9]{64})$/gm), m => m[1]))];
  const data = JSON.parse(read(store));
  const accounts = data.providers[provider].accounts;
  delete accounts.personal;
  save(store, data);
  const rejected = run("codex", "switch", ids[1]);
  expect(rejected.status).not.toBe(0);
  expect(rejected.output).toContain("switch failed");
  expect(JSON.parse(read(store))).toEqual(data);
  expect(run("codex", "switch", ids[3]).output).toContain("CX 3 · 7d 63% · 5h 24%");
  data.providers[provider].active = "work";
  accounts.team = credential("different");
  save(store, data);
  expect(run("codex", "switch", ids[2]).status).not.toBe(0);
  expect(run("codex", "switch", "bad;name").status).not.toBe(0);
  expect(JSON.parse(read(store))).toEqual(data);
}, 15000);

test("invalid, missing and expired credentials never fetch, and failure stays local", () => {
  const data = fixture();
  data.providers[provider].accounts.work.expires = 1;
  data.providers[provider].accounts.personal.accountId = "";
  data.providers[provider].accounts.team = credential("bad");
  save(store, data);
  save(auth, { [provider]: { type: "oauth", access: "canary-invalid" } });
  const { output } = run("toggle");
  expect(output).toContain("CX 1 · invalid login");
  expect(output).toContain(`label=${"work".padEnd(24)}expired`);
  expect(output).toContain(`label=${"personal".padEnd(24)}no account ID`);
  expect(output).toContain(`label=${"team".padEnd(24)}usage unavailable`);
  expect(read(join(dir, "calls"))).toBe("bad\n");
  run("toggle");
  rmSync(auth);
  expect(run("toggle").output).toContain("CX 1 · not signed in");
  expect(existsSync(auth)).toBe(false);
  run("toggle");
  save(store, { version: 2, providers: { [provider]: { secret: "canary-secret" } } });
  const unsupported = run("toggle");
  expect(unsupported.output).toContain("#8 · 7d 3% │ CX · Pi accounts unavailable");
  expect(read(join(cache, "codex.json"))).not.toContain("active");
  expect(read(store)).toContain("canary-secret");
}, 15000);

test("a failed Pi list hides the old default but preserves samples, failures and limits", () => {
  const original = read(store);
  run("toggle");
  const calls = read(join(dir, "calls"));
  run("toggle");
  save(store, { version: 2, providers: {} });
  expect(run("toggle").output).toContain("CX · Pi accounts unavailable");
  expect(read(join(cache, "codex.json"))).not.toContain("active");
  run("toggle");
  writeFileSync(store, original);
  const recovered = run("toggle").output;
  expect(recovered).toContain("CX 1 · 7d 63% · 5h 24%");
  expect(recovered).toContain(`label=${"team".padEnd(24)}rate limited`);
  expect(read(join(dir, "calls"))).toBe(calls);
}, 15000);

const batch = [
  { num: "1", email: "a@x", active: true, usage: { seven_day: { utilization: 12 } } },
  { num: "2", email: "b@x", active: false, usage: { seven_day: { utilization: 34, resets_at: "2099-01-01T00:00:00Z" } } },
];

function fakeClaude() {
  save(join(dir, "batch"), batch);
  writeFileSync(join(dir, "list"), "  1: a@x (active)\n  2: b@x\n");
  script("ccswitch", `case "$1" in
    --help) echo --json ;;
    --list) cat "$HOME/list" ;;
    --switch-to) [[ "$2" == 2 ]]; printf '  1: a@x\\n  2: b@x (active)\\n' > "$HOME/list" ;;
    --json)
      echo batch >> "$HOME/batches"
      if [[ -e "$HOME/overlap" ]]; then
        rm "$HOME/overlap"
        SENDER=system_woke "$HOME/helpers/bin/net" event
        "$HOME/helpers/bin/net" claude switch 2
      fi
      cat "$HOME/batch" ;;
    *) exit 1 ;;
  esac`);
}

test("overlapping wake, switch, popup, redraw and reload share one usage attempt", () => {
  fakeClaude();
  writeFileSync(join(dir, "overlap"), "");
  expect(run("event").status).toBe(0);
  expect(run("event").output).toContain("#2 · 7d 34%"); // The slower batch still said #1.
  run("toggle");
  const tick = run("event").output;
  expect(tick).toMatch(/--set\nnet.row.codex.0\nlabel=Pi login .*↻/);
  expect(tick).toMatch(/--set\nnet.row.claude.1\nlabel=b@x .*↻/);
  expect(tick).not.toMatch(/--remove|--add|net.row.qr/);
  run("toggle");
  writeFileSync(join(dir, "list"), "  1: new@x\n  2: a@x\n  3: b@x (active)\n");
  const moved = run("toggle").output;
  expect(moved).toContain("#3 · 7d 34%");
  expect(moved).toMatch(/label=new@x +usage unavailable/);
  expect(moved).toMatch(/label=a@x +7d +12%/);
  for (const sender of ["forced", "system_woke", "system_woke", "routine"]) expect(invoke(sender, "event").status).toBe(0);
  expect(read(join(dir, "batches"))).toBe("batch\n");
  expect(read(join(dir, "calls")).trim().split("\n").sort()).toEqual(["builtin", "personal", "team", "work"]);
}, 25000);

test("Claude failed batches wait 15 minutes and any rate limit holds the whole batch for an hour", () => {
  fakeClaude();
  const stamp = join(cache, "claude.fetched");
  function elapsed(minutes: number) {
    const when = new Date(Date.now() - minutes * 60000);
    utimesSync(stamp, when, when);
    invoke("system_woke", "event");
    return read(join(dir, "batches")).trim().split("\n").length;
  }
  rmSync(join(dir, "batch"));
  expect(run("event").status).not.toBe(0);
  save(join(dir, "batch"), [...batch, { num: 3, email: "c@x", error: "usage: rate limited (429)" }]);
  expect(elapsed(14)).toBe(1);
  expect(elapsed(15)).toBe(2);
  expect(elapsed(59)).toBe(2);
  expect(elapsed(60)).toBe(3);
}, 15000);

test("usage belongs to the actual duration, including a weekly-only plan and a real zero", () => {
  const primary = (value: unknown) => windows({ rate_limit: { primary_window: value } });
  expect(primary({ limit_window_seconds: 604800, used_percent: 0, reset_at: 1900000000 }))
    .toEqual({ week: { used: 0, reset: 1900000000 } });
  expect(primary({ limit_window_seconds: 18000, remaining_percent: 21 })).toEqual({ five: { used: 79 } });
  for (const invalid of [undefined, null, -1, 101, "0", false, {}, NaN, Infinity]) {
    expect(primary({ limit_window_seconds: 18000, used_percent: invalid })).toEqual({ issue: "usage unavailable" });
  }
  expect(primary({ limit_window_seconds: 42, used_percent: 23 })).toEqual({ issue: "usage unavailable" });
  expect(primary({ used_percent: 23 })).toEqual({ issue: "usage unavailable" });
});
