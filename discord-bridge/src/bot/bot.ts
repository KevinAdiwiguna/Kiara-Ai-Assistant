import { Client, GatewayIntentBits, MessageFlags, Partials, SlashCommandBuilder } from "discord.js";
import type { ChatInputCommandInteraction, Guild, Interaction, Message, SendableChannels } from "discord.js";

import {
  allowedChannelIds,
  allowedUserIds,
  applyGuildAllowedChannelUpdate,
  isAllowedUser,
  isChannelAllowed,
  isOwnerUser,
  isValidDiscordUserId,
  resolveOwnerId,
  resolveOwnerName,
  type AccessControl,
} from "./access.ts";
import { downloadDiscordAttachments, formatAttachmentMessage } from "./attachments.ts";
import { updateDiscordAllowedChannelIds, updateDiscordAllowedUserIds } from "../config/config.ts";
import { formatBackgroundFollowUp, isBackgroundCancelCommand, isReportableBackgroundStatus } from "../daemon/background-task.ts";
import type { AutoJoinResult, ProactiveSpeechResult, VoiceStatusPayload } from "../config/control-server.ts";
import type { DaemonClient } from "../daemon/daemon-client.ts";
import { shouldProcessTextMessage } from "./gatekeeper.ts";
import {
  TextAccessStore,
  envAllowedTextRoleIds,
  envAllowedTextUserIds,
  isAuthorizedForText,
  parseUserIdArgument,
  unauthorizedTextReplyEnabled,
} from "./text-access.ts";
import { createLogger, describeError, type Logger } from "../shared/logger.ts";
import {
  MessageIdDeduplicator,
  classifyEmptyMessage,
  formatMessageDiagnostic,
  pickMentionOnlyReply,
  stripBotMention,
} from "./message-guard.ts";
import { parseBackgroundCancelResult, parseBackgroundTaskList, parseChatResult, parseSessionPayload, parseSessionsPayload } from "../daemon/protocol.ts";
import type { BackgroundTaskEvent, CharacterState, ChatProgress, DiscordMusicCommand, DiscordMusicResultPayload } from "../daemon/protocol.ts";
import { textSessionId, voiceSessionId } from "./session-keys.ts";
import { loadBridgeState, saveBridgeState } from "./session-store.ts";
import { extractSfxTags } from "../voice/soundboard.ts";
import { withTypingIndicator } from "./typing.ts";
import { formatReplyReference, isSilentResponse, parseTextOnlyResponse, sanitizeDSML, splitMessage, truncate } from "../shared/util.ts";
import { VoiceController } from "../voice/voice.ts";

const maxMessageLength = 1900;
const chatIdleTimeoutMs = 120_000;
const progressStatusDelayMs = 2_000;
const progressStatusEditIntervalMs = 4_000;
const characterMoodValues = ["netral", "santai", "usil", "serius", "fokus", "bete_ringan"] as const;

function isCharacterMood(value: string): boolean {
  return (characterMoodValues as readonly string[]).includes(value);
}

function formatCharacterTimestamp(raw: string): string {
  const trimmed = raw.trim();
  if (trimmed === "") {
    return "belum tercatat";
  }
  const parsed = new Date(trimmed);
  if (Number.isNaN(parsed.getTime())) {
    return trimmed;
  }
  return `${parsed.toISOString().slice(0, 16).replace("T", " ")} UTC`;
}

function formatCharacterSummary(state: CharacterState): string {
  const moodLine = `Mood: ${state.mood || "netral"}${state.moodReason ? ` — ${state.moodReason}` : ""}`;
  const styleLine = state.learnedStyle.length > 0 ? state.learnedStyle.join("; ") : "-";
  const jokesLine = state.runningJokes.length > 0 ? state.runningJokes.join("; ") : "-";
  return truncate(
    [
      moodLine,
      `Closeness: ${state.closeness}/100`,
      `Gaya dipelajari: ${styleLine}`,
      `Running jokes: ${jokesLine}`,
    ].join("\n"),
    maxMessageLength,
  );
}

export interface BotDependencies {
  daemon: DaemonClient;
  access: AccessControl;
  logger: Logger;
}

interface ChatContext {
  guildId: string;
  channelId: string;
  userVoiceChannelId: string;
}

interface SenderIdentity {
  userId: string;
  userName: string;
  isOwner: boolean;
}

export class DiscordBot {
  private readonly client: Client;
  private readonly voice: VoiceController;
  private readonly activeSessions = new Map<string, string>();
  private readonly channelQueues = new Map<string, Promise<void>>();
  private readonly reportedBackgroundJobs = new Set<string>();
  private readonly messageDeduplicator = new MessageIdDeduplicator();
  private readonly textAccess = new TextAccessStore();
  private lastOwnerActivityAt = 0;
  private ownerVoiceJoinedAt = 0;

  constructor(private readonly deps: BotDependencies) {
    this.client = new Client({
      intents: [
        GatewayIntentBits.Guilds,
        GatewayIntentBits.GuildMessages,
        GatewayIntentBits.GuildVoiceStates,
        GatewayIntentBits.DirectMessages,
        GatewayIntentBits.MessageContent,
      ],
      partials: [Partials.Channel],
    });
    this.voice = new VoiceController({
      daemon: deps.daemon,
      access: deps.access,
      logger: createLogger("voice"),
      onOwnerActivity: () => {
        this.lastOwnerActivityAt = Date.now();
      },
    });

    this.client.on("messageCreate", (message) => {
      void this.onMessage(message).catch((error: unknown) => {
        this.deps.logger.error(`handler messageCreate gagal: ${describeError(error)}`);
      });
    });
    this.client.on("interactionCreate", (interaction) => {
      void this.onInteraction(interaction);
    });
    this.client.on("voiceStateUpdate", (oldState, newState) => {
      const ownerId = resolveOwnerId(this.deps.access);
      if (ownerId === "" || newState.id !== ownerId) {
        return;
      }
      if (newState.channelId === null) {
        this.ownerVoiceJoinedAt = 0;
        return;
      }
      if (oldState.channelId === null) {
        this.ownerVoiceJoinedAt = Date.now();
      }
    });
    this.client.on("error", (error) => {
      deps.logger.error(`discord client: ${describeError(error)}`);
    });
    this.client.on("warn", (warning) => {
      deps.logger.warn(`discord client: ${warning}`);
    });
  }

  async start(token: string): Promise<void> {
    await this.loadSessionState();
    await this.textAccess.load();
    await this.client.login(token);
    const ownerId = resolveOwnerId(this.deps.access);
    if (ownerId !== "") {
      for (const guild of this.client.guilds.cache.values()) {
        const voiceState = guild.voiceStates.cache.get(ownerId);
        if (voiceState?.channelId !== null && voiceState?.channelId !== undefined) {
          this.ownerVoiceJoinedAt = Date.now();
          break;
        }
      }
    }
    const tag = this.client.user?.tag ?? "tidak diketahui";
    this.deps.logger.info(`login sebagai ${tag}`);
    await this.registerSlashCommands();
  }

  async stop(): Promise<void> {
    await this.voice.leave();
    this.client.destroy();
  }

  async joinVoice(guildId: string, textChannelId: string, voiceChannelId: string): Promise<void> {
    await this.performJoinVoice(guildId, textChannelId, voiceChannelId);
  }

