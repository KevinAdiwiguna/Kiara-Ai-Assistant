import { createServer, type IncomingMessage, type Server, type ServerResponse } from "node:http";

import type { ConfigSnapshot, ConfigUpdateResponse } from "./config-ui.ts";
import { normalizeConfigUpdates } from "./config-ui.ts";
import { describeError, type Logger } from "../shared/logger.ts";
import { isWebAssetPath, readWebAsset } from "./web-ui.ts";

const maxRequestBodyBytes = 64 * 1024;

export interface VoiceStatusPayload {
  owner_in_voice: boolean;
  bot_in_voice: boolean;
  bot_in_owner_voice: boolean;
  owner_voice_guild_id: string;
  owner_voice_channel_id: string;
  guild_id: string;
  channel_id: string;
  is_speaking: boolean;
  last_owner_activity_at: string;
  session_duration_minutes: number;
  session_id: string;
}

export interface ProactiveSpeechResult {
  ok: boolean;
  sent: boolean;
  message: string;
}

export interface AutoJoinResult {
  ok: boolean;
  joined: boolean;
  guild_id: string;
  channel_id: string;
  message: string;
}

export interface ConfigUiHandler {
  getConfig(): Promise<ConfigSnapshot> | ConfigSnapshot;
  updateConfig(updates: { key: string; value: string }[]): Promise<ConfigUpdateResponse> | ConfigUpdateResponse;
}

export interface ControlHandler {
  getVoiceStatus(): Promise<VoiceStatusPayload> | VoiceStatusPayload;
  pushProactiveSpeech(text: string, guildId: string): Promise<ProactiveSpeechResult> | ProactiveSpeechResult;
  autoJoinOwner(): Promise<AutoJoinResult> | AutoJoinResult;
  getObservability?: () => Promise<unknown> | unknown;
  configUi?: ConfigUiHandler;
}

function sendJson(response: ServerResponse, statusCode: number, payload: unknown): void {
  const body = JSON.stringify(payload);
  response.writeHead(statusCode, {
    "content-type": "application/json; charset=utf-8",
    "content-length": Buffer.byteLength(body).toString(),
  });
  response.end(body);
}

async function readBody(request: IncomingMessage): Promise<string> {
  const chunks: Buffer[] = [];
  let total = 0;
  for await (const chunk of request) {
    const buffer = typeof chunk === "string" ? Buffer.from(chunk) : chunk;
    total += buffer.length;
    if (total > maxRequestBodyBytes) {
      throw new Error("payload terlalu besar");
    }
    chunks.push(buffer);
  }
  return Buffer.concat(chunks).toString("utf8");
}

const webSecurityHeaders: Record<string, string> = {
  "cache-control": "no-store",
  "x-content-type-options": "nosniff",
  "referrer-policy": "no-referrer",
  "x-frame-options": "DENY",
  "content-security-policy":
    "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
};

function isJsonContentType(request: IncomingMessage): boolean {
  const header = request.headers["content-type"] ?? "";
  const value = Array.isArray(header) ? header[0] ?? "" : header;
  return value.toLowerCase().split(";")[0]?.trim() === "application/json";
}

