import { DiscordBot } from "./bot/bot.ts";
import { isTerminalBackgroundStatus } from "./daemon/background-task.ts";
import { fetchDiscordConfig, type DiscordConfig } from "./config/config.ts";
import { startControlServer } from "./config/control-server.ts";
import type { AccessControl } from "./bot/access.ts";
import { resolveOwnerId, resolveOwnerName } from "./bot/access.ts";
import { DaemonClient } from "./daemon/daemon-client.ts";
import { createLogger, describeError } from "./shared/logger.ts";
import { createConfigUiHandler } from "./config/config-ui.ts";
import { parseBackgroundTaskEvent, parseConfigUpdated, parseDiscordMusicCommand, parseDiscordVoiceCommand, parseMinecraftActionCommand } from "./daemon/protocol.ts";
import type { DiscordMusicCommand, DiscordMusicResultPayload, DiscordVoiceCommand, MinecraftActionCommand } from "./daemon/protocol.ts";
import { elevenLabsConfigKeys } from "./voice/tts.ts";
import { MinecraftController, resolveMinecraftConfig } from "./minecraft/minecraft.ts";
import { sleep } from "./shared/util.ts";

const socketPath = process.env.KIARA_SOCKET ?? "/tmp/kiara-agent.sock";
const reconnectDelayMs = 3000;
const controlHost = (process.env.KIARA_BRIDGE_HTTP_HOST ?? "127.0.0.1").trim() || "127.0.0.1";
const parsedControlPort = Number.parseInt(process.env.KIARA_BRIDGE_HTTP_PORT ?? "7985", 10);
const controlPort = Number.isFinite(parsedControlPort) && parsedControlPort > 0 ? parsedControlPort : 7985;

const logger = createLogger("bridge");
const daemon = new DaemonClient(socketPath, createLogger("socket"));
const configUi = createConfigUiHandler(daemon);
const access: AccessControl = { userIds: [], allowedChannelIds: [] };

let bot: DiscordBot | null = null;
let activeToken = "";
let minecraft: MinecraftController | null = null;
let shuttingDown = false;
let reconnecting = false;
let syncChain: Promise<void> = Promise.resolve();
let controlServer: ReturnType<typeof startControlServer> | null = null;

async function waitForDaemon(): Promise<void> {
  for (;;) {
    if (shuttingDown) {
      return;
    }
    try {
      await daemon.connect();
      logger.info(`terhubung ke daemon di ${socketPath}`);
      return;
    } catch (error) {
      logger.warn(`daemon belum tersedia: ${describeError(error)}`);
      await sleep(reconnectDelayMs);
    }
  }
}

async function stopBot(reason: string): Promise<void> {
  const instance = bot;
  if (instance === null) {
    return;
  }
  bot = null;
  logger.info(`menghentikan bot Discord: ${reason}`);
  try {
    await instance.stop();
  } catch (error) {
    logger.warn(`gagal menghentikan bot: ${describeError(error)}`);
  }
}

async function applyConfig(): Promise<void> {
  let config: DiscordConfig;
  try {
    config = await fetchDiscordConfig(daemon);
  } catch (error) {
    logger.warn(`gagal membaca konfigurasi dari daemon: ${describeError(error)}`);
    return;
  }

  access.userIds = config.allowedUserIds;
  access.allowedChannelIds = config.allowedChannelIds;
  const ownerId = resolveOwnerId(access);
  if (ownerId === "") {
    logger.warn("OWNER_DISCORD_ID belum diatur dan daftar user kosong; semua peserta dianggap Guest");
  } else {
    logger.info(`owner Discord: ${resolveOwnerName()} (${ownerId})`);
  }

  if (config.token === "") {
    if (bot !== null) {
      await stopBot("discord_token dikosongkan");
    }
    if (activeToken !== "") {
      logger.info("discord_token kosong; standby menunggu token dari CLI");
    }
    activeToken = "";
    return;
  }

  if (bot !== null && config.token === activeToken) {
    return;
  }

  if (bot !== null) {
    await stopBot("token Discord diperbarui");
  }

  activeToken = config.token;
  const instance = new DiscordBot({
    daemon,
    access,
    logger: createLogger("discord"),
  });
  try {
    await instance.start(config.token);
    bot = instance;
    logger.info("bridge Discord siap menerima pesan");
    void instance.recoverBackgroundJobs();
  } catch (error) {
    logger.error(`login Discord gagal: ${describeError(error)}`);
    await instance.stop().catch(() => undefined);
    logger.warn("bot tidak berjalan; perbarui discord_token untuk mencoba lagi");
  }
}