  private async performJoinVoice(guildId: string, textChannelId: string, voiceChannelId: string): Promise<void> {
    const guild = await this.client.guilds.fetch(guildId).catch(() => null);
    if (guild === null) {
      this.deps.logger.warn(`guild ${guildId} tidak ditemukan`);
      return;
    }
    const textChannel = await guild.channels.fetch(textChannelId).catch(() => null);
    if (textChannel === null || !textChannel.isSendable()) {
      this.deps.logger.warn(`text channel ${textChannelId} tidak bisa dikirimi pesan`);
      return;
    }
    if (!this.isSendableChannelAllowed(textChannel)) {
      this.deps.logger.warn(`join voice dibatalkan: text channel ${textChannelId} tidak ada di allowlist`);
      return;
    }
    const targetChannelId = await this.latestAllowedVoiceChannelId(guildId, voiceChannelId);
    if (targetChannelId === "") {
      await safeSend(textChannel, "Kamu belum masuk ke voice channel mana pun.");
      return;
    }
    const voiceChannel = await guild.channels.fetch(targetChannelId).catch(() => null);
    if (voiceChannel === null || !voiceChannel.isVoiceBased()) {
      await safeSend(textChannel, "Voice channel tidak ditemukan atau sudah tidak tersedia.");
      return;
    }

    await this.voice.joinTarget({
      guildId: guild.id,
      guild,
      adapterCreator: guild.voiceAdapterCreator,
      channel: textChannel,
      voiceChannelId: voiceChannel.id,
      voiceChannelName: voiceChannel.name,
      sessionId: this.resolveSessionId(textChannel.id, false),
    });
  }

  async leaveVoice(): Promise<void> {
    await this.voice.leave();
  }

  refreshVoiceTTSConfig(reason: string): void {
    this.voice.invalidateTTSProvider(reason);
  }

  getVoiceObservability() {
    return this.voice.getVoiceObservability();
  }

  async getVoiceStatus(): Promise<VoiceStatusPayload> {
    const now = Date.now();
    const lastActivity = this.lastOwnerActivityAt > 0 ? new Date(this.lastOwnerActivityAt).toISOString() : "";
    const ownerId = resolveOwnerId(this.deps.access);
    const voiceState = this.voice.state;
    const ownerVoice = await this.findOwnerVoiceChannel(ownerId);
    const ownerInVoice = ownerVoice !== null;
    const botInVoice = voiceState !== null;
    const botInOwnerVoice = ownerVoice !== null && voiceState !== null
      && voiceState.guildId === ownerVoice.guildId
      && voiceState.voiceChannelId === ownerVoice.channelId;
    if (ownerInVoice) {
      if (this.ownerVoiceJoinedAt === 0) {
        this.ownerVoiceJoinedAt = now;
      }
    } else if (this.ownerVoiceJoinedAt !== 0) {
      this.ownerVoiceJoinedAt = 0;
    }
    const durationMinutes = ownerInVoice && this.ownerVoiceJoinedAt > 0
      ? Math.max(0, Math.floor((now - this.ownerVoiceJoinedAt) / 60000))
      : 0;
    let sessionId = "";
    if (botInOwnerVoice && voiceState !== null) {
      sessionId = voiceState.sessionId;
    } else if (ownerVoice !== null) {
      sessionId = voiceSessionId(ownerVoice.guildId);
    } else if (voiceState !== null) {
      sessionId = voiceState.sessionId;
    }
    return {
      owner_in_voice: ownerInVoice,
      bot_in_voice: botInVoice,
      bot_in_owner_voice: botInOwnerVoice,
      owner_voice_guild_id: ownerVoice?.guildId ?? "",
      owner_voice_channel_id: ownerVoice?.channelId ?? "",
      guild_id: ownerVoice?.guildId ?? voiceState?.guildId ?? "",
      channel_id: ownerVoice?.channelId ?? voiceState?.voiceChannelId ?? "",
      is_speaking: this.voice.speaking,
      last_owner_activity_at: lastActivity,
      session_duration_minutes: durationMinutes,
      session_id: sessionId,
    };
  }

  async autoJoinOwner(): Promise<AutoJoinResult> {
    try {
      const ownerId = resolveOwnerId(this.deps.access);
      if (ownerId === "") {
        return {
          ok: false,
          joined: false,
          guild_id: "",
          channel_id: "",
          message: "Owner Discord belum diatur",
        };
      }
      const ownerVoice = await this.findOwnerVoiceChannel(ownerId);
      if (ownerVoice === null) {
        return {
          ok: false,
          joined: false,
          guild_id: "",
          channel_id: "",
          message: "Owner tidak sedang berada di voice channel",
        };
      }
      const current = this.voice.state;
      if (
        this.voice.active
        && current !== null
        && current.guildId === ownerVoice.guildId
        && current.voiceChannelId === ownerVoice.channelId
      ) {
        return {
          ok: true,
          joined: true,
          guild_id: ownerVoice.guildId,
          channel_id: ownerVoice.channelId,
          message: "Kiara sudah berada di voice channel Owner",
        };
      }
      const guild = await this.client.guilds.fetch(ownerVoice.guildId)
        .catch(() => this.client.guilds.cache.get(ownerVoice.guildId) ?? null);
      if (guild === null) {
        return {
          ok: false,
          joined: false,
          guild_id: ownerVoice.guildId,
          channel_id: ownerVoice.channelId,
          message: "Guild Discord untuk voice channel Owner tidak ditemukan",
        };
      }
      const voiceChannel = await guild.channels.fetch(ownerVoice.channelId).catch(() => null);
      if (voiceChannel === null || !voiceChannel.isVoiceBased()) {
        return {
          ok: false,
          joined: false,
          guild_id: ownerVoice.guildId,
          channel_id: ownerVoice.channelId,
          message: "Voice channel Owner tidak ditemukan atau sudah tidak tersedia",
        };
      }
      const preferredTextChannelId = current !== null && current.guildId === ownerVoice.guildId
        ? current.textChannelId
        : "";
      const textChannel = await this.findAutoJoinTextChannel(guild, preferredTextChannelId);
      if (textChannel === null) {
        return {
          ok: false,
          joined: false,
          guild_id: ownerVoice.guildId,
          channel_id: ownerVoice.channelId,
          message: "Tidak ada text channel yang bisa dipakai untuk bergabung",
        };
      }
      await this.voice.joinTarget({
        guildId: guild.id,
        guild,
        adapterCreator: guild.voiceAdapterCreator,
        channel: textChannel,
        voiceChannelId: voiceChannel.id,
        voiceChannelName: voiceChannel.name,
        sessionId: this.resolveSessionId(textChannel.id, false),
      });
      const state = this.voice.state;
      const joined = this.voice.active
        && state !== null
        && state.guildId === ownerVoice.guildId
        && state.voiceChannelId === ownerVoice.channelId;
      this.deps.logger.info(
        joined
          ? `heartbeat auto-join ke voice channel ${ownerVoice.channelId} di guild ${ownerVoice.guildId}`
          : `heartbeat auto-join gagal ke voice channel ${ownerVoice.channelId} di guild ${ownerVoice.guildId}`,
      );
      return {
        ok: joined,
        joined,
        guild_id: ownerVoice.guildId,
        channel_id: ownerVoice.channelId,
        message: joined
          ? "Kiara bergabung ke voice channel Owner"
          : "Gagal bergabung ke voice channel Owner",
      };
    } catch (error) {
      return {
        ok: false,
        joined: false,
        guild_id: "",
        channel_id: "",
        message: describeError(error),
      };
    }
  }

  private async findOwnerVoiceChannel(ownerId: string): Promise<{ guildId: string; channelId: string } | null> {
    if (ownerId === "") {
      return null;
    }
    const guilds = [...this.client.guilds.cache.values()];
    if (guilds.length === 0) {
      try {
        const fetched = await this.client.guilds.fetch();
        for (const partial of fetched.values()) {
          const guild = await this.client.guilds.fetch(partial.id).catch(() => null);
          if (guild !== null) {
            guilds.push(guild);
          }
        }
      } catch {
        return null;
      }
    }
    for (const guild of guilds) {
      const channelId = await this.latestVoiceChannelId(guild.id, ownerId);
      if (channelId !== "") {
        return { guildId: guild.id, channelId };
      }
    }
    return null;
  }

