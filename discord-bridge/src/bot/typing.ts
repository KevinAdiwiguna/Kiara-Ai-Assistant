import type { SendableChannels } from "discord.js";

const typingRefreshIntervalMs = 8000;

export async function withTypingIndicator<T>(
  channel: SendableChannels,
  operation: () => Promise<T>,
): Promise<T> {
  const sendTyping = (): void => {
    void channel.sendTyping().catch(() => undefined);
  };
  sendTyping();
  const interval = setInterval(sendTyping, typingRefreshIntervalMs);
  try {
    return await operation();
  } finally {
    clearInterval(interval);
  }
}
