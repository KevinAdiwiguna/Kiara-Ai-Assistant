import { createRequire } from "node:module";

import { createBot, type Bot } from "mineflayer";

import type { DaemonClient } from "../daemon/daemon-client.ts";
import { parseChatResult } from "../daemon/protocol.ts";
import { describeError, type Logger } from "../shared/logger.ts";
import { parseTextOnlyResponse, sanitizeDSML } from "../shared/util.ts";

type AnyBot = Bot & Record<string, any>;

interface PathfinderModule {
  pathfinder: any;
  Movements: new (bot: AnyBot) => any;
  goals: any;
}

const require = createRequire(import.meta.url);
const pathfinderModule = require("mineflayer-pathfinder") as PathfinderModule;
const collectBlockModule = require("mineflayer-collectblock") as { plugin: any };
const { Vec3 } = require("vec3") as { Vec3: new (x: number, y: number, z: number) => any };

const defaultVersion = "26.1";
const defaultSessionId = "minecraft:main";
const defaultHotWindowMs = 60_000;
const maxChatLength = 240;
const collectTimeoutMs = 45_000;
const chatTimeoutMs = 120_000;

export interface MinecraftConfig {
  host: string;
  port: number;
  username: string;
  version: string;
  sessionId: string;
  hotWindowMs: number;
  ownerNames: Set<string>;
  allPlayersOwner: boolean;
  autonomyEnabled: boolean;
  autonomyIntervalMs: number;
}

export interface MinecraftControllerDeps {
  daemon: DaemonClient;
  logger: Logger;
  config: MinecraftConfig;
}

