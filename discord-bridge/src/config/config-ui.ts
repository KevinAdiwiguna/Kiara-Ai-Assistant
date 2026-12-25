import { configFields, configGroups, type ConfigField, type ConfigGroup } from "./config-schema.ts";
import { describeError } from "../shared/logger.ts";
import { parseConfigEntries, type ConfigEntry, type DaemonMessage } from "../daemon/protocol.ts";

export interface ConfigUiDaemon {
  call(type: string, payload?: unknown, options?: { timeoutMs?: number }): Promise<DaemonMessage>;
}

export interface ConfigSnapshot {
  ok: true;
  fetchedAt: string;
  groups: ConfigGroup[];
  fields: ConfigField[];
  entries: ConfigEntry[];
}

export interface ConfigUpdate {
  key: string;
  value: string;
}

export interface ConfigUpdateResult {
  key: string;
  ok: boolean;
  error?: string;
}

export interface ConfigUpdateResponse {
  ok: boolean;
  results: ConfigUpdateResult[];
}

const otherGroup: ConfigGroup = {
  id: "other",
  title: "Pengaturan lain",
  description: "Key tambahan yang dikembalikan daemon dan belum punya tampilan khusus.",
};

export function buildConfigSnapshot(entries: ConfigEntry[], fetchedAt = new Date().toISOString()): ConfigSnapshot {
  const entryByKey = new Map(entries.map((entry) => [entry.key, entry]));
  const fields: ConfigField[] = [];
  const orderedEntries: ConfigEntry[] = [];
  const knownKeys = new Set<string>();

  for (const field of configFields) {
    knownKeys.add(field.key);
    const entry = entryByKey.get(field.key);
    if (entry === undefined) {
      continue;
    }
    fields.push({ ...field, sensitive: field.sensitive || entry.sensitive });
    orderedEntries.push(entry);
  }

  const unknownEntries = entries
    .filter((entry) => !knownKeys.has(entry.key))
    .sort((left, right) => left.key.localeCompare(right.key));
  for (const entry of unknownEntries) {
    fields.push({
      key: entry.key,
      group: otherGroup.id,
      label: entry.key,
      description: "Pengaturan tambahan dari daemon.",
      kind: entry.sensitive ? "password" : "text",
      sensitive: entry.sensitive,
    });
    orderedEntries.push(entry);
  }

  const groups = unknownEntries.length > 0 ? [...configGroups, otherGroup] : [...configGroups];
  return {
    ok: true,
    fetchedAt,
    groups,
    fields,
    entries: orderedEntries,
  };
}

export async function loadConfigSnapshot(daemon: ConfigUiDaemon): Promise<ConfigSnapshot> {
  const message = await daemon.call("config_get", {}, { timeoutMs: 8000 });
  return buildConfigSnapshot(parseConfigEntries(message.payload));
}

export function normalizeConfigUpdates(raw: unknown): ConfigUpdate[] | null {
  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) {
    return null;
  }
  const updates = (raw as Record<string, unknown>).updates;
  if (!Array.isArray(updates) || updates.length === 0 || updates.length > configFields.length + 64) {
    return null;
  }
  const byKey = new Map<string, string>();
  for (const item of updates) {
    if (typeof item !== "object" || item === null || Array.isArray(item)) {
      return null;
    }
    const record = item as Record<string, unknown>;
    const key = typeof record.key === "string" ? record.key.trim() : "";
    if (key === "" || typeof record.value !== "string") {
      return null;
    }
    byKey.set(key, record.value);
  }
  return [...byKey.entries()].map(([key, value]) => ({ key, value }));
}

export async function updateConfigEntries(
  daemon: ConfigUiDaemon,
  updates: ConfigUpdate[],
): Promise<ConfigUpdateResponse> {
  const results: ConfigUpdateResult[] = [];
  for (const update of updates) {
    try {
      await daemon.call(
        "config_set",
        { key: update.key, value: update.value },
        { timeoutMs: 8000 },
      );
      results.push({ key: update.key, ok: true });
    } catch (error) {
      results.push({ key: update.key, ok: false, error: describeError(error) });
    }
  }
  return {
    ok: results.every((result) => result.ok),
    results,
  };
}

export function createConfigUiHandler(daemon: ConfigUiDaemon) {
  return {
    getConfig: () => loadConfigSnapshot(daemon),
    updateConfig: (updates: ConfigUpdate[]) => updateConfigEntries(daemon, updates),
  };
}