async function handleRequest(
  request: IncomingMessage,
  response: ServerResponse,
  handler: ControlHandler,
  logger: Logger,
): Promise<void> {
  const method = (request.method ?? "GET").toUpperCase();
  const url = new URL(request.url ?? "/", "http://127.0.0.1");
  if ((method === "GET" || method === "HEAD") && isWebAssetPath(url.pathname)) {
    const asset = await readWebAsset(url.pathname);
    if (asset === null) {
      sendJson(response, 404, { ok: false, message: "aset web tidak ditemukan" });
      return;
    }
    response.writeHead(200, {
      ...webSecurityHeaders,
      "content-type": asset.contentType,
      "content-length": asset.body.length.toString(),
    });
    response.end(method === "HEAD" ? undefined : asset.body);
    return;
  }
  if (method === "GET" && url.pathname === "/api/config") {
    if (handler.configUi === undefined) {
      sendJson(response, 503, { ok: false, error: "UI konfigurasi tidak tersedia" });
      return;
    }
    try {
      sendJson(response, 200, await handler.configUi.getConfig());
    } catch (error) {
      logger.warn(`gagal membaca konfigurasi untuk web UI: ${describeError(error)}`);
      sendJson(response, 503, { ok: false, error: describeError(error) });
    }
    return;
  }
  if (method === "PUT" && url.pathname === "/api/config") {
    if (handler.configUi === undefined) {
      sendJson(response, 503, { ok: false, error: "UI konfigurasi tidak tersedia" });
      return;
    }
    if (!isJsonContentType(request)) {
      sendJson(response, 415, { ok: false, error: "Content-Type harus application/json" });
      return;
    }
    try {
      const raw = await readBody(request);
      let parsed: unknown;
      try {
        parsed = JSON.parse(raw);
      } catch {
        sendJson(response, 400, { ok: false, error: "JSON tidak valid" });
        return;
      }
      const updates = normalizeConfigUpdates(parsed);
      if (updates === null) {
        sendJson(response, 400, { ok: false, error: "Format updates tidak valid" });
        return;
      }
      const result = await handler.configUi.updateConfig(updates);
      sendJson(response, 200, result);
    } catch (error) {
      logger.warn(`gagal menyimpan konfigurasi dari web UI: ${describeError(error)}`);
      sendJson(response, 500, { ok: false, error: describeError(error) });
    }
    return;
  }
  if (method === "GET" && url.pathname === "/api/observability") {
    if (handler.getObservability === undefined) {
      sendJson(response, 503, { ok: false, error: "observability tidak tersedia" });
      return;
    }
    try {
      sendJson(response, 200, await handler.getObservability());
    } catch (error) {
      logger.warn(`gagal membaca observability voice: ${describeError(error)}`);
      sendJson(response, 503, { ok: false, error: describeError(error) });
    }
    return;
  }
  if (method === "GET" && url.pathname === "/voice/status") {
    try {
      sendJson(response, 200, await handler.getVoiceStatus());
    } catch (error) {
      logger.warn(`gagal membaca voice status: ${describeError(error)}`);
      sendJson(response, 500, { ok: false, error: describeError(error) });
    }
    return;
  }
  if (method === "POST" && url.pathname === "/voice/auto-join") {
    try {
      const result = await handler.autoJoinOwner();
      sendJson(response, result.ok ? 200 : 409, result);
    } catch (error) {
      logger.warn(`gagal auto-join voice Owner: ${describeError(error)}`);
      sendJson(response, 500, { ok: false, joined: false, guild_id: "", channel_id: "", message: describeError(error) });
    }
    return;
  }
  if (method === "POST" && url.pathname === "/voice/proactive") {
    try {
      const raw = await readBody(request);
      const parsed: unknown = JSON.parse(raw);
      if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
        sendJson(response, 400, { ok: false, sent: false, message: "payload harus berupa object JSON" });
        return;
      }
      const record = parsed as Record<string, unknown>;
      const text = typeof record.text === "string" ? record.text.trim() : "";
      const guildId = typeof record.guild_id === "string" ? record.guild_id.trim() : "";
      if (text === "") {
        sendJson(response, 400, { ok: false, sent: false, message: "text wajib diisi" });
        return;
      }
      const result = await handler.pushProactiveSpeech(text, guildId);
      sendJson(response, result.ok ? 200 : 409, result);
    } catch (error) {
      logger.warn(`gagal memproses proactive speech: ${describeError(error)}`);
      sendJson(response, 400, { ok: false, sent: false, message: describeError(error) });
    }
    return;
  }
  sendJson(response, 404, { ok: false, message: "endpoint tidak ditemukan" });
}

export function startControlServer(
  host: string,
  port: number,
  handler: ControlHandler,
  logger: Logger,
): Server {
  const server = createServer((request, response) => {
    void handleRequest(request, response, handler, logger);
  });
  server.on("error", (error: Error) => {
    logger.error(`control HTTP server gagal: ${describeError(error)}`);
  });
  server.listen(port, host, () => {
    logger.info(`control HTTP server aktif di http://${host}:${port}`);
  });
  return server;
}