function envInt(env: NodeJS.ProcessEnv, name: string, fallback: number): number {
  const raw = env[name];
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

export function resolveMinecraftConfig(env: NodeJS.ProcessEnv = process.env): MinecraftConfig | null {
  const enabled = (env.MINECRAFT_ENABLED ?? "").trim().toLowerCase();
  if (!["true", "1", "yes", "on"].includes(enabled)) {
    return null;
  }
  const host = (env.MINECRAFT_HOST ?? "").trim() || "127.0.0.1";
  const port = envInt(env, "MINECRAFT_PORT", 25565);
  const username = (env.MINECRAFT_USERNAME ?? "").trim() || "Kiara";
  const version = (env.MINECRAFT_VERSION ?? "").trim() || defaultVersion;
  const sessionId = (env.MINECRAFT_SESSION ?? "").trim() || defaultSessionId;
  const hotWindowMs = envInt(env, "MINECRAFT_HOT_WINDOW_MS", defaultHotWindowMs);
  const rawOwners = (env.MINECRAFT_OWNER_NAMES ?? "*").trim();
  const allPlayersOwner = rawOwners === "" || rawOwners === "*";
  const ownerNames = new Set<string>();
  if (!allPlayersOwner) {
    for (const name of rawOwners.split(/[,\s]+/)) {
      const trimmed = name.trim();
      if (trimmed !== "") {
        ownerNames.add(trimmed.toLowerCase());
      }
    }
  }
  const autonomyRaw = (env.MINECRAFT_AUTONOMY_ENABLED ?? "").trim().toLowerCase();
  const autonomyEnabled = ["true", "1", "yes", "on"].includes(autonomyRaw);
  const autonomyIntervalMs = envInt(env, "MINECRAFT_AUTONOMY_INTERVAL_MS", 20_000);
  return { host, port, username, version, sessionId, hotWindowMs, ownerNames, allPlayersOwner, autonomyEnabled, autonomyIntervalMs };
}

function roundCoord(value: number): number {
  return Math.round(value * 10) / 10;
}

function chunkChat(text: string, limit: number): string[] {
  const normalized = text.replace(/\r/g, " ").replace(/\n+/g, " ").replace(/\s+/g, " ").trim();
  if (normalized === "") {
    return [];
  }
  const chunks: string[] = [];
  let remaining = normalized;
  while (remaining.length > limit) {
    let cut = remaining.lastIndexOf(" ", limit);
    if (cut < limit / 2) {
      cut = limit;
    }
    chunks.push(remaining.slice(0, cut).trim());
    remaining = remaining.slice(cut).trim();
  }
  if (remaining !== "") {
    chunks.push(remaining);
  }
  return chunks;
}

function wait(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export class MinecraftController {
  private bot: AnyBot | null = null;
  private stopped = false;
  private connecting = false;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private chatQueue: Promise<void> = Promise.resolve();
  private actionQueue: Promise<void> = Promise.resolve();
  private readonly hotUntil = new Map<string, number>();
  private autonomyTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(private readonly deps: MinecraftControllerDeps) {}

  private get config(): MinecraftConfig {
    return this.deps.config;
  }

  start(): void {
    if (this.bot !== null || this.connecting) {
      return;
    }
    this.stopped = false;
    this.connect();
    this.scheduleAutonomy(this.config.autonomyIntervalMs);
  }

  stop(): void {
    this.stopped = true;
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.autonomyTimer !== null) {
      clearTimeout(this.autonomyTimer);
      this.autonomyTimer = null;
    }
    const bot = this.bot;
    this.bot = null;
    if (bot !== null) {
      try {
        bot.removeAllListeners();
        bot.quit();
      } catch (error) {
        this.deps.logger.warn(`gagal menutup bot Minecraft: ${describeError(error)}`);
      }
    }
  }

  private scheduleReconnect(reason: string): void {
    if (this.stopped || this.reconnectTimer !== null) {
      return;
    }
    this.deps.logger.warn(`bot Minecraft terputus (${reason}); mencoba lagi dalam 5 detik`);
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      if (!this.stopped) {
        this.connect();
      }
    }, 5_000);
  }

  private connect(): void {
    if (this.stopped || this.bot !== null || this.connecting) {
      return;
    }
    this.connecting = true;
    const config = this.config;
    this.deps.logger.info(
      `bot Minecraft menghubungkan ke ${config.host}:${config.port} sebagai ${config.username} (${config.version})`,
    );
    let bot: AnyBot;
    try {
      bot = createBot({
        host: config.host,
        port: config.port,
        username: config.username,
        auth: "offline",
        version: config.version,
        checkTimeoutInterval: 60_000,
      } as any) as AnyBot;
    } catch (error) {
      this.connecting = false;
      this.scheduleReconnect(`createBot gagal: ${describeError(error)}`);
      return;
    }
    this.connecting = false;
    this.bot = bot;
    try {
      bot.loadPlugin(pathfinderModule.pathfinder);
      bot.loadPlugin(collectBlockModule.plugin);
    } catch (error) {
      this.deps.logger.warn(`gagal memuat plugin Mineflayer: ${describeError(error)}`);
    }

    bot.once("spawn", () => {
      if (this.bot !== bot) {
        return;
      }
      try {
        const movements = new pathfinderModule.Movements(bot);
        movements.canDig = true;
        movements.allowParkour = true;
        movements.allowSprinting = true;
        bot.pathfinder.setMovements(movements);
      } catch (error) {
        this.deps.logger.warn(`gagal menyiapkan pathfinder: ${describeError(error)}`);
      }
      this.deps.logger.info(`bot Minecraft ${config.username} masuk ke server`);
    });

    bot.on("chat", (username: string, message: string) => {
      void this.onChat(username, message, false);
    });
    bot.on("whisper", (username: string, message: string) => {
      void this.onChat(username, message, true);
    });
    bot.on("kicked", (reason: unknown) => {
      this.deps.logger.warn(`bot Minecraft ditendang: ${typeof reason === "string" ? reason : JSON.stringify(reason)}`);
    });
    bot.on("error", (error: Error) => {
      this.deps.logger.warn(`error bot Minecraft: ${describeError(error)}`);
    });
    bot.on("death", () => {
      this.deps.logger.info("bot Minecraft mati; menunggu respawn");
    });
    bot.once("end", (reason: string) => {
      if (this.bot === bot) {
        this.bot = null;
      }
      this.hotUntil.clear();
      this.scheduleReconnect(reason || "koneksi berakhir");
    });
  }

  private isDirectedMessage(username: string, message: string): boolean {
    if (/\bkiara\b/i.test(message)) {
      return true;
    }
    const until = this.hotUntil.get(username.toLowerCase()) ?? 0;
    return Date.now() < until;
  }

  private async onChat(username: string, message: string, whisper: boolean): Promise<void> {
    const bot = this.bot;
    if (bot === null || bot.username === username) {
      return;
    }
    const trimmed = message.trim();
    if (trimmed === "") {
      return;
    }
    const direct = whisper || this.isDirectedMessage(username, trimmed);
    if (!direct) {
      return;
    }
    const lowerName = username.toLowerCase();
    this.hotUntil.set(lowerName, Date.now() + this.config.hotWindowMs);
    this.chatQueue = this.chatQueue
      .then(() => this.processChat(username, trimmed, direct))
      .catch((error: unknown) => {
        this.deps.logger.error(`chat Minecraft gagal diproses: ${describeError(error)}`);
      });
  }

  private async processChat(username: string, message: string, direct: boolean): Promise<void> {
    const bot = this.bot;
    if (bot === null) {
      return;
    }
    const isOwner = this.config.allPlayersOwner || this.config.ownerNames.has(username.toLowerCase());
    const state = this.describeState();
    const ownerLine = this.config.allPlayersOwner
      ? "Owner Minecraft: semua pemain dianggap Owner."
      : `Username Minecraft Owner: ${[...this.config.ownerNames].join(", ")}.`;
    const systemHint = [
      "[State Minecraft]",
      state,
      "",
      ownerLine,
      "Gunakan state di atas untuk memutuskan aksi. Kamu bisa memakai minecraft_act untuk bergerak, mengikuti pemain, mengambil block, craft, menaruh block, menyerang, makan, atau chat.",
      "Saat disuruh melakukan sesuatu, LANGSUNG panggil tool; jangan cuma menceritakan rencana. Jika tool error (mis. pemain tidak ditemukan), baca pesannya, pakai username online yang benar, lalu coba lagi. Jangan mengklaim berhasil sebelum tool sukses.",
      "Gaya bermain: proaktif, ekspresif, sedikit usil dan spontan seperti teman main yang cerdas; jangan pasif cuma mengikuti terus. Jawab singkat seperti chat in-game; jangan mengulang state mentah.",
    ].join("\n");
    let resultText = "";
    try {
      const response = await this.deps.daemon.call(
        "chat",
        {
          session_id: this.config.sessionId,
          content: message,
          user_id: `minecraft:${username}`,
          user_name: username,
          is_owner: isOwner,
          is_direct_mention: direct,
          origin: "minecraft",
          system_hint: systemHint,
        },
        { timeoutMs: chatTimeoutMs, idleTimeoutMs: chatTimeoutMs },
      );
      const result = parseChatResult(response.payload);
      const rawContent = sanitizeDSML(result.content).trim();
      if (result.silent || rawContent === "" || rawContent === "[SILENT]") {
        return;
      }
      const marker = parseTextOnlyResponse(rawContent);
      resultText = (marker.textOnly ? marker.text : rawContent).trim();
      if (resultText === "" || resultText === "[SILENT]") {
        return;
      }
    } catch (error) {
      this.deps.logger.warn(`respons Minecraft gagal: ${describeError(error)}`);
      return;
    }
    const current = this.bot;
    if (current === null) {
      return;
    }
    await this.sendChat(resultText);
    this.hotUntil.set(username.toLowerCase(), Date.now() + this.config.hotWindowMs);
  }

  private async sendChat(text: string): Promise<void> {
    const bot = this.bot;
    if (bot === null) {
      return;
    }
    const chunks = chunkChat(text, maxChatLength);
    for (let index = 0; index < chunks.length; index += 1) {
      const chunk = chunks[index];
      if (chunk === undefined) {
        continue;
      }
      try {
        bot.chat(chunk);
      } catch (error) {
        this.deps.logger.warn(`gagal mengirim chat Minecraft: ${describeError(error)}`);
        return;
      }
      if (index + 1 < chunks.length) {
        await wait(350);
      }
    }
  }

  private describeState(): string {
    const bot = this.bot;
    if (bot === null || bot.entity === undefined || bot.entity === null) {
      return "Bot belum siap / belum spawn.";
    }
    const position = bot.entity.position;
    const lines = [
      `Posisi: ${roundCoord(position.x)}, ${roundCoord(position.y)}, ${roundCoord(position.z)}`,
      `Health: ${Math.round(bot.health ?? 0)}/20, Hunger: ${Math.round(bot.food ?? 0)}/20`,
    ];
    const held = bot.heldItem;
    if (held !== null && held !== undefined) {
      lines.push(`Item di tangan: ${held.name} x${held.count}`);
    }
    const inventory = bot.inventory.items() as Array<{ name: string; count: number }>;
    const inventoryText = inventory.slice(0, 30).map((item) => `${item.name} x${item.count}`).join(", ");
    lines.push(`Inventory: ${inventoryText === "" ? "kosong" : inventoryText}`);
    const players = Object.values(bot.players) as Array<{ username: string; entity?: { position: any } | null }>;
    const onlinePlayers = players
      .filter((player) => player.username !== bot.username)
      .map((player) => {
        if (player.entity === null || player.entity === undefined) {
          return `${player.username} (online, belum terlihat)`;
        }
        const distance = player.entity.position?.distanceTo(position) ?? 0;
        return `${player.username} (jarak ${roundCoord(distance)})`;
      });
    lines.push(`Pemain online: ${onlinePlayers.length > 0 ? onlinePlayers.join(", ") : "tidak ada"}`);
    if (!this.config.allPlayersOwner && this.config.ownerNames.size > 0) {
      lines.push(`Owner Minecraft: ${[...this.config.ownerNames].join(", ")}`);
    }
    const entities = Object.values(bot.entities) as Array<{ id: number; name?: string; type?: string; position?: any }>;
    const nearbyEntities = entities
      .filter((entity) => {
        if (bot.entity === undefined || entity.id === bot.entity.id) {
          return false;
        }
        if (entity.name === undefined || entity.name === "item" || entity.name === "player") {
          return false;
        }
        const distance = entity.position?.distanceTo(position) ?? 999;
        return distance <= 16;
      })
      .slice(0, 8)
      .map((entity) => `${entity.name} (${roundCoord(entity.position?.distanceTo(position) ?? 0)})`);
    lines.push(`Entity terdekat: ${nearbyEntities.length > 0 ? nearbyEntities.join(", ") : "tidak ada"}`);
    if (typeof bot.time?.timeOfDay === "number") {
      lines.push(`Waktu game: ${bot.time.timeOfDay}`);
    }
    lines.push(`Hujan: ${bot.isRaining === true ? "ya" : "tidak"}`);
    return lines.join("\n");
  }

  private onlineHumanNames(bot: AnyBot): string[] {
    return (Object.values(bot.players) as Array<{ username?: string }>)
      .map((player) => (typeof player.username === "string" ? player.username : ""))
      .filter((name) => name !== "" && name !== bot.username);
  }

  private scheduleAutonomy(delayMs: number): void {
    if (!this.config.autonomyEnabled || this.stopped || this.autonomyTimer !== null) {
      return;
    }
    this.autonomyTimer = setTimeout(() => {
      this.autonomyTimer = null;
      void this.autonomyTick();
    }, Math.max(1_000, delayMs));
  }

  private async autonomyTick(): Promise<void> {
    try {
      const bot = this.bot;
      if (!this.stopped && bot !== null && bot.entity !== undefined && bot.entity !== null) {
        const humans = this.onlineHumanNames(bot);
        if (humans.length === 0) {
          await this.runAutonomyTurn();
        } else {
          this.deps.logger.info(`minecraft autonomy: pause, pemain online: ${humans.join(", ")}`);
        }
      }
    } catch (error) {
      this.deps.logger.warn(`minecraft autonomy gagal: ${describeError(error)}`);
    } finally {
      if (!this.stopped) {
        this.scheduleAutonomy(this.config.autonomyIntervalMs);
      }
    }
  }

  private async runAutonomyTurn(): Promise<void> {
    const bot = this.bot;
    if (bot === null) {
      return;
    }
    const state = this.describeState();
    const ownerLine = this.config.allPlayersOwner
      ? "Owner Minecraft: semua pemain dianggap Owner."
      : `Username Minecraft Owner: ${[...this.config.ownerNames].join(", ")}.`;
    const systemHint = [
      "[State Minecraft]",
      state,
      "",
      ownerLine,
      "[Mode Otonom — Server Kosong]",
      "Tidak ada pemain manusia lain di server. Kamu bermain sendiri sebagai Kiara.",
      "Tujuan: main mandiri yang bermakna dan bertahap—kumpulkan resource, craft tools, bangun/rapikan tempat tinggal, eksplorasi aman, berburu mob bila perlu, dan pelajari kesalahan sebelumnya.",
      "Pilih SATU langkah kecil yang nyata dan langsung panggil tool minecraft_act. Jangan memakai minecraft_ctl/admin. Jangan mengklaim berhasil sebelum tool mengembalikan sukses.",
      "Lanjutkan rencana dari riwayat sesi. Jika aksi gagal, baca error-nya dan coba alternatif lain; jangan menyerah hanya karena satu error.",
      "Di akhir balasan tulis ringkas: 'Rencana: ... | Progres: ...' agar langkah berikutnya nyambung.",
    ].join("\n");
    try {
      const response = await this.deps.daemon.call(
        "chat",
        {
          session_id: this.config.sessionId,
          content: "[Otonomi] Server kosong. Lanjutkan aktivitas mandiri Kiara selangkah demi selangkah.",
          user_id: "minecraft:kiara",
          user_name: "Kiara",
          is_owner: true,
          is_direct_mention: true,
          origin: "minecraft",
          system_hint: systemHint,
        },
        { timeoutMs: chatTimeoutMs, idleTimeoutMs: chatTimeoutMs },
      );
      const result = parseChatResult(response.payload);
      const rawContent = sanitizeDSML(result.content).trim();
      if (result.silent || rawContent === "" || rawContent === "[SILENT]") {
        this.deps.logger.info("minecraft autonomy: memilih diam");
        return;
      }
      const marker = parseTextOnlyResponse(rawContent);
      const summary = (marker.textOnly ? marker.text : rawContent).trim();
      this.deps.logger.info(`minecraft autonomy: ${summary.slice(0, 500)}`);
    } catch (error) {
      this.deps.logger.warn(`respons autonomy gagal: ${describeError(error)}`);
    }
  }

  executeAction(rawArguments: string): Promise<string> {
    const task = this.actionQueue.then(() => this.runAction(rawArguments));
    this.actionQueue = task.then(
      () => undefined,
      () => undefined,
    );
    return task;
  }

  private requireBot(): AnyBot {
    const bot = this.bot;
    if (bot === null || bot.entity === undefined || bot.entity === null) {
      throw new Error("bot Minecraft belum terhubung ke server");
    }
    return bot;
  }

  private async runAction(rawArguments: string): Promise<string> {
    const bot = this.requireBot();
    let payload: Record<string, unknown>;
    try {
      const parsed: unknown = JSON.parse(rawArguments.trim() === "" ? "{}" : rawArguments);
      if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
        throw new Error("argumen harus object JSON");
      }
      payload = parsed as Record<string, unknown>;
    } catch (error) {
      throw new Error(`argumen minecraft_act tidak valid: ${describeError(error)}`);
    }
    const action = typeof payload.action === "string" ? payload.action.trim().toLowerCase() : "";
    const readString = (key: string): string => (typeof payload[key] === "string" ? (payload[key] as string).trim() : "");
    const readNumber = (key: string): number => {
      const value = payload[key];
      if (typeof value !== "number" || !Number.isFinite(value)) {
        throw new Error(`parameter ${key} harus berupa angka`);
      }
      return value;
    };
    const readCount = (fallback: number, max: number): number => {
      const value = payload.count;
      if (value === undefined || value === null) {
        return fallback;
      }
      if (typeof value !== "number" || !Number.isInteger(value) || value < 1) {
        throw new Error("parameter count harus bilangan bulat positif");
      }
      return Math.min(value, max);
    };

    switch (action) {
      case "status":
        return this.describeState();
      case "stop":
        await this.stopActions(bot);
        return "Semua aksi dihentikan.";
      case "follow_player": {
        const requested = readString("player");
        if (requested === "") {
          throw new Error("player wajib diisi untuk follow_player");
        }
        const resolved = this.resolveOnlinePlayer(bot, requested);
        if (resolved === null) {
          throw new Error(this.playerNotFoundMessage(bot, requested));
        }
        await this.cancelCollectTask(bot);
        bot.pathfinder.setGoal(new pathfinderModule.goals.GoalFollow(resolved.entity, 2), true);
        return `Mulai mengikuti ${resolved.username}.`;
      }
      case "move_to": {
        const x = readNumber("x");
        const y = readNumber("y");
        const z = readNumber("z");
        await this.cancelCollectTask(bot);
        bot.pathfinder.setGoal(new pathfinderModule.goals.GoalNear(x, y, z, 2));
        return `Bergerak ke ${roundCoord(x)}, ${roundCoord(y)}, ${roundCoord(z)}.`;
      }
      case "collect_block": {
        const blockName = readString("block");
        if (blockName === "") {
          throw new Error("block wajib diisi untuk collect_block");
        }
        const blockDef = bot.registry.blocksByName[blockName];
        if (blockDef === undefined) {
          throw new Error(`block tidak dikenal: ${blockName}`);
        }
        const count = readCount(1, 32);
        // Hentikan follow/goal lama agar bot benar-benar berhenti mengikuti
        // pemain dan mulai mengumpulkan resource.
        await this.stopActions(bot);
        const positions = bot.findBlocks({ matching: blockDef.id, maxDistance: 32, count }) as Array<any>;
        if (positions.length === 0) {
          throw new Error(`tidak menemukan ${blockName} dalam jarak 32 blok. Pemain online: ${this.onlinePlayerNames(bot).join(", ") || "tidak ada"}`);
        }
        const blocks = positions.map((pos) => bot.blockAt(pos)).filter((block: any) => block !== null && block !== undefined);
        if (blocks.length === 0) {
          throw new Error(`block ${blockName} tidak bisa diakses`);
        }
        const collectPromise = bot.collectBlock.collect(blocks, { ignoreNoPath: true });
        await Promise.race([
          collectPromise,
          wait(collectTimeoutMs).then(() => {
            throw new Error(`collect_block ${blockName} melewati batas waktu ${collectTimeoutMs / 1000} detik`);
          }),
        ]);
        const inventoryCount = (bot.inventory.items() as Array<any>)
          .filter((item) => item.name === blockName || item.name.includes(blockName.replace(/^oak_log$/, "log")))
          .reduce((total, item) => total + Number(item.count ?? 0), 0);
        return `Selesai mengambil ${blockName} (target ${blocks.length} blok; inventory sekarang ${inventoryCount}).`;
      }
      case "craft_item": {
        const itemName = readString("item");
        if (itemName === "") {
          throw new Error("item wajib diisi untuk craft_item");
        }
        const itemDef = bot.registry.itemsByName[itemName];
        if (itemDef === undefined) {
          throw new Error(`item tidak dikenal: ${itemName}`);
        }
        await this.stopActions(bot);
        let table: any = null;
        let recipes = bot.recipesFor(itemDef.id, null, 1, null) as Array<any>;
        if (recipes.length === 0) {
          const tableDef = bot.registry.blocksByName.crafting_table;
          if (tableDef !== undefined) {
            table = bot.findBlock({ matching: tableDef.id, maxDistance: 4 });
          }
          if (table !== null && table !== undefined) {
            recipes = bot.recipesFor(itemDef.id, null, 1, table) as Array<any>;
          }
        }
        if (recipes.length === 0) {
          throw new Error(`tidak ada resep craft untuk ${itemName} dengan bahan tersedia`);
        }
        const count = readCount(1, 64);
        await bot.craft(recipes[0], count, table);
        return `Selesai craft ${itemName} x${count}.`;
      }
      case "place_block": {
        const itemName = readString("item") || readString("block");
        if (itemName === "") {
          throw new Error("item wajib diisi untuk place_block");
        }
        const x = readNumber("x");
        const y = readNumber("y");
        const z = readNumber("z");
        const item = (bot.inventory.items() as Array<any>).find((entry) => entry.name === itemName);
        if (item === undefined) {
          throw new Error(`item ${itemName} tidak ada di inventory`);
        }
        await this.stopActions(bot);
        const targetPos = new Vec3(Math.floor(x), Math.floor(y), Math.floor(z));
        const target = bot.blockAt(targetPos);
        if (target !== null && target !== undefined && target.name !== "air" && target.name !== "cave_air") {
          throw new Error(`posisi ${targetPos.x},${targetPos.y},${targetPos.z} sudah terisi ${target.name}`);
        }
        const reference = bot.blockAt(new Vec3(targetPos.x, targetPos.y - 1, targetPos.z));
        if (reference === null || reference === undefined || reference.name === "air") {
          throw new Error("tidak ada block penyangga di bawah posisi target");
        }
        await bot.equip(item, "hand");
        await bot.placeBlock(reference, new Vec3(0, 1, 0));
        return `Menaruh ${itemName} di ${targetPos.x},${targetPos.y},${targetPos.z}.`;
      }
      case "equip_item": {
        const itemName = readString("item");
        if (itemName === "") {
          throw new Error("item wajib diisi untuk equip_item");
        }
        const item = (bot.inventory.items() as Array<any>).find((entry) => entry.name === itemName);
        if (item === undefined) {
          throw new Error(`item ${itemName} tidak ada di inventory`);
        }
        await bot.equip(item, "hand");
        return `Memegang ${itemName}.`;
      }
      case "eat": {
        const requested = readString("item");
        const foodNames = new Set([
          "bread", "apple", "carrot", "baked_potato", "cooked_beef", "cooked_porkchop",
          "cooked_chicken", "cooked_mutton", "golden_apple", "melon_slice", "sweet_berries",
        ]);
        const item = (bot.inventory.items() as Array<any>).find((entry) => (
          requested !== "" ? entry.name === requested : foodNames.has(entry.name)
        ));
        if (item === undefined) {
          throw new Error(requested !== "" ? `makanan ${requested} tidak ada di inventory` : "tidak ada makanan di inventory");
        }
        await bot.equip(item, "hand");
        await bot.consume();
        return `Makan ${item.name}.`;
      }
      case "attack_nearest": {
        const entityFilter = readString("entity").toLowerCase();
        const entities = Object.values(bot.entities) as Array<any>;
        const candidates = entities
          .filter((entity) => {
            if (entity === bot.entity || entity.name === undefined || entity.name === "item" || entity.name === "player") {
              return false;
            }
            if (entityFilter !== "" && String(entity.name).toLowerCase() !== entityFilter) {
              return false;
            }
            const distance = entity.position?.distanceTo(bot.entity.position) ?? 999;
            return distance <= 6;
          })
          .sort((left, right) => (
            (left.position?.distanceTo(bot.entity.position) ?? 999) - (right.position?.distanceTo(bot.entity.position) ?? 999)
          ));
        const target = candidates[0];
        if (target === undefined) {
          throw new Error(entityFilter !== "" ? `tidak ada ${entityFilter} dalam jarak 6 blok` : "tidak ada entity untuk diserang");
        }
        await this.stopActions(bot);
        await bot.lookAt(target.position.offset(0, 1, 0));
        bot.attack(target);
        return `Menyerang ${target.name}.`;
      }
      case "look_at": {
        const playerName = readString("player");
        if (playerName !== "") {
          const resolved = this.resolveOnlinePlayer(bot, playerName);
          if (resolved === null) {
            throw new Error(this.playerNotFoundMessage(bot, playerName));
          }
          await bot.lookAt(resolved.entity.position.offset(0, 1.6, 0));
          return `Melihat ke ${resolved.username}.`;
        }
        const x = readNumber("x");
        const y = readNumber("y");
        const z = readNumber("z");
        await bot.lookAt(new Vec3(x, y, z));
        return `Melihat ke ${roundCoord(x)}, ${roundCoord(y)}, ${roundCoord(z)}.`;
      }
      case "chat": {
        const message = readString("message");
        if (message === "") {
          throw new Error("message wajib diisi untuk chat");
        }
        await this.sendChat(message);
        return "Pesan dikirim ke chat Minecraft.";
      }
      default:
        throw new Error(`action minecraft_act tidak dikenal: ${action || "(kosong)"}`);
    }
  }

  private async cancelCurrentGoal(bot: AnyBot): Promise<void> {
    try {
      bot.pathfinder.setGoal(null);
    } catch {
      // ignorable
    }
  }

  private async cancelCollectTask(bot: AnyBot): Promise<void> {
    try {
      await bot.collectBlock.cancelTask();
    } catch {
      // ignorable
    }
  }

  private async stopActions(bot: AnyBot): Promise<void> {
    await this.cancelCurrentGoal(bot);
    try {
      bot.clearControlStates();
    } catch {
      // ignorable
    }
    await this.cancelCollectTask(bot);
  }

  private onlinePlayerNames(bot: AnyBot): string[] {
    return (Object.values(bot.players) as Array<{ username: string }>)
      .map((player) => player.username)
      .filter((name) => name !== bot.username && typeof name === "string" && name.trim() !== "");
  }

  private resolveOnlinePlayer(bot: AnyBot, rawName: string): { username: string; entity: any } | null {
    const requested = rawName.trim();
    if (requested === "") {
      return null;
    }
    const players = Object.values(bot.players) as Array<{ username: string; entity?: any | null }>;
    const online = players.filter((player) => player.username !== bot.username && player.entity !== null && player.entity !== undefined);
    const findEntity = (name: string): { username: string; entity: any } | null => {
      const player = online.find((entry) => entry.username.toLowerCase() === name.toLowerCase());
      return player === undefined ? null : { username: player.username, entity: player.entity };
    };
    const direct = findEntity(requested);
    if (direct !== null) {
      return direct;
    }
    // Owner di Discord/voice sering dipanggil "Kevin"/"Pin", sedangkan username
    // Minecraft-nya bisa berbeda. Petakan alias itu ke username Owner yang dikonfigurasi.
    const lower = requested.toLowerCase();
    if ((lower === "kevin" || lower === "pin" || lower === "owner" || lower === "aku") && this.config.ownerNames.size === 1) {
      const ownerName = [...this.config.ownerNames][0];
      if (ownerName !== undefined) {
        const mapped = findEntity(ownerName);
        if (mapped !== null) {
          return mapped;
        }
      }
    }
    return null;
  }

  private playerNotFoundMessage(bot: AnyBot, requested: string): string {
    const names = this.onlinePlayerNames(bot);
    const online = names.length > 0 ? names.join(", ") : "tidak ada";
    return `pemain "${requested}" tidak ditemukan atau belum terlihat. Pemain online: ${online}. Gunakan username persis dari daftar itu.`;
  }
}
