// Keep Pi credentials and the entire HTTP exchange on this side of the pipe.
// Only the projection built by snapshot() goes to SketchyBar's net helper.
import { createHash } from "node:crypto";
import { join } from "node:path";

const provider = "openai-codex";
interface Credential {
  type: string;
  accountId?: string;
  access?: string;
  expires?: number;
}
interface State {
  active?: string;
  accounts: Record<string, Credential>;
}
interface Window {
  used: number;
  reset?: number;
}
interface Usage {
  five?: Window;
  week?: Window;
  issue?: string;
}

// A name reused for a different account must not inherit the old click or quota.
function key(name: string | undefined, login?: Credential) {
  return createHash("sha256").update(JSON.stringify([name, login?.accountId])).digest("hex");
}

function problem(login?: Credential): string | undefined {
  if (!login) return "not signed in";
  if (login.type !== "oauth" || !login.access || /\s/.test(login.access) || !Number.isFinite(login.expires)) return "invalid login";
  if (login.expires! <= Date.now()) return "expired";
  if (typeof login.accountId !== "string" || !login.accountId || /\s/.test(login.accountId)) return "no account ID";
}

function object(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" ? value as Record<string, unknown> : {};
}

// A weekly-only plan can return its week in primary_window. Never infer the
// duration from the field's position, or substitute zero for a missing number.
export function windows(data: unknown): Usage {
  const body = object(data);
  const limits = object(body.rate_limit ?? body.rate_limits);
  const usage: Usage = {};
  for (const value of [limits.primary_window ?? limits.primary, limits.secondary_window ?? limits.secondary]) {
    const w = object(value);
    const slot = w.limit_window_seconds === 18000 ? "five" : w.limit_window_seconds === 604800 ? "week" : undefined;
    if (!slot) continue;
    const left = w.percent_left ?? w.remaining_percent;
    const used = w.used_percent ?? (typeof left === "number" ? 100 - left : undefined);
    if (typeof used !== "number" || !Number.isFinite(used) || used < 0 || used > 100) continue;
    const reset = w.reset_at ?? (typeof w.reset_time_ms === "number" ? w.reset_time_ms / 1000 : undefined);
    usage[slot] = { used };
    if (typeof reset === "number" && Number.isSafeInteger(Math.floor(reset)) && reset > 0) usage[slot].reset = Math.floor(reset);
  }
  return usage.five || usage.week ? usage : { issue: "usage unavailable" };
}

async function usage(login: Credential): Promise<Usage> {
  try {
    const response = await fetch("https://chatgpt.com/backend-api/wham/usage", {
      redirect: "error", signal: AbortSignal.timeout(6000),
      headers: {
        Authorization: `Bearer ${login.access}`, "ChatGPT-Account-Id": login.accountId!,
        Accept: "application/json", Origin: "https://chatgpt.com", Referer: "https://chatgpt.com/", "User-Agent": "Mozilla/5.0",
      },
    });
    if (response.status === 429) return { issue: "rate limited" };
    if (response.status === 401 || response.status === 403) return { issue: "login rejected" };
    if (response.ok) return windows(await response.json());
  } catch {
    // Neither HTTP errors nor thrown messages are safe to display.
  }
  return { issue: "usage unavailable" };
}

async function snapshot(root: string, action: string, ids: string[]) {
  const { getAgentDir } = await import(join(root, "dist/config.js"));
  const { ReadOnlyAuthStorage } = await import(join(root, "dist/core/auth-storage.js"));
  const dir = getAgentDir();
  const src = join(dir, "npm/node_modules/@narumitw/pi-accounts/src");
  const { AccountStore, ACCOUNTS_FILE } = await import(join(src, "account-store.ts"));
  const { FileAccountStorageBackend } = await import(join(src, "storage.ts"));
  if (ACCOUNTS_FILE !== "pi-accounts.json" || !AccountStore.prototype.updateProvider || !ReadOnlyAuthStorage.prototype.read) {
    throw new TypeError("Unsupported Pi accounts");
  }
  // The default constructor migrates legacy files. Use only the canonical backend.
  const store = new AccountStore(new FileAccountStorageBackend(join(dir, ACCOUNTS_FILE)));
  let builtin: Credential | undefined;
  let invalid = false;
  try {
    builtin = await new ReadOnlyAuthStorage(join(dir, "auth.json")).read(provider);
  } catch {
    invalid = true;
  }
  let error: string | undefined;
  if (action === "switch") {
    try {
      await store.updateProvider(provider, (state: State) => {
        // Resolve the key again under pi-accounts' own lock, never by row number.
        if (ids[0] === key(undefined, builtin)) return { ...state, active: undefined };
        const name = Object.keys(state.accounts).find(n => key(n, state.accounts[n]) === ids[0]);
        if (!name) throw new RangeError("Account changed");
        return { ...state, active: name };
      });
    } catch {
      error = "switch failed";
    }
  }
  const state: State = store.read().providers[provider] ?? { accounts: {} };
  const accounts = await Promise.all([undefined, ...Object.keys(state.accounts).sort()].map(async name => {
    const login = name === undefined ? builtin : state.accounts[name];
    const id = key(name, login);
    const issue = name === undefined && invalid ? "invalid login" : problem(login);
    return {
      id, name: name ?? "Pi login", active: name === state.active, issue,
      usage: action === "usage" && ids.includes(id) && !issue && login ? await usage(login) : undefined,
    };
  }));
  return { accounts, error };
}

if (import.meta.main) {
  try {
    const [, , root, action, ...ids] = process.argv;
    console.log(JSON.stringify(await snapshot(root, action, ids)));
  } catch {
    // Import and parse errors can include input text. Never relay them.
    process.exitCode = 1;
  }
}
