export function textSessionId(channelId: string): string {
  return `text:${channelId.trim()}`;
}

export function voiceSessionId(guildId: string): string {
  return `voice:${guildId.trim()}`;
}

export function voiceGuestSessionId(guildId: string, userId: string): string {
  return `voice-guest:${guildId.trim()}:${userId.trim()}`;
}