  private async findAutoJoinTextChannel(guild: Guild, preferredId = ""): Promise<SendableChannels | null> {
    const candidateIds: string[] = [];
    if (preferredId !== "") {
      candidateIds.push(preferredId);
    }
    if (guild.systemChannelId !== null) {
      candidateIds.push(guild.systemChannelId);
    }
    for (const id of candidateIds) {
      if (!this.isTextChannelAllowed(id)) {
        continue;
      }
      const channel = await guild.channels.fetch(id).catch(() => guild.channels.cache.get(id) ?? null);
      if (channel !== null && channel.isSendable()) {
        return channel;
      }
    }
    for (const channel of guild.channels.cache.values()) {
      if (channel !== null && channel.isSendable() && this.isTextChannelAllowed(channel.id)) {
        return channel;
      }
    }
    try {
      const fetched = await guild.channels.fetch();
      for (const channel of fetched.values()) {
        if (channel !== null && channel.isSendable() && this.isTextChannelAllowed(channel.id)) {
          return channel;
        }
      }
    } catch {
      return null;
    }
    if (allowedChannelIds(this.deps.access).length > 0) {
      this.deps.logger.warn(`tidak ada text channel yang diizinkan di guild ${guild.id} untuk auto-join`);
    }
    return null;
  }

  handleBackgroundTaskEvent(event: BackgroundTaskEvent): boolean {
    if (this.voice.handleBackgroundTaskEvent(event)) {
      return true;
    }
    if (!isReportableBackgroundStatus(event.status)) {
      return true;
    }
    if (event.textChannelId.trim() === "") {
      this.deps.logger.warn(
        `follow-up background ${event.jobId} tidak bisa dikirim: text_channel_id kosong`,
      );
      return false;
    }
    if (this.reportedBackgroundJobs.has(event.jobId)) {
      return true;
    }
    this.reportedBackgroundJobs.add(event.jobId);
    if (this.reportedBackgroundJobs.size > 200) {
      const oldest = this.reportedBackgroundJobs.values().next().value;
      if (typeof oldest === "string") {
        this.reportedBackgroundJobs.delete(oldest);
      }
    }
    void this.deliverBackgroundFollowUp(event).catch((error: unknown) => {
      this.deps.logger.error(`follow-up background ${event.jobId} gagal: ${describeError(error)}`);
    });
    return true;
  }

  async recoverBackgroundJobs(): Promise<void> {
    let payload: unknown;
    try {
      const message = await this.deps.daemon.call(
        "background_list",
        { undelivered_only: true },
        { timeoutMs: 8000 },
      );
      payload = message.payload;
    } catch (error) {
      this.deps.logger.warn(`gagal memulihkan laporan background: ${describeError(error)}`);
      return;
    }
    const events = parseBackgroundTaskList(payload);
    if (events.length === 0) {
      return;
    }
    events.sort((left, right) => left.finishedAt.localeCompare(right.finishedAt));
    this.deps.logger.info(`memulihkan ${events.length} laporan background yang belum terkirim`);
    for (const event of events) {
      if (!this.handleBackgroundTaskEvent(event)) {
        continue;
      }
      try {
        await this.deps.daemon.call("background_ack", { job_ids: [event.jobId] }, { timeoutMs: 5000 });
      } catch (error) {
        this.deps.logger.warn(`gagal mengonfirmasi laporan background ${event.jobId}: ${describeError(error)}`);
      }
    }
  }

  private async deliverBackgroundFollowUp(event: BackgroundTaskEvent): Promise<void> {
    const channelId = event.textChannelId.trim();
    if (!this.isTextChannelAllowed(channelId)) {
      this.deps.logger.warn(
        `follow-up background ${event.jobId} diabaikan: channel ${channelId} tidak ada di allowlist`,
      );
      return;
    }
    const channel = await this.client.channels.fetch(channelId).catch((error: unknown) => {
      this.deps.logger.warn(`gagal mengambil channel ${channelId}: ${describeError(error)}`);
      return null;
    });
    if (channel === null || !channel.isSendable()) {
      this.deps.logger.warn(`channel ${channelId} tidak bisa dikirimi follow-up background ${event.jobId}`);
      return;
    }
    const sender: SenderIdentity = {
      userId: event.userId.trim() !== "" ? event.userId.trim() : resolveOwnerId(this.deps.access),
      userName: event.userName.trim() !== "" ? event.userName.trim() : resolveOwnerName(),
      isOwner: event.isOwner,
    };
    let context: ChatContext | undefined;
    if (event.guildId.trim() !== "") {
      context = {
        guildId: event.guildId.trim(),
        channelId,
        userVoiceChannelId: await this.latestVoiceChannelId(event.guildId.trim(), sender.userId),
      };
    }
    this.deps.logger.info(
      `mengirim follow-up background ${event.jobId} ke channel ${channelId} status=${event.status}`,
    );
    this.enqueueChannelTask(textSessionId(channelId), () =>
      this.replyWithChat(
        channel,
        event.sessionId,
        formatBackgroundFollowUp(event),
        context,
        sender,
        true,
      ).then(() => undefined),
    );
  }

  async pushProactiveSpeech(text: string, guildId: string): Promise<ProactiveSpeechResult> {
    const cleaned = sanitizeDSML(text).trim();
    if (cleaned === "" || isSilentResponse(cleaned)) {
      return { ok: false, sent: false, message: "teks proactive kosong atau [SILENT]" };
    }
    try {
      const status = await this.getVoiceStatus();
      if (!status.owner_in_voice) {
        return { ok: false, sent: false, message: "Owner tidak berada di voice channel" };
      }
      if (!status.bot_in_owner_voice) {
        return { ok: false, sent: false, message: "Kiara belum bergabung ke voice channel Owner" };
      }
      if (status.is_speaking) {
        return { ok: false, sent: false, message: "Kiara sedang memutar TTS" };
      }
      if (guildId !== "" && status.guild_id !== guildId) {
        return { ok: false, sent: false, message: "guild_id tidak cocok dengan voice channel aktif" };
      }
      const sent = await this.voice.speakProactive(cleaned, status.guild_id);
      if (!sent) {
        return { ok: false, sent: false, message: "gagal memutar proactive speech" };
      }
      return { ok: true, sent: true, message: "proactive speech diputar" };
    } catch (error) {
      return { ok: false, sent: false, message: describeError(error) };
    }
  }

  async controlMusic(command: DiscordMusicCommand): Promise<DiscordMusicResultPayload> {
    try {
      if (command.action === "play") {
        if (command.voiceChannelId === "") {
          return {
            requestId: command.requestId,
            ok: false,
            message: "User belum berada di voice channel mana pun. Masuk ke voice channel dulu ya.",
            playing: "",
            paused: false,
            volume: 0,
            queue: [],
          };
        }
        const joined = await this.ensureMusicVoice(command.guildId, command.textChannelId, command.voiceChannelId);
        if (!joined) {
          return {
            requestId: command.requestId,
            ok: false,
            message: "Gagal bergabung ke voice channel untuk memutar musik.",
            playing: "",
            paused: false,
            volume: 0,
            queue: [],
          };
        }
      }
      const result = await this.voice.musicControl(command.action, {
        guildId: command.guildId,
        query: command.query,
        level: command.level,
      });
      return {
        requestId: command.requestId,
        ok: result.ok,
        message: result.message,
        playing: result.playing ?? "",
        paused: result.paused ?? false,
        volume: result.volume ?? 0,
        queue: result.queue ?? [],
      };
    } catch (error) {
      return {
        requestId: command.requestId,
        ok: false,
        message: describeError(error),
        playing: "",
        paused: false,
        volume: 0,
        queue: [],
      };
    }
  }

