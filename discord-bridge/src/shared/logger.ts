type Level = "info" | "warn" | "error";

export interface Logger {
  info(message: string): void;
  warn(message: string): void;
  error(message: string): void;
}

function timestamp(): string {
  return new Date().toISOString().slice(11, 19);
}

function write(level: Level, scope: string, message: string): void {
  const line = `${timestamp()} ${level.toUpperCase().padEnd(5)} ${scope}: ${message}`;
  if (level === "error") {
    console.error(line);
    return;
  }
  if (level === "warn") {
    console.warn(line);
    return;
  }
  console.log(line);
}

export function createLogger(scope: string): Logger {
  return {
    info: (message) => write("info", scope, message),
    warn: (message) => write("warn", scope, message),
    error: (message) => write("error", scope, message),
  };
}

export function describeError(error: unknown): string {
  if (error instanceof Error) {
    return error.message;
  }
  if (typeof error === "string") {
    return error;
  }
  return "kesalahan tidak diketahui";
}
