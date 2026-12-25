import { describe, expect, test } from "bun:test";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import {
  TextAccessStore,
  envAllowedTextRoleIds,
  envAllowedTextUserIds,
  isAuthorizedForText,
  memberHasAnyRole,
  parseUserIdArgument,
  unauthorizedTextReplyEnabled,
} from "../src/bot/text-access.ts";

const ownerId = "111111111111111111";
const friendId = "222222222222222222";
const roleId = "333333333333333333";

describe("text authorization", () => {
  test("owner, env users, and roles are authorized", () => {
    const env = {
      OWNER_DISCORD_ID: ownerId,
      ALLOWED_TEXT_USER_IDS: `${friendId}, 444444444444444444`,
      ALLOWED_TEXT_ROLE_IDS: roleId,
    };
    expect(envAllowedTextUserIds(env)).toEqual([friendId, "444444444444444444"]);
    expect(envAllowedTextRoleIds(env)).toEqual([roleId]);
    expect(isAuthorizedForText(null, ownerId, { env })).toBe(true);
    expect(isAuthorizedForText(null, friendId, { env })).toBe(true);
    expect(isAuthorizedForText(null, "555555555555555555", { env })).toBe(false);
    const roleMember = { roles: { cache: { has: (id: string) => id === roleId } } };
    expect(memberHasAnyRole(roleMember, [roleId])).toBe(true);
    expect(isAuthorizedForText(roleMember, "555555555555555555", { env })).toBe(true);
    expect(isAuthorizedForText({ roles: [roleId] }, "555555555555555555", { env })).toBe(true);
    expect(isAuthorizedForText({ roles: [] }, "555555555555555555", { env })).toBe(false);
  });

  test("daemon /access list with trimmed IDs grants text access in real time", () => {
    const target = "777777777777777777";
    expect(isAuthorizedForText(null, target, {
      ownerId,
      allowedUserIds: [` ${target} `],
      persistedUserIds: [],
      env: {},
    })).toBe(true);
    expect(isAuthorizedForText(null, target, {
      ownerId,
      allowedUserIds: ["999999999999999999"],
      persistedUserIds: [],
      env: {},
    })).toBe(false);
  });

  test("persisted allowed_users.json grants text access", () => {
    expect(isAuthorizedForText(null, friendId, { ownerId, persistedUserIds: [friendId], env: {} })).toBe(true);
    expect(isAuthorizedForText(null, friendId, { ownerId, persistedUserIds: [], env: {} })).toBe(false);
  });

  test("parses mentions and raw IDs", () => {
    expect(parseUserIdArgument(`<@${friendId}>`)).toBe(friendId);
    expect(parseUserIdArgument(`<@!${friendId}>`)).toBe(friendId);
    expect(parseUserIdArgument(friendId)).toBe(friendId);
    expect(parseUserIdArgument("bukan-id")).toBeNull();
    expect(parseUserIdArgument("")).toBeNull();
  });

  test("unauthorized reply flag defaults to true", () => {
    expect(unauthorizedTextReplyEnabled({})).toBe(true);
    expect(unauthorizedTextReplyEnabled({ UNAUTHORIZED_TEXT_REPLY: "true" })).toBe(true);
    expect(unauthorizedTextReplyEnabled({ UNAUTHORIZED_TEXT_REPLY: "false" })).toBe(false);
    expect(unauthorizedTextReplyEnabled({ UNAUTHORIZED_TEXT_REPLY: "0" })).toBe(false);
  });
});

describe("TextAccessStore", () => {
  test("persists allow and revoke to allowed_users.json", async () => {
    const dir = await mkdtemp(join(tmpdir(), "kiara-text-access-"));
    const path = join(dir, "allowed_users.json");
    try {
      const store = new TextAccessStore(path);
      await store.load();
      expect(await store.allow(friendId)).toBe(true);
      expect(await store.allow(friendId)).toBe(false);
      expect(JSON.parse(await readFile(path, "utf8"))).toEqual([friendId]);
      const reloaded = new TextAccessStore(path);
      await reloaded.load();
      expect(reloaded.persistedUserIds()).toEqual([friendId]);
      expect(await reloaded.revoke(friendId)).toBe(true);
      expect(await reloaded.revoke(friendId)).toBe(false);
      expect(JSON.parse(await readFile(path, "utf8"))).toEqual([]);
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });
});