async function handleVoiceCommand(command: DiscordVoiceCommand): Promise<void> {
  const instance = bot;
  if (instance === null) {
    logger.warn("perintah voice dari daemon diabaikan: bot Discord belum berjalan");
    return;
  }
  if (command.action === "join") {
    logger.info(`bergabung ke voice channel ${command.voiceChannelId} lewat permintaan chat`);
    await instance.joinVoice(command.guildId, command.textChannelId, command.voiceChannelId);
    return;
  }
  logger.info("keluar dari voice channel lewat permintaan chat");
  await instance.leaveVoice();
}

async function handleMusicCommand(command: DiscordMusicCommand): Promise<void> {
  logger.info(`perintah musik ${command.action} diterima untuk guild ${command.guildId}`);
  const instance = bot;
  let result: DiscordMusicResultPayload;
  if (instance === null) {
    result = {
      requestId: command.requestId,
      ok: false,
      message: "Bot Discord belum berjalan, perintah musik tidak bisa dijalankan.",
      playing: "",
      paused: false,
      volume: 0,
      queue: [],
    };
  } else {
    result = await instance.controlMusic(command);
  }
  if (result.ok) {
    logger.info(`perintah musik ${command.action} berhasil: ${result.message}`);
  } else {
    logger.warn(`perintah musik ${command.action} gagal: ${result.message}`);
  }
  try {
    await daemon.call(
      "music_result",
      {
        request_id: result.requestId,
        ok: result.ok,
        message: result.message,
        playing: result.playing,
        paused: result.paused,
        volume: result.volume,
        queue: result.queue,
      },
      { timeoutMs: 8000 },
    );
  } catch (error) {
    logger.warn(`gagal mengirim hasil perintah musik: ${describeError(error)}`);
  }
}

async function handleMinecraftAction(command: MinecraftActionCommand): Promise<void> {
  const instance = minecraft;
  let ok = true;
  let output = "";
  let error = "";
  if (instance === null) {
    ok = false;
    error = "bot Minecraft belum aktif";
  } else {
    try {
      output = await instance.executeAction(command.arguments);
    } catch (actionError) {
      ok = false;
      error = describeError(actionError);
      logger.warn(`aksi Minecraft gagal: ${error}`);
    }
  }
  try {
    await daemon.call(
      "minecraft_action_result",
      { request_id: command.requestId, ok, output, error },
      { timeoutMs: 8000 },
    );
  } catch (sendError) {
    logger.warn(`gagal mengirim hasil aksi Minecraft: ${describeError(sendError)}`);
  }
}

function scheduleConfigSync(reason: string): void {
  syncChain = syncChain
    .then(async () => {
      if (shuttingDown) {
        return;
      }
      logger.info(`sinkronisasi konfigurasi: ${reason}`);
      await applyConfig();
    })
    .catch((error: unknown) => {
      logger.error(`sinkronisasi konfigurasi gagal: ${describeError(error)}`);
    });
}

async function acknowledgeBackgroundJob(jobId: string): Promise<void> {
  try {
    await daemon.call("background_ack", { job_ids: [jobId] }, { timeoutMs: 5000 });
  } catch (error) {
    logger.warn(`gagal mengonfirmasi laporan background ${jobId}: ${describeError(error)}`);
  }
}

async function reconnect(): Promise<void> {
  if (reconnecting || shuttingDown) {
    return;
  }
  reconnecting = true;
  try {
    await waitForDaemon();
    if (bot !== null) {
      void bot.recoverBackgroundJobs();
    }
    scheduleConfigSync("koneksi daemon pulih");
  } finally {
    reconnecting = false;
  }
}

async function shutdown(signal: string): Promise<void> {
  if (shuttingDown) {
    return;
  }
  shuttingDown = true;
  logger.info(`menerima ${signal}; menutup bridge`);
  if (controlServer !== null) {
    controlServer.close();
    controlServer = null;
  }
  minecraft?.stop();
  minecraft = null;
  await stopBot("shutdown");
  daemon.close();
  process.exit(0);
}

function installSignalHandlers(): void {
  process.on("SIGINT", () => {
    void shutdown("SIGINT");
  });
  process.on("SIGTERM", () => {
    void shutdown("SIGTERM");
  });
}