  private async ensureMusicVoice(guildId: string, textChannelId: string, voiceChannelId: string): Promise<boolean> {
    const current = this.voice.state;
    if (current !== null && current.guildId === guildId && current.voiceChannelId === voiceChannelId) {
      return true;
    }
    const guild = await this.client.guilds.fetch(guildId).catch(() => null);
    if (guild === null) {
      return false;
    }
    const candidateChannelId = textChannelId !== "" ? textChannelId : current?.textChannelId ?? "";
    const textChannel = candidateChannelId === ""
      ? null
      : await guild.channels.fetch(candidateChannelId).catch(() => null);
    if (textChannel === null || !textChannel.isSendable()) {
      return false;
    }
    if (!this.isSendableChannelAllowed(textChannel)) {
      this.deps.logger.warn(`musik: text channel ${candidateChannelId} tidak ada di allowlist; join dibatalkan`);
      return false;
    }
    const voiceChannel = await guild.channels.fetch(voiceChannelId).catch(() => null);
    if (voiceChannel === null || !voiceChannel.isVoiceBased()) {
      return false;
    }
    await this.voice.joinTarget({
      guildId: guild.id,
      guild,
      adapterCreator: guild.voiceAdapterCreator,
      channel: textChannel,
      voiceChannelId: voiceChannel.id,
      voiceChannelName: voiceChannel.name,
      sessionId: this.resolveSessionId(textChannel.id, false),
    });
    return this.voice.active && this.voice.state?.guildId === guildId;
  }

  private async onMessage(message: Message): Promise<void> {
    if (message.author.bot || message.system) {
      return;
    }
    if (this.client.user !== null && message.author.id === this.client.user.id) {
      return;
    }
    const channel = message.channel;
    if (!channel.isSendable()) {
      return;
    }
    if (this.messageDeduplicator.isDuplicate(message.id)) {
      this.deps.logger.info(`event messageCreate ganda diabaikan untuk pesan=${message.id}`);
      return;
    }
    this.enqueueChannelTask(textSessionId(message.channelId), () => this.processTextMessage(message, channel));
  }

  private enqueueChannelTask(key: string, task: () => Promise<void>): void {
    const previous = this.channelQueues.get(key) ?? Promise.resolve();
    let next: Promise<void>;
    next = previous
      .catch(() => undefined)
      .then(task)
      .catch((error: unknown) => {
        this.deps.logger.error(`antrean channel ${key} gagal: ${describeError(error)}`);
      })
      .finally(() => {
        if (this.channelQueues.get(key) === next) {
          this.channelQueues.delete(key);
        }
      });
    this.channelQueues.set(key, next);
  }

  private async processTextMessage(message: Message, channel: SendableChannels): Promise<void> {
    const channelIsDM = channel.isDMBased();
    const owner = isOwnerUser(this.deps.access, message.author.id);
    if (owner) {
      this.lastOwnerActivityAt = Date.now();
    }
    if (channelIsDM && !owner) {
      this.deps.logger.info(`DM dari non-owner ${message.author.id} diabaikan`);
      return;
    }

    const rawContent = typeof message.content === "string" ? message.content : "";
    const rawCommand = rawContent.trim();
    if (await this.handleAdminTextCommand(channel, rawCommand, owner)) {
      return;
    }
    if (!this.textChannelAllowed(message.channelId, channelIsDM)) {
      this.deps.logger.info(`pesan di channel ${message.channelId} diabaikan: channel tidak ada di allowlist`);
      return;
    }

    const command = this.matchCommand(message);
    if (command === "join") {
      await this.voice.join(message, this.resolveSessionId(message.channelId, channelIsDM));
      return;
    }
    if (command === "leave") {
      await this.voice.leave();
      await safeSend(channel, "Keluar dari voice channel dan membersihkan listener.");
      return;
    }

    const content = this.extractContent(message);
    const hasAttachments = message.attachments.size > 0;
    const botId = this.client.user?.id;
    const mentionsEveryone = message.mentions.everyone === true || /(^|\s)@(everyone|here)\b/i.test(rawContent);
    const mentioned = botId !== undefined && message.mentions.has(botId) && !mentionsEveryone;
    const replyReference = await this.fetchReplyReference(message);
    const replyToBot = botId !== undefined && (
      message.mentions.repliedUser?.id === botId || replyReference?.author.id === botId
    );
    this.deps.logger.info(formatMessageDiagnostic({
      messageId: message.id,
      replyToBot,
      mentioned,
      rawLength: rawContent.length,
      cleanLength: content.length,
      attachmentCount: message.attachments.size,
    }));
    const addressed = channelIsDM ? owner : (mentioned || replyToBot);
    if (!addressed) {
      return;
    }

    const authorized = isAuthorizedForText(message.member, message.author.id, {
      ownerId: resolveOwnerId(this.deps.access),
      allowedUserIds: allowedUserIds(this.deps.access),
      persistedUserIds: this.textAccess.persistedUserIds(),
    });
    if (!authorized) {
      this.deps.logger.info(`pesan text dari ${message.author.id} ditolak: belum terdaftar di allowlist text chat`);
      if (!channelIsDM && unauthorizedTextReplyEnabled()) {
        await safeSend(channel, "Maaf, kamu belum punya izin buat chat sama aku di text channel. Minta izin ke Kepin dulu ya.");
      }
      return;
    }

    const emptyReason = classifyEmptyMessage({
      rawContent,
      cleanContent: content,
      attachmentCount: message.attachments.size,
      addressed,
    });
    if (emptyReason !== null) {
      if (emptyReason === "api_empty") {
        this.deps.logger.warn(
          `pesan=${message.id} content kosong dari Discord API (reply=${replyToBot} mention=${mentioned} attachments=${message.attachments.size}); ` +
          `jika seharusnya ada teks, aktifkan Message Content Intent di Discord Developer Portal`,
        );
        await safeSend(
          channel,
          "Pesan teksnya kebaca kosong sama Discord. Coba kirim ulang; kalau terus kosong, pastikan Message Content Intent bot aktif.",
        );
      } else {
        this.deps.logger.info(
          `pesan=${message.id} content kosong setelah pembersihan mention (reply=${replyToBot} mention=${mentioned} raw_len=${rawContent.length})`,
        );
        await safeSend(channel, pickMentionOnlyReply());
      }
      return;
    }

    if (
      !shouldProcessTextMessage({
        isDM: channelIsDM,
        isOwner: owner,
        mentioned,
        replyToBot,
        content,
        hasAttachments,
      })
    ) {
      return;
    }

    const sessionId = this.resolveSessionId(message.channelId, channelIsDM);
    if (owner && isBackgroundCancelCommand(content)) {
      try {
        const cancelMessage = await this.deps.daemon.call(
          "background_cancel",
          { session_id: sessionId, origin: "text" },
          { timeoutMs: 5000 },
        );
        const cancelled = parseBackgroundCancelResult(cancelMessage.payload).cancelled;
        if (cancelled > 0) {
          this.deps.logger.info(`user membatalkan ${cancelled} tugas background lewat teks di ${sessionId}`);
          await safeSend(channel, `Oke, ${cancelled} tugas background sudah kubatalkan.`);
          return;
        }
      } catch (error) {
        this.deps.logger.warn(`gagal membatalkan tugas background lewat teks: ${describeError(error)}`);
      }
    }
    const downloads = await downloadDiscordAttachments(message.attachments.values(), sessionId, this.deps.logger);
    if (content === "" && downloads.saved.length === 0 && downloads.failed.length === 0) {
      this.deps.logger.warn(
        `pesan=${message.id} tidak menghasilkan teks maupun lampiran yang bisa diproses; tidak dikirim ke daemon`,
      );
      return;
    }
    let chatContent = formatAttachmentMessage(content, downloads);
    if (replyReference !== null) {
      const referenceAuthor = replyReference.member?.displayName
        ?? replyReference.author.globalName
        ?? replyReference.author.username
        ?? replyReference.author.id;
      const referenceBody = replyReference.content.trim() !== ""
        ? replyReference.content
        : (replyReference.attachments.size > 0 ? "[lampiran]" : "");
      chatContent = `${formatReplyReference(referenceAuthor, referenceBody)}\n${chatContent}`;
    }
    const context: ChatContext | undefined = message.guildId === null
      ? undefined
      : {
          guildId: message.guildId,
          channelId: message.channelId,
          userVoiceChannelId: await this.latestVoiceChannelId(message.guildId, message.author.id),
        };
    await this.replyWithChat(
      channel,
      sessionId,
      chatContent,
      context,
      this.senderIdentity(message),
      true,
    );
  }

