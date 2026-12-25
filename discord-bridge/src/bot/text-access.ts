import { mkdir, readFile, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { dirname, join } from "node:path";

import { isValidDiscordUserId, normalizeAllowedUserIds, parseAllowedUserIds } from "./access.ts";

export interface RoleCollectionLike {
  has?: (id: string) => boolean;
  cache?: {
    has?: (id: string) => boolean;
    values?: () => Iterable<unknown>;
  };
  [Symbol.iterator]?: () => Iterable<unknown>;
}

export interface TextMemberLike {
  roles?: RoleCollectionLike | string[] | null;
}

export interface TextAuthOptions {
  ownerId?: string;
  persistedUserIds?: Iterable<string>;
  allowedUserIds?: Iterable<unknown>;
  env?: Record<string, string | undefined>;
}

function normalizeDiscordId(value: unknown): string {
  return String(value ?? "").trim();
}

function matchesAnyId(id: string, values: Iterable<unknown> | undefined): boolean {
  if (values === undefined) {
    return false;
  }
  for (const raw of values) {
    if (normalizeDiscordId(raw) === id) {
      return true;
    }
  }
  return false;
}

export function allowedUsersPath(): string {
  const configured = (process.env.KIARA_ALLOWED_USERS_FILE ?? "").trim();
  if (configured !== "") {
    return configured;
  }
  return join(homedir(), ".local", "share", "kiara-agent", "allowed_users.json");
}

export function parseTextIdList(raw: string | undefined): string[] {
  return normalizeAllowedUserIds(parseAllowedUserIds(raw ?? ""));
}

export function envAllowedTextUserIds(env: Record<string, string | undefined> = process.env): string[] {
  return parseTextIdList(env.ALLOWED_TEXT_USER_IDS);
}

export function envAllowedTextRoleIds(env: Record<string, string | undefined> = process.env): string[] {
  return parseTextIdList(env.ALLOWED_TEXT_ROLE_IDS);
}

export function unauthorizedTextReplyEnabled(env: Record<string, string | undefined> = process.env): boolean {
  const raw = (env.UNAUTHORIZED_TEXT_REPLY ?? "").trim().toLowerCase();
  if (raw === "") {
    return true;
  }
  return raw !== "false" && raw !== "0" && raw !== "no" && raw !== "off";
}

function collectRoleIds(source: unknown): Set<string> {
  const ids = new Set<string>();
  if (source === null || source === undefined) {
    return ids;
  }
  if (typeof source === "object" && Symbol.iterator in source) {
    for (const item of source as Iterable<unknown>) {
      if (typeof item === "string" && item.trim() !== "") {
        ids.add(item.trim());
        continue;
      }
      if (typeof item === "object" && item !== null && "id" in item) {
        const value = (item as { id?: unknown }).id;
        if (typeof value === "string" && value.trim() !== "") {
          ids.add(value.trim());
        }
      }
    }
  }
  return ids;
}

export function memberHasAnyRole(member: TextMemberLike | null | undefined, roleIds: Iterable<string>): boolean {
  const targets = [...roleIds].map((id) => id.trim()).filter((id) => id !== "");
  if (targets.length === 0 || member === null || member === undefined) {
    return false;
  }
  const roles = member.roles;
  if (roles === null || roles === undefined) {
    return false;
  }
  if (Array.isArray(roles)) {
    const owned = new Set(roles.map((id) => String(id).trim()));
    return targets.some((id) => owned.has(id));
  }
  for (const target of targets) {
    if (roles.has?.(target) === true) {
      return true;
    }
    if (roles.cache?.has?.(target) === true) {
      return true;
    }
  }
  const fromCache = roles.cache?.values === undefined ? new Set<string>() : collectRoleIds(roles.cache.values());
  const fromDirect = roles[Symbol.iterator] === undefined ? new Set<string>() : collectRoleIds(roles);
  for (const target of targets) {
    if (fromCache.has(target) || fromDirect.has(target)) {
      return true;
    }
  }
  return false;
}

export function isAuthorizedForText(
  member: TextMemberLike | null | undefined,
  authorId: string,
  options: TextAuthOptions = {},
): boolean {
  const id = normalizeDiscordId(authorId);
  if (id === "") {
    return false;
  }
  const env = options.env ?? process.env;
  const ownerId = normalizeDiscordId(options.ownerId ?? env.OWNER_DISCORD_ID ?? "");
  if (ownerId !== "" && id === ownerId) {
    return true;
  }
  const envUsers = envAllowedTextUserIds(env).map(normalizeDiscordId);
  if (envUsers.includes(id)) {
    return true;
  }
  if (matchesAnyId(id, options.allowedUserIds)) {
    return true;
  }
  if (matchesAnyId(id, options.persistedUserIds)) {
    return true;
  }
  const roleIds = envAllowedTextRoleIds(env).map(normalizeDiscordId);
  return memberHasAnyRole(member, roleIds);
}

export function parseUserIdArgument(raw: string): string | null {
  const trimmed = normalizeDiscordId(raw);
  if (trimmed === "") {
    return null;
  }
  const mention = /^<@!?(\d{17,20})>$/.exec(trimmed);
  const candidate = mention?.[1] ?? trimmed;
  return isValidDiscordUserId(candidate) ? candidate : null;
}

export async function loadAllowedTextUserIds(path = allowedUsersPath()): Promise<string[]> {
  try {
    const raw = await readFile(path, "utf8");
    const parsed: unknown = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      return normalizeAllowedUserIds(
        parsed
          .filter((item): item is string | number => typeof item === "string" || typeof item === "number")
          .map((item) => normalizeDiscordId(item)),
      );
    }
    if (typeof parsed === "object" && parsed !== null && "userIds" in parsed) {
      const source = (parsed as { userIds?: unknown }).userIds;
      if (Array.isArray(source)) {
        return normalizeAllowedUserIds(
          source
            .filter((item): item is string | number => typeof item === "string" || typeof item === "number")
            .map((item) => normalizeDiscordId(item)),
        );
      }
    }
    return [];
  } catch {
    return [];
  }
}

export async function saveAllowedTextUserIds(ids: string[], path = allowedUsersPath()): Promise<void> {
  const normalized = normalizeAllowedUserIds(ids);
  await mkdir(dirname(path), { recursive: true });
  await writeFile(path, `${JSON.stringify(normalized, null, 2)}\n`, { mode: 0o600 });
}

export class TextAccessStore {
  private persisted = new Set<string>();

  constructor(readonly filePath: string = allowedUsersPath()) {}

  async load(): Promise<void> {
    const ids = await loadAllowedTextUserIds(this.filePath);
    this.persisted = new Set(ids);
  }

  persistedUserIds(): string[] {
    return [...this.persisted];
  }

  async allow(userId: string): Promise<boolean> {
    const normalized = normalizeDiscordId(userId);
    if (this.persisted.has(normalized)) {
      return false;
    }
    this.persisted.add(normalized);
    await saveAllowedTextUserIds([...this.persisted], this.filePath);
    return true;
  }

  async revoke(userId: string): Promise<boolean> {
    const normalized = normalizeDiscordId(userId);
    if (!this.persisted.delete(normalized)) {
      return false;
    }
    await saveAllowedTextUserIds([...this.persisted], this.filePath);
    return true;
  }
}