async function main(): Promise<void> {
  installSignalHandlers();
  await waitForDaemon();

  const minecraftConfig = resolveMinecraftConfig();
  if (minecraftConfig !== null) {
    minecraft = new MinecraftController({
      daemon,
      logger: createLogger("minecraft"),
      config: minecraftConfig,
    });
    minecraft.start();
  }

  controlServer = startControlServer(
    controlHost,
    controlPort,
    {
      getVoiceStatus: async () => {
        const instance = bot;
        if (instance === null) {
          return {
            owner_in_voice: false,
            bot_in_voice: false,
            bot_in_owner_voice: false,
            owner_voice_guild_id: "",
            owner_voice_channel_id: "",
            guild_id: "",
            channel_id: "",
            is_speaking: false,
            last_owner_activity_at: "",
            session_duration_minutes: 0,
            session_id: "",
          };
        }
        return instance.getVoiceStatus();
      },
      pushProactiveSpeech: async (text, guildId) => {
        const instance = bot;
        if (instance === null) {
          return { ok: false, sent: false, message: "Bot Discord belum berjalan" };
        }
        return instance.pushProactiveSpeech(text, guildId);
      },
      autoJoinOwner: async () => {
        const instance = bot;
        if (instance === null) {
          return {
            ok: false,
            joined: false,
            guild_id: "",
            channel_id: "",
            message: "Bot Discord belum berjalan",
          };
        }
        return instance.autoJoinOwner();
      },
      configUi,
      getObservability: () => {
        const instance = bot;
        if (instance === null) {
          return {
            ok: false,
            generatedAt: new Date().toISOString(),
            totalSamples: 0,
            sampleLimit: 200,
            metrics: {},
            recent: [],
          };
        }
        return instance.getVoiceObservability();
      },
    },
    logger,
  );

  daemon.onEvent((message) => {
    if (message.type === "background_task") {
      const event = parseBackgroundTaskEvent(message.payload);
      if (event === null) {
        logger.warn("payload background_task tidak valid");
        return;
      }
      const instance = bot;
      if (instance === null) {
        if (event.status === "completed" || event.status === "failed") {
          logger.warn(
            `event background_task ${event.jobId} (${event.status}) diabaikan: bot belum berjalan`,
          );
        }
        return;
      }
      if (!instance.handleBackgroundTaskEvent(event)) {
        logger.info(
          `event background_task ${event.jobId} status=${event.status} sesi=${event.sessionId} tidak ada tujuan pengiriman`,
        );
        return;
      }
      if (isTerminalBackgroundStatus(event.status)) {
        void acknowledgeBackgroundJob(event.jobId);
      }
      return;
    }
    if (message.type === "discord_voice_command") {
      const command = parseDiscordVoiceCommand(message.payload);
      if (command === null) {
        logger.warn("payload discord_voice_command tidak valid");
        return;
      }
      void handleVoiceCommand(command).catch((error: unknown) => {
        logger.error(`perintah voice gagal: ${describeError(error)}`);
      });
      return;
    }
    if (message.type === "discord_music_command") {
      const command = parseDiscordMusicCommand(message.payload);
      if (command === null) {
        logger.warn("payload discord_music_command tidak valid");
        return;
      }
      void handleMusicCommand(command).catch((error: unknown) => {
        logger.error(`perintah musik gagal: ${describeError(error)}`);
      });
      return;
    }
    if (message.type === "minecraft_action") {
      const command = parseMinecraftActionCommand(message.payload);
      if (command === null) {
        logger.warn("payload minecraft_action tidak valid");
        return;
      }
      void handleMinecraftAction(command).catch((error: unknown) => {
        logger.error(`aksi Minecraft gagal diproses: ${describeError(error)}`);
      });
      return;
    }
    if (message.type !== "config_updated") {
      return;
    }
    const change = parseConfigUpdated(message.payload);
    if (change === null) {
      return;
    }
    if (change.key.startsWith("tts_") || elevenLabsConfigKeys.includes(change.key)) {
      const instance = bot;
      if (instance !== null) {
        instance.refreshVoiceTTSConfig(`config ${change.key} berubah`);
      }
      return;
    }
    if (
      change.key !== "discord_token" &&
      change.key !== "discord_allowed_user_ids" &&
      change.key !== "discord_allowed_user_id" &&
      change.key !== "discord_allowed_channel_ids"
    ) {
      return;
    }
    scheduleConfigSync(`config ${change.key} berubah`);
  });

  daemon.onDisconnect(() => {
    logger.warn("koneksi ke daemon terputus; mencoba menyambung ulang");
    void reconnect();
  });

  syncChain = applyConfig();
  await syncChain;
}

void main().catch((error: unknown) => {
  logger.error(`bridge berhenti: ${describeError(error)}`);
  process.exit(1);
});