  private async fetchReplyReference(message: Message): Promise<Message | null> {
    if (message.reference?.messageId === undefined || message.reference.messageId === null) {
      return null;
    }
    try {
      return await message.fetchReference();
    } catch (error) {
      this.deps.logger.warn(
        `gagal mengambil pesan rujukan pesan=${message.id} ref=${message.reference.messageId}: ${describeError(error)}`,
      );
      return null;
    }
  }

  private async handleAdminTextCommand(
    channel: SendableChannels,
    rawContent: string,
    owner: boolean,
  ): Promise<boolean> {
    const parts = rawContent.split(/\s+/).filter((part) => part !== "");
    const command = (parts[0] ?? "").toLowerCase();
    if (command !== "!allow" && command !== "!revoke" && command !== "!allowed") {
      return false;
    }
    if (!owner) {
      return true;
    }
    if (command === "!allowed") {
      await safeSend(channel, this.formatAllowedTextList());
      return true;
    }
    const argument = parts.slice(1).join(" ").trim();
    const targetId = parseUserIdArgument(argument);
    if (targetId === null) {
      await safeSend(channel, `Format: ${command} <@user atau user_id 17-20 digit>`);
      return true;
    }
    const ownerId = resolveOwnerId(this.deps.access);
    const currentAllowed = allowedUserIds(this.deps.access);
    if (command === "!allow") {
      if (targetId === ownerId) {
        await safeSend(channel, `User ${targetId} adalah owner dan selalu diizinkan chat dengan Kiara.`);
        return true;
      }
      let daemonAdded = false;
      if (!currentAllowed.includes(targetId)) {
        const next = [...currentAllowed, targetId];
        await updateDiscordAllowedUserIds(this.deps.daemon, next);
        this.deps.access.userIds = next;
        daemonAdded = true;
      }
      const fileAdded = await this.textAccess.allow(targetId);
      const envLabel = envAllowedTextUserIds().includes(targetId) ? " (sudah diizinkan lewat env ALLOWED_TEXT_USER_IDS)" : "";
      await safeSend(
        channel,
        daemonAdded || fileAdded
          ? `User <@${targetId}> (${targetId}) ditambahkan ke daftar izin akses.${envLabel}`
          : `User <@${targetId}> (${targetId}) sudah ada di daftar izin akses.${envLabel}`,
      );
      return true;
    }
    if (targetId === ownerId) {
      await safeSend(channel, "Owner selalu diizinkan dan tidak bisa dicabut izinnya.");
      return true;
    }
    let daemonRemoved = false;
    if (currentAllowed.includes(targetId)) {
      const next = currentAllowed.filter((id) => id !== targetId);
      await updateDiscordAllowedUserIds(this.deps.daemon, next);
      this.deps.access.userIds = next;
      daemonRemoved = true;
    }
    const fileRemoved = await this.textAccess.revoke(targetId);
    if (daemonRemoved || fileRemoved) {
      const envLabel = envAllowedTextUserIds().includes(targetId)
        ? " User ini masih diizinkan lewat env ALLOWED_TEXT_USER_IDS."
        : "";
      await safeSend(channel, `Izin akses untuk <@${targetId}> (${targetId}) dicabut.${envLabel}`);
      return true;
    }
    const envLabel = envAllowedTextUserIds().includes(targetId)
      ? `User ${targetId} masih diizinkan lewat env ALLOWED_TEXT_USER_IDS.`
      : `User ${targetId} tidak ditemukan di daftar izin akses.`;
    await safeSend(channel, envLabel);
    return true;
  }

  private async guildChannelExists(guild: Guild, channelId: string): Promise<boolean> {
    if (guild.channels.cache.get(channelId) !== undefined) {
      return true;
    }
    try {
      return (await guild.channels.fetch(channelId)) !== null;
    } catch {
      return false;
    }
  }

  private formatAllowedChannelList(): string {
    const ids = allowedChannelIds(this.deps.access);
    if (ids.length === 0) {
      return "Allowlist channel server: kosong — semua channel server mengikuti aturan mention/reply.";
    }
    return ["Allowlist channel server:", ...ids.map((id) => `<#${id}> (${id})`)].join("\n");
  }

  private textChannelAllowed(channelId: string, isDM = false): boolean {
    return isChannelAllowed(allowedChannelIds(this.deps.access), channelId, isDM);
  }

  private isSendableChannelAllowed(channel: SendableChannels): boolean {
    return this.textChannelAllowed(channel.id, channel.isDMBased());
  }

  private isTextChannelAllowed(channelId: string): boolean {
    return this.textChannelAllowed(channelId, false);
  }

  private formatAllowedTextList(header = "Daftar izin akses Discord:"): string {
    const ownerId = resolveOwnerId(this.deps.access).trim();
    const lines: string[] = [];
    const seen = new Set<string>();
    if (ownerId !== "") {
      seen.add(ownerId);
      lines.push(`${ownerId} (owner)`);
    }
    for (const raw of allowedUserIds(this.deps.access)) {
      const id = String(raw).trim();
      if (id === "" || seen.has(id)) {
        continue;
      }
      seen.add(id);
      lines.push(`${id} (daemon access)`);
    }
    for (const id of envAllowedTextUserIds()) {
      if (seen.has(id)) {
        continue;
      }
      seen.add(id);
      lines.push(`${id} (env ALLOWED_TEXT_USER_IDS)`);
    }
    for (const id of this.textAccess.persistedUserIds()) {
      if (seen.has(id)) {
        continue;
      }
      seen.add(id);
      lines.push(`${id} (file allowed_users.json)`);
    }
    const roleIds = envAllowedTextRoleIds();
    const output = [header];
    if (lines.length === 0) {
      output.push("(belum ada user yang diizinkan)");
    } else {
      output.push(...lines);
    }
    if (roleIds.length > 0) {
      output.push(`Role diizinkan: ${roleIds.join(", ")}`);
    }
    return output.join("\n");
  }

  private senderIdentity(message: Message): SenderIdentity {
    const userId = message.author.id;
    const owner = isOwnerUser(this.deps.access, userId);
    if (owner) {
      return { userId, userName: resolveOwnerName(), isOwner: true };
    }
    const displayName = message.member?.displayName ?? message.author.globalName ?? message.author.username ?? "";
    const userName = displayName.trim() === "" ? userId : displayName.trim();
    return { userId, userName, isOwner: false };
  }

  private async latestVoiceChannelId(guildId: string, userId: string): Promise<string> {
    const guild = this.client.guilds.cache.get(guildId);
    if (guild === undefined) {
      return "";
    }
    const cached = guild.voiceStates.cache.get(userId);
    if (cached !== undefined) {
      return cached.channelId ?? "";
    }
    try {
      const state = await guild.voiceStates.fetch(userId, { force: true });
      return state.channelId ?? "";
    } catch {
      return "";
    }
  }

  private matchCommand(message: Message): "join" | "leave" | null {
    const raw = (typeof message.content === "string" ? message.content : "").trim().toLowerCase();
    if (raw === "!join" || raw.startsWith("!join ")) {
      return "join";
    }
    if (raw === "!leave" || raw.startsWith("!leave ")) {
      return "leave";
    }
    return null;
  }

  private extractContent(message: Message): string {
    const raw = typeof message.content === "string" ? message.content : "";
    if (message.channel.isDMBased()) {
      return raw.trim();
    }
    return stripBotMention(raw, this.client.user?.id);
  }

  private async latestAllowedVoiceChannelId(guildId: string, preferred: string): Promise<string> {
    const ids = allowedUserIds(this.deps.access);
    let fallback = "";
    for (const id of ids) {
      const channelId = await this.latestVoiceChannelId(guildId, id);
      if (channelId === "") {
        continue;
      }
      if (preferred !== "" && channelId === preferred) {
        return channelId;
      }
      if (fallback === "") {
        fallback = channelId;
      }
    }
    return fallback !== "" ? fallback : preferred;
  }

