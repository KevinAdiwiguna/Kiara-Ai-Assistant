const defaultMinClauseChars = 4;
const defaultMaxClauseChars = 180;

export interface ClauseBufferOptions {
  minClauseChars?: number;
  maxClauseChars?: number;
  onClause: (clause: string) => void;
}

function alphanumericCount(value: string): number {
  const matches = value.match(/[\p{L}\p{N}]/gu);
  return matches === null ? 0 : matches.length;
}

function normalized(value: string): string {
  return value.replace(/\s+/g, " ").trim();
}

function isDigit(value: string | undefined): boolean {
  return value !== undefined && value >= "0" && value <= "9";
}

export class ClauseBuffer {
  private buffer = "";
  private readonly minClauseChars: number;
  private readonly maxClauseChars: number;

  constructor(private readonly options: ClauseBufferOptions) {
    this.minClauseChars = Math.max(1, options.minClauseChars ?? defaultMinClauseChars);
    this.maxClauseChars = Math.max(this.minClauseChars + 8, options.maxClauseChars ?? defaultMaxClauseChars);
  }

  push(delta: string): void {
    if (delta === "") {
      return;
    }
    this.buffer += delta;
    this.flushBoundaries();
  }

  flush(): void {
    const remainder = normalized(this.buffer);
    this.buffer = "";
    if (remainder !== "") {
      this.options.onClause(remainder);
    }
  }

  private flushBoundaries(): void {
    for (;;) {
      const cut = this.findCut();
      if (cut <= 0) {
        return;
      }
      const clause = normalized(this.buffer.slice(0, cut));
      this.buffer = this.buffer.slice(cut);
      if (clause !== "") {
        this.options.onClause(clause);
      }
    }
  }

  private findCut(): number {
    const text = this.buffer;
    const limit = Math.min(text.length, this.maxClauseChars);
    for (let index = 0; index < limit; index += 1) {
      const character = text.charAt(index);
      if (character === "\n" || character === "\r") {
        const candidate = text.slice(0, index);
        if (alphanumericCount(candidate) >= this.minClauseChars) {
          return index + 1;
        }
        continue;
      }
      if (character === "…") {
        if (alphanumericCount(text.slice(0, index)) >= this.minClauseChars) {
          return this.includeTrailingClosers(index + 1);
        }
        continue;
      }
      if (character === ".") {
        if (text.charAt(index + 1) === ".") {
          if (text.charAt(index + 2) !== ".") {
            return -1;
          }
          if (alphanumericCount(text.slice(0, index)) >= this.minClauseChars) {
            return this.includeTrailingClosers(index + 3);
          }
          index += 2;
          continue;
        }
        if (isDigit(text.charAt(index - 1)) && isDigit(text.charAt(index + 1))) {
          continue;
        }
      }
      if (character === "," || character === "—" || character === "." || character === "?" || character === "!") {
        if (alphanumericCount(text.slice(0, index)) >= this.minClauseChars) {
          return this.includeTrailingClosers(index + 1);
        }
      }
    }
    if (text.length >= this.maxClauseChars) {
      const window = text.slice(0, this.maxClauseChars);
      const space = window.lastIndexOf(" ");
      const cut = space >= this.minClauseChars ? space + 1 : this.maxClauseChars;
      return cut;
    }
    return -1;
  }

  private includeTrailingClosers(start: number): number {
    let end = start;
    while (end < this.buffer.length) {
      const next = this.buffer.charAt(end);
      if (next === "\"" || next === "'" || next === ")" || next === "]" || next === "”" || next === "’") {
        end += 1;
        continue;
      }
      break;
    }
    return end;
  }
}
