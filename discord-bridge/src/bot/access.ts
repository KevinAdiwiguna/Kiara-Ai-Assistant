export interface AccessControl {
  userIds: string[];
  allowedChannelIds?: string[];
}

export function parseAllowedUserIds(raw: string): string[] {
  const parts = raw.split(/[\s,;]+/);
  const ids: string[] = [];
  const seen = new Set<string>();
  for (const part of parts) {
    const id = part.trim();
    if (id === "" || seen.has(id)) {
      continue;
    }
    seen.add(id);
    ids.push(id);
  }
  return ids;
}

export function normalizeAllowedChannelIds(ids: Iterable<string>): string[] {
  const normalized: string[] = [];
  const seen = new Set<string>();
  for (const raw of ids) {
    const id = String(raw ?? "").trim();
    if (id === "" || seen.has(id)) {
      continue;
    }
    seen.add(id);
    normalized.push(id);
  }
  return normalized;
}

export function allowedChannelIds(access: AccessControl): string[] {
  return normalizeAllowedChannelIds(access.allowedChannelIds ?? []);
}

export function isChannelAllowed(
  ids: Iterable<string> | null | undefined,
  channelId: string,
  isDM: boolean,
): boolean {
  if (isDM) {
    return true;
  }
  const allowed = normalizeAllowedChannelIds(ids ?? []);
  if (allowed.length === 0) {
    return true;
  }
  return allowed.includes(channelId.trim());
}

export interface GuildAllowedChannelUpdate {
  next: string[];
  replaced: string[];
  alreadyAllowed: boolean;
}

export async function applyGuildAllowedChannelUpdate(
  currentIds: Iterable<string>,
  targetId: string,
  isChannelInGuild: (channelId: string) => Promise<boolean> | boolean,
): Promise<GuildAllowedChannelUpdate> {
  const current = normalizeAllowedChannelIds(currentIds);
  const target = targetId.trim();
  if (target === "") {
    return { next: current, replaced: [], alreadyAllowed: false };
  }

  const replaced: string[] = [];
  for (const id of current) {
    if (id === target) {
      continue;
    }
    if (await isChannelInGuild(id)) {
      replaced.push(id);
    }
  }

  const alreadyAllowed = current.includes(target);
  if (replaced.length === 0) {
    return {
      next: alreadyAllowed ? current : [...current, target],
      replaced: [],
      alreadyAllowed,
    };
  }

  const replacedSet = new Set(replaced);
  const next: string[] = [];
  let targetPlaced = false;
  for (const id of current) {
    if (id === target) {
      next.push(id);
      targetPlaced = true;
      continue;
    }
    if (replacedSet.has(id)) {
      if (!alreadyAllowed && !targetPlaced) {
        next.push(target);
        targetPlaced = true;
      }
      continue;
    }
    next.push(id);
  }
  if (!targetPlaced) {
    next.push(target);
  }
  return { next, replaced, alreadyAllowed };
}

export function formatAllowedUserIds(ids: string[]): string {
  return ids.join(", ");
}

export function isValidDiscordUserId(value: string): boolean {
  return /^\d{17,20}$/.test(value.trim());
}

export function normalizeAllowedUserIds(ids: string[]): string[] {
  const normalized: string[] = [];
  const seen = new Set<string>();
  for (const raw of ids) {
    const id = raw.trim();
    if (id === "" || seen.has(id)) {
      continue;
    }
    seen.add(id);
    normalized.push(id);
  }
  return normalized;
}

export function allowedUserIds(access: AccessControl): string[] {
  return normalizeAllowedUserIds(access.userIds);
}

export function isAllowedUser(access: AccessControl, userId: string): boolean {
  return allowedUserIds(access).includes(userId.trim());
}

export function resolveOwnerId(access: AccessControl): string {
  const configured = (process.env.OWNER_DISCORD_ID ?? "").trim();
  if (configured !== "") {
    return configured;
  }
  return allowedUserIds(access)[0] ?? "";
}

export function resolveOwnerName(): string {
  const configured = (process.env.OWNER_NAME ?? "").trim();
  return configured !== "" ? configured : "Kevin";
}

export function isOwnerUser(access: AccessControl, userId: string): boolean {
  const ownerId = resolveOwnerId(access);
  return ownerId !== "" && ownerId === userId.trim();
}

export function isOwner(access: AccessControl, userId: string): boolean {
  return isOwnerUser(access, userId);
}