  private async registerSlashCommands(): Promise<void> {
    const application = this.client.application;
    if (application === null) {
      return;
    }
    const accessCommand = new SlashCommandBuilder()
      .setName("access")
      .setDescription("Kelola daftar Discord user ID yang diizinkan")
      .addSubcommand((subcommand) =>
        subcommand
          .setName("add")
          .setDescription("Tambahkan Discord user ID ke daftar izin")
          .addStringOption((option) =>
            option
              .setName("user_id")
              .setDescription("Discord User ID (17-20 digit angka)")
              .setRequired(true),
          ),
      )
      .addSubcommand((subcommand) =>
        subcommand
          .setName("remove")
          .setDescription("Hapus Discord user ID dari daftar izin")
          .addStringOption((option) =>
            option
              .setName("user_id")
              .setDescription("Discord User ID (17-20 digit angka)")
              .setRequired(true),
          ),
      )
      .addSubcommand((subcommand) =>
        subcommand.setName("list").setDescription("Tampilkan daftar Discord user ID yang diizinkan"),
      );
    const channelCommand = new SlashCommandBuilder()
      .setName("channel")
      .setDescription("Kelola allowlist channel server (khusus Owner)")
      .addSubcommand((subcommand) =>
        subcommand
          .setName("allow")
          .setDescription("Izinkan channel di server ini; menggantikan channel lama dari server yang sama")
          .addChannelOption((option) =>
            option
              .setName("channel")
              .setDescription("Channel yang diizinkan (default: channel ini)")
              .setRequired(false),
          ),
      )
      .addSubcommand((subcommand) =>
        subcommand
          .setName("deny")
          .setDescription("Hapus channel dari allowlist")
          .addChannelOption((option) =>
            option
              .setName("channel")
              .setDescription("Channel yang dihapus (default: channel ini)")
              .setRequired(false),
          ),
      )
      .addSubcommand((subcommand) =>
        subcommand.setName("list").setDescription("Tampilkan allowlist channel server"),
      );
    const moodCommand = new SlashCommandBuilder()
      .setName("mood")
      .setDescription("Lihat atau atur mood Kiara (khusus Owner)")
      .addStringOption((option) =>
        option
          .setName("status")
          .setDescription("Mood baru (kosongkan untuk melihat mood aktif)")
          .setRequired(false)
          .addChoices(
            { name: "netral", value: "netral" },
            { name: "santai", value: "santai" },
            { name: "usil", value: "usil" },
            { name: "serius", value: "serius" },
            { name: "fokus", value: "fokus" },
            { name: "bete_ringan", value: "bete_ringan" },
          ),
      )
      .addStringOption((option) =>
        option
          .setName("alasan")
          .setDescription("Alasan singkat perubahan mood (opsional)")
          .setRequired(false)
          .setMaxLength(160),
      );
    const characterCommand = new SlashCommandBuilder()
      .setName("character")
      .setDescription("Lihat atau reset character_state Kiara (khusus Owner)")
      .addSubcommand((subcommand) =>
        subcommand
          .setName("view")
          .setDescription("Tampilkan mood, closeness, gaya, dan running jokes"),
      )
      .addSubcommand((subcommand) =>
        subcommand.setName("reset").setDescription("Reset character_state Owner ke default"),
      );
    const newCommand = new SlashCommandBuilder()
      .setName("new")
      .setDescription("Mulai session Discord baru untuk channel ini");
    const sessionCommand = new SlashCommandBuilder()
      .setName("session")
      .setDescription("Lihat riwayat atau pilih session Discord")
      .addSubcommand((subcommand) =>
        subcommand.setName("list").setDescription("Tampilkan daftar session Discord yang ada"),
      )
      .addSubcommand((subcommand) =>
        subcommand
          .setName("id")
          .setDescription("Buka session berdasarkan ID atau prefix unik")
          .addStringOption((option) =>
            option
              .setName("id")
              .setDescription("Session ID atau prefix unik minimal 4 karakter")
              .setRequired(true),
          ),
      );
    const payloads = [
      accessCommand.toJSON(),
      channelCommand.toJSON(),
      moodCommand.toJSON(),
      characterCommand.toJSON(),
      newCommand.toJSON(),
      sessionCommand.toJSON(),
    ];
    try {
      await application.commands.set(payloads);
    } catch (error) {
      this.deps.logger.warn(`gagal mendaftarkan slash command global: ${describeError(error)}`);
    }
    for (const guild of this.client.guilds.cache.values()) {
      try {
        await guild.commands.set(payloads);
        this.deps.logger.info(`slash command disinkronkan untuk guild ${guild.id}`);
      } catch (error) {
        this.deps.logger.warn(`gagal mendaftarkan slash command guild ${guild.id}: ${describeError(error)}`);
      }
    }
  }

  private async onInteraction(interaction: Interaction): Promise<void> {
    if (!interaction.isChatInputCommand()) {
      return;
    }
    const name = interaction.commandName;
    if (
      name !== "access" &&
      name !== "channel" &&
      name !== "mood" &&
      name !== "character" &&
      name !== "new" &&
      name !== "session"
    ) {
      return;
    }
    if (isOwnerUser(this.deps.access, interaction.user.id)) {
      this.lastOwnerActivityAt = Date.now();
    }
    try {
      if (name === "access") {
        await this.handleAccessCommand(interaction);
        return;
      }
      if (name === "channel") {
        await this.handleChannelCommand(interaction);
        return;
      }
      if (name === "mood") {
        await this.handleMoodCommand(interaction);
        return;
      }
      if (name === "character") {
        await this.handleCharacterCommand(interaction);
        return;
      }
      if (!isOwnerUser(this.deps.access, interaction.user.id) && !isAllowedUser(this.deps.access, interaction.user.id)) {
        await this.replyEphemeral(interaction, "Kamu tidak memiliki izin untuk memakai command ini.");
        return;
      }
      if (name === "new") {
        await this.handleNewSessionCommand(interaction);
        return;
      }
      await this.handleSessionCommand(interaction);
    } catch (error) {
      this.deps.logger.error(`slash command /${name} gagal: ${describeError(error)}`);
      await this.replyEphemeral(interaction, `Gagal memproses /${name}: ${describeError(error)}`);
    }
  }

  private interactionChannel(interaction: ChatInputCommandInteraction): { channelId: string; isDM: boolean } {
    const channel = interaction.channel;
    let isDM = false;
    if (channel !== null && "isDMBased" in channel && typeof channel.isDMBased === "function") {
      isDM = channel.isDMBased();
    }
    return { channelId: interaction.channelId, isDM };
  }

  private sessionKey(channelId: string, isDM: boolean): string {
    return isDM ? "dm" : channelId;
  }

  private baseSessionId(channelId: string): string {
    return textSessionId(channelId);
  }

  private resolveSessionId(channelId: string, isDM: boolean): string {
    const active = this.activeSessions.get(this.sessionKey(channelId, isDM));
    if (active !== undefined && active.trim() !== "") {
      return active;
    }
    return this.baseSessionId(channelId);
  }

  private async loadSessionState(): Promise<void> {
    try {
      const state = await loadBridgeState();
      for (const [key, value] of Object.entries(state.activeSessions)) {
        this.activeSessions.set(key, value);
      }
    } catch (error) {
      this.deps.logger.warn(`gagal memuat state session Discord: ${describeError(error)}`);
    }
  }

  private async setActiveSession(channelId: string, isDM: boolean, sessionId: string): Promise<void> {
    this.activeSessions.set(this.sessionKey(channelId, isDM), sessionId);
    try {
      await saveBridgeState({ activeSessions: Object.fromEntries(this.activeSessions) });
    } catch (error) {
      this.deps.logger.warn(`gagal menyimpan state session Discord: ${describeError(error)}`);
    }
    const voiceState = this.voice.state;
    if (voiceState !== null && voiceState.textChannelId === channelId) {
      this.voice.setSessionId(sessionId);
    }
  }

