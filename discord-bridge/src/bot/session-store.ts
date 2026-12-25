import { randomUUID } from "node:crypto";
import { mkdir, readFile, rename, rm, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { basename, dirname, join } from "node:path";

export interface BridgeState {
  activeSessions: Record<string, string>;
}

function statePath(): string {
  return process.env.KIARA_BRIDGE_STATE ?? join(homedir(), ".local", "share", "kiara-agent", "discord-bridge-state.json");
}

export async function loadBridgeState(): Promise<BridgeState> {
  try {
    const raw = await readFile(statePath(), "utf8");
    const parsed = JSON.parse(raw) as unknown;
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
      return { activeSessions: {} };
    }
    const source = (parsed as { activeSessions?: unknown }).activeSessions;
    const activeSessions: Record<string, string> = {};
    if (typeof source === "object" && source !== null && !Array.isArray(source)) {
      for (const [key, value] of Object.entries(source as Record<string, unknown>)) {
        if (typeof key === "string" && key !== "" && typeof value === "string" && value.trim() !== "") {
          activeSessions[key] = value.trim();
        }
      }
    }
    return { activeSessions };
  } catch {
    return { activeSessions: {} };
  }
}

export async function saveBridgeState(state: BridgeState): Promise<void> {
  const path = statePath();
  const directory = dirname(path);
  await mkdir(directory, { recursive: true });
  const tempPath = join(directory, `.${basename(path)}.${process.pid}.${randomUUID()}.tmp`);
  try {
    await writeFile(tempPath, `${JSON.stringify(state, null, 2)}\n`, { mode: 0o600 });
    await rename(tempPath, path);
  } catch (error) {
    await rm(tempPath, { force: true }).catch(() => undefined);
    throw error;
  }
}
