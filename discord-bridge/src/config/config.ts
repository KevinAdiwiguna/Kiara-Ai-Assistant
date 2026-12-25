import { normalizeAllowedChannelIds, normalizeAllowedUserIds, parseAllowedUserIds } from "../bot/access.ts";
import type { DaemonClient } from "../daemon/daemon-client.ts";
import { parseConfigEntries } from "../daemon/protocol.ts";

const tokenKey = "discord_token";
const allowedUsersKey = "discord_allowed_user_ids";
const legacyAllowedUserKey = "discord_allowed_user_id";
const allowedChannelsKey = "discord_allowed_channel_ids";

export interface DiscordConfig {
  token: string;
  allowedUserIds: string[];
  allowedChannelIds: string[];
}

export function parseAllowedChannelIds(raw: string): string[] {
  return normalizeAllowedChannelIds(raw.split(/[\s,;]+/));
}

export async function fetchDiscordConfig(client: DaemonClient): Promise<DiscordConfig> {
  const message = await client.call(
    "config_get",
    { keys: [tokenKey, allowedUsersKey, legacyAllowedUserKey, allowedChannelsKey], reveal: true },
    { timeoutMs: 8000 },
  );
  const entries = parseConfigEntries(message.payload);
  const values = new Map<string, string>();
  for (const entry of entries) {
    values.set(entry.key, entry.value);
  }
  const primary = parseAllowedUserIds(values.get(allowedUsersKey) ?? "");
  const fallback = normalizeAllowedUserIds([
    ...parseAllowedUserIds(values.get(legacyAllowedUserKey) ?? ""),
    ...parseAllowedUserIds(process.env.DISCORD_ALLOWED_USER_ID ?? ""),
  ]);
  return {
    token: (values.get(tokenKey) ?? "").trim(),
    allowedUserIds: primary.length > 0 ? primary : fallback,
    allowedChannelIds: parseAllowedChannelIds(values.get(allowedChannelsKey) ?? ""),
  };
}

export async function updateDiscordAllowedUserIds(client: DaemonClient, ids: string[]): Promise<void> {
  await client.call(
    "config_set",
    { key: allowedUsersKey, value: ids.join(", ") },
    { timeoutMs: 8000 },
  );
}

export async function updateDiscordAllowedChannelIds(client: DaemonClient, ids: string[]): Promise<void> {
  await client.call(
    "config_set",
    { key: allowedChannelsKey, value: normalizeAllowedChannelIds(ids).join(", ") },
    { timeoutMs: 8000 },
  );
}