  private async handleNewSessionCommand(interaction: ChatInputCommandInteraction): Promise<void> {
    await interaction.deferReply({ flags: MessageFlags.Ephemeral });
    const { channelId, isDM } = this.interactionChannel(interaction);
    const base = this.baseSessionId(channelId);
    const stamp = new Date().toISOString().slice(0, 16).replace("T", " ");
    const message = await this.deps.daemon.call(
      "session_new",
      { name: `${base} ${stamp}`, cwd: "", source: "discord" },
      { timeoutMs: 8000 },
    );
    const session = parseSessionPayload(message.payload);
    await this.setActiveSession(channelId, isDM, session.id);
    await this.replyEphemeral(interaction, `Session baru dibuat dan diaktifkan: ${session.id}\n${session.name}`);
  }

  private async handleSessionCommand(interaction: ChatInputCommandInteraction): Promise<void> {
    await interaction.deferReply({ flags: MessageFlags.Ephemeral });
    const subcommand = interaction.options.getSubcommand();
    const { channelId, isDM } = this.interactionChannel(interaction);
    const activeId = this.resolveSessionId(channelId, isDM);

    if (subcommand === "list") {
      const message = await this.deps.daemon.call("sessions_list", {}, { timeoutMs: 8000 });
      const sessions = parseSessionsPayload(message.payload).filter(
        (session) =>
          session.source === "discord" ||
          session.id.startsWith("discord-") ||
          session.id.startsWith("text:") ||
          session.id.startsWith("voice:"),
      );
      if (sessions.length === 0) {
        await this.replyEphemeral(interaction, "Belum ada session Discord yang tersimpan.");
        return;
      }
      const lines = sessions.slice(0, 20).map((session) => {
        const marker = session.id === activeId ? "▶" : " ";
        const updated = session.updatedAt === "" ? "-" : session.updatedAt.slice(0, 16).replace("T", " ");
        return `${marker} ${session.id} · ${session.name} · ${session.messageCount} pesan · ${updated}`;
      });
      if (sessions.length > 20) {
        lines.push(`… ${sessions.length - 20} session lainnya`);
      }
      await this.replyEphemeral(interaction, truncate(`Session Discord:\n${lines.join("\n")}`, 1900));
      return;
    }

    if (subcommand === "id") {
      const reference = interaction.options.getString("id", true).trim();
      if (reference === "") {
        await this.replyEphemeral(interaction, "Session ID wajib diisi.");
        return;
      }
      const message = await this.deps.daemon.call(
        "session_switch",
        { session_id: reference },
        { timeoutMs: 8000 },
      );
      const session = parseSessionPayload(message.payload);
      await this.setActiveSession(channelId, isDM, session.id);
      await this.replyEphemeral(interaction, `Masuk ke session ${session.id} (${session.name}).`);
    }
  }

  private async handleAccessCommand(interaction: ChatInputCommandInteraction): Promise<void> {
    await interaction.deferReply({ flags: MessageFlags.Ephemeral });
    const current = allowedUserIds(this.deps.access);
    if (!isOwnerUser(this.deps.access, interaction.user.id)) {
      await this.replyEphemeral(interaction, "Hanya owner yang dapat memakai /access.");
      return;
    }

    const subcommand = interaction.options.getSubcommand();
    if (subcommand === "list") {
      await this.replyEphemeral(interaction, this.formatAllowedTextList("Discord allowed users:"));
      return;
    }

    const raw = interaction.options.getString("user_id", true).trim();
    if (!isValidDiscordUserId(raw)) {
      await this.replyEphemeral(interaction, "User ID Discord harus berupa 17-20 digit angka.");
      return;
    }

    if (subcommand === "add") {
      let daemonAdded = false;
      if (!current.includes(raw)) {
        const next = [...current, raw];
        await updateDiscordAllowedUserIds(this.deps.daemon, next);
        this.deps.access.userIds = next;
        daemonAdded = true;
      }
      const fileAdded = await this.textAccess.allow(raw);
      await this.replyEphemeral(
        interaction,
        daemonAdded || fileAdded
          ? `User ID ${raw} ditambahkan ke daftar izin.`
          : `User ID ${raw} sudah terdaftar.`,
      );
      return;
    }

    if (subcommand === "remove") {
      let daemonRemoved = false;
      if (current.includes(raw)) {
        const next = current.filter((id) => id !== raw);
        await updateDiscordAllowedUserIds(this.deps.daemon, next);
        this.deps.access.userIds = next;
        daemonRemoved = true;
      }
      const fileRemoved = await this.textAccess.revoke(raw);
      await this.replyEphemeral(
        interaction,
        daemonRemoved || fileRemoved
          ? `User ID ${raw} dihapus dari daftar izin.`
          : `User ID ${raw} tidak ditemukan dalam daftar izin.`,
      );
    }
  }

  private async handleChannelCommand(interaction: ChatInputCommandInteraction): Promise<void> {
    await interaction.deferReply({ flags: MessageFlags.Ephemeral });
    if (!isOwnerUser(this.deps.access, interaction.user.id)) {
      await this.replyEphemeral(interaction, "Hanya owner yang dapat memakai /channel.");
      return;
    }

    const subcommand = interaction.options.getSubcommand();
    if (subcommand === "list") {
      await this.replyEphemeral(interaction, this.formatAllowedChannelList());
      return;
    }

    const guild = interaction.guild;
    if (guild === null) {
      await this.replyEphemeral(interaction, "Command /channel hanya dapat dipakai di dalam server.");
      return;
    }
    const selected = interaction.options.getChannel("channel");
    const targetId = (selected?.id ?? interaction.channelId).trim();
    if (targetId === "") {
      await this.replyEphemeral(interaction, "Channel tujuan tidak dapat ditentukan.");
      return;
    }
    const current = allowedChannelIds(this.deps.access);

    if (subcommand === "deny") {
      if (!current.includes(targetId)) {
        const suffix = current.length === 0 ? " Daftar kosong berarti semua channel diizinkan." : "";
        await this.replyEphemeral(interaction, `Channel <#${targetId}> (${targetId}) tidak ada di allowlist.${suffix}`);
        return;
      }
      const next = current.filter((id) => id !== targetId);
      try {
        await updateDiscordAllowedChannelIds(this.deps.daemon, next);
      } catch (error) {
        this.deps.logger.warn(`gagal menyimpan allowlist channel: ${describeError(error)}`);
        await this.replyEphemeral(interaction, `Gagal menyimpan allowlist channel: ${describeError(error)}`);
        return;
      }
      this.deps.access.allowedChannelIds = next;
      await this.replyEphemeral(
        interaction,
        next.length === 0
          ? `Channel <#${targetId}> (${targetId}) dihapus dari allowlist. Daftar kosong berarti semua channel diizinkan.`
          : `Channel <#${targetId}> (${targetId}) dihapus dari allowlist.`,
      );
      return;
    }

    if (!(await this.guildChannelExists(guild, targetId))) {
      await this.replyEphemeral(interaction, `Channel <#${targetId}> (${targetId}) tidak ditemukan di server ini.`);
      return;
    }
    const plan = await applyGuildAllowedChannelUpdate(
      current,
      targetId,
      (channelId) => this.guildChannelExists(guild, channelId),
    );
    if (plan.alreadyAllowed && plan.replaced.length === 0) {
      await this.replyEphemeral(interaction, `Channel <#${targetId}> (${targetId}) sudah ada di allowlist.`);
      return;
    }
    try {
      await updateDiscordAllowedChannelIds(this.deps.daemon, plan.next);
    } catch (error) {
      this.deps.logger.warn(`gagal menyimpan allowlist channel: ${describeError(error)}`);
      await this.replyEphemeral(interaction, `Gagal menyimpan allowlist channel: ${describeError(error)}`);
      return;
    }
    this.deps.access.allowedChannelIds = plan.next;

    if (plan.replaced.length > 0) {
      const replacedList = plan.replaced.map((id) => `<#${id}> (${id})`).join(", ");
      const prefix = plan.alreadyAllowed
        ? `Channel <#${targetId}> (${targetId}) sudah ada di allowlist.`
        : `Channel <#${targetId}> (${targetId}) ditambahkan ke allowlist.`;
      await this.replyEphemeral(
        interaction,
        `${prefix} Channel lama ${replacedList} dari server ini digantikan.`,
      );
      return;
    }
    await this.replyEphemeral(interaction, `Channel <#${targetId}> (${targetId}) ditambahkan ke allowlist.`);
  }

