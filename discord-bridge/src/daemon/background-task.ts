import type { BackgroundTaskEvent, BackgroundTaskStatus } from "./protocol.ts";

export function isTerminalBackgroundStatus(status: BackgroundTaskStatus): boolean {
  return status === "completed" || status === "failed" || status === "cancelled";
}

export function isReportableBackgroundStatus(status: BackgroundTaskStatus): boolean {
  return status === "completed" || status === "failed";
}

function clamp(value: string, limit: number): string {
  if (value.length <= limit) {
    return value;
  }
  return `${value.slice(0, limit)}\n… (output dipotong)`;
}

export function formatBackgroundFollowUp(event: BackgroundTaskEvent): string {
  const label = event.status === "completed" ? "selesai" : "gagal";
  const lines = [
    `[Laporan otomatis tugas background: ${event.jobId}]`,
    `Status: ${label}.`,
    `Tool: ${event.tool}`,
  ];
  if (event.arguments.trim() !== "") {
    lines.push(`Argumen: ${clamp(event.arguments.trim(), 500)}`);
  }
  if (event.status === "completed") {
    const output = event.output.trim();
    lines.push(`Output:\n${clamp(output === "" ? "(kosong)" : output, 3500)}`);
  } else {
    const failure = event.error.trim() !== "" ? event.error.trim() : event.output.trim();
    lines.push(`Error:\n${clamp(failure === "" ? "(tidak diketahui)" : failure, 2000)}`);
  }
  lines.push(
    "Ini laporan otomatis tugas background, bukan pesan baru user. " +
      "Jika tujuan awal masih perlu langkah lanjutan, lanjutkan pekerjaan itu sekarang (boleh memanggil tool lagi, termasuk tool yang sama) " +
      "tanpa mengumumkan setiap langkah. Jika sudah selesai atau butuh keputusan user, beri ringkasan singkat 1-2 kalimat. " +
      "Jangan mengulang ack 'bentar ya'.",
  );
  return lines.join("\n");
}

const cancelPrefix = /^(?:(?:tolong|kiara|eh|coba)\s+)*/;
const cancelVerb = "(?:batalkan|batalin|batalkanlah|hentikan|cancelin|berhenti|batal|cancel|stop)";
const cancelSuffix = /^(?:\s+(?:dulu|sekarang|ya|yaa|dong|deh|semua|aja|saja|tugas|job|background|task|tugasnya|jobnya|itu|it|that|yang|lur|lagi|berjalan|jalan))*$/;

export function isBackgroundCancelCommand(transcript: string): boolean {
  const normalized = transcript
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s]/gu, " ")
    .replace(/\s+/g, " ")
    .trim();
  if (normalized === "") {
    return false;
  }
  const trimmed = normalized.replace(cancelPrefix, "");
  const match = new RegExp(`^${cancelVerb}(.*)$`).exec(trimmed);
  if (match === null) {
    return false;
  }
  return cancelSuffix.test(match[1] ?? "");
}