  private async handleMoodCommand(interaction: ChatInputCommandInteraction): Promise<void> {
    await interaction.deferReply({ flags: MessageFlags.Ephemeral });
    if (!isOwnerUser(this.deps.access, interaction.user.id)) {
      await this.replyEphemeral(interaction, "Hanya owner yang dapat memakai /mood.");
      return;
    }
    const status = (interaction.options.getString("status") ?? "").trim().toLowerCase();
    const reason = (interaction.options.getString("alasan") ?? "").trim();
    if (status === "") {
      const state = await this.deps.daemon.getCharacterState();
      await this.replyEphemeral(
        interaction,
        [
          `Mood aktif: ${state.mood || "netral"}`,
          `Alasan: ${state.moodReason || "-"}`,
          `Terakhir diubah: ${formatCharacterTimestamp(state.moodUpdatedAt)}`,
        ].join("\n"),
      );
      return;
    }
    if (!isCharacterMood(status)) {
      await this.replyEphemeral(
        interaction,
        `Mood tidak valid. Pilihan: ${characterMoodValues.join(", ")}.`,
      );
      return;
    }
    const state = await this.deps.daemon.setCharacterMood(status, reason);
    const reasonText = state.moodReason ? ` — ${state.moodReason}` : "";
    await this.replyEphemeral(interaction, `Mood diubah ke ${state.mood || status}${reasonText}.`);
  }

  private async handleCharacterCommand(interaction: ChatInputCommandInteraction): Promise<void> {
    await interaction.deferReply({ flags: MessageFlags.Ephemeral });
    if (!isOwnerUser(this.deps.access, interaction.user.id)) {
      await this.replyEphemeral(interaction, "Hanya owner yang dapat memakai /character.");
      return;
    }
    const subcommand = interaction.options.getSubcommand();
    if (subcommand === "reset") {
      const state = await this.deps.daemon.resetCharacterState();
      await this.replyEphemeral(
        interaction,
        `Character state direset ke default (mood: ${state.mood || "netral"}, closeness: ${state.closeness}/100).`,
      );
      return;
    }
    const state = await this.deps.daemon.getCharacterState();
    await this.replyEphemeral(interaction, formatCharacterSummary(state));
  }

  private async replyEphemeral(interaction: ChatInputCommandInteraction, content: string): Promise<void> {
    try {
      if (interaction.deferred && !interaction.replied) {
        await interaction.editReply({ content });
        return;
      }
      if (interaction.replied) {
        await interaction.followUp({ content, flags: MessageFlags.Ephemeral });
        return;
      }
      await interaction.reply({ content, flags: MessageFlags.Ephemeral });
    } catch (error) {
      this.deps.logger.warn(`gagal membalas interaksi /${interaction.commandName}: ${describeError(error)}`);
    }
  }

  private async replyWithChat(
    channel: SendableChannels,
    sessionId: string,
    content: string,
    context: ChatContext | undefined,
    sender: SenderIdentity,
    isDirectMention: boolean,
  ): Promise<boolean> {
    if (!this.isSendableChannelAllowed(channel)) {
      this.deps.logger.warn(`balasan chat di channel ${channel.id} dicegah: channel tidak ada di allowlist`);
      return false;
    }
    return withTypingIndicator(channel, async () => {
      const startedAt = Date.now();
      let progressMessage: Message | null = null;
      let lastStatusText = "";
      let lastStatusAt = 0;
      let statusClosed = false;
      let statusChain: Promise<void> = Promise.resolve();

      const clearProgressMessage = async (): Promise<void> => {
        statusClosed = true;
        await statusChain.catch(() => undefined);
        const pending = progressMessage;
        progressMessage = null;
        if (pending !== null) {
          await pending.delete().catch(() => undefined);
        }
      };

      const onProgress = (progress: ChatProgress): void => {
        if (Date.now() - startedAt < progressStatusDelayMs) {
          return;
        }
        statusChain = statusChain.then(async () => {
          if (statusClosed || Date.now() - startedAt < progressStatusDelayMs) {
            return;
          }
          const base = "⏳ Bentar Pin, lagi ngecek & nyariin dulu...";
          const detail = progress.message.trim();
          const step = Number.isFinite(progress.step) && progress.step > 0 ? Math.floor(progress.step) : 0;
          const stepPrefix = step > 0 ? `[step ${step}] ` : "";
          const nextText = truncate(detail === "" ? base : `${base}\n${stepPrefix}${detail}`, 1900);
          if (progressMessage === null) {
            const sent = await channel.send({ content: nextText, allowedMentions: { parse: [] } }).catch(() => null);
            if (sent !== null) {
              progressMessage = sent;
              lastStatusText = nextText;
              lastStatusAt = Date.now();
            }
            return;
          }
          if (nextText === lastStatusText && Date.now() - lastStatusAt < progressStatusEditIntervalMs) {
            return;
          }
          if (Date.now() - lastStatusAt < progressStatusEditIntervalMs) {
            return;
          }
          await progressMessage.edit(nextText).catch(() => undefined);
          lastStatusText = nextText;
          lastStatusAt = Date.now();
        }).catch(() => undefined);
      };

      try {
        const payload: Record<string, unknown> = {
          session_id: sessionId,
          content,
          user_id: sender.userId,
          user_name: sender.userName,
          is_owner: sender.isOwner,
          is_direct_mention: isDirectMention,
          origin: "text",
        };
        if (context !== undefined) {
          payload.discord_context = {
            guild_id: context.guildId,
            channel_id: context.channelId,
            user_voice_channel_id: context.userVoiceChannelId,
          };
        }
        const message = await this.deps.daemon.call("chat", payload, {
          idleTimeoutMs: chatIdleTimeoutMs,
          onProgress,
        });
        await clearProgressMessage();
        const result = parseChatResult(message.payload);
        const rawContent = sanitizeDSML(result.content).trim();
        const marker = parseTextOnlyResponse(rawContent);
        const textOnly = result.textOnly || marker.textOnly;
        const contentForReply = marker.textOnly ? marker.text : rawContent;
        const parsedSfx = textOnly ? { text: contentForReply, names: [] } : extractSfxTags(contentForReply);
        const text = sanitizeDSML(parsedSfx.text).trim();
        if (result.silent || isSilentResponse(text)) {
          this.deps.logger.info("respons [SILENT]; tidak mengirim pesan Discord atau memutar TTS");
          return false;
        }
        if (text === "") {
          await safeSend(channel, "Balasan kosong dari daemon.");
          return false;
        }
        for (const chunk of splitMessage(text, maxMessageLength)) {
          await safeSend(channel, chunk);
        }
        return true;
      } catch (error) {
        await clearProgressMessage();
        this.deps.logger.error(`chat gagal: ${describeError(error)}`);
        await safeSend(channel, `⚠️ ${truncate(describeError(error), maxMessageLength)}`);
        return false;
      } finally {
        await clearProgressMessage();
      }
    });
  }

}

async function safeSend(channel: SendableChannels, content: string): Promise<void> {
  try {
    await channel.send({ content, allowedMentions: { parse: [] } });
  } catch {
    return;
  }
}
