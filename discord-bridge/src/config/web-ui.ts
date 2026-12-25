import { readFile } from "node:fs/promises";

export interface WebAsset {
  contentType: string;
  body: Buffer;
}

const assetPaths: Record<string, { file: string; contentType: string }> = {
  "/": { file: "./web/index.html", contentType: "text/html; charset=utf-8" },
  "/config": { file: "./web/index.html", contentType: "text/html; charset=utf-8" },
  "/assets/styles.css": { file: "./web/styles.css", contentType: "text/css; charset=utf-8" },
  "/assets/app.js": { file: "./web/app.js", contentType: "text/javascript; charset=utf-8" },
  "/favicon.svg": { file: "./web/favicon.svg", contentType: "image/svg+xml; charset=utf-8" },
};

export function isWebAssetPath(pathname: string): boolean {
  return pathname in assetPaths || pathname === "/config";
}

export async function readWebAsset(pathname: string): Promise<WebAsset | null> {
  const asset = assetPaths[pathname];
  if (asset === undefined) {
    return null;
  }
  try {
    const body = await readFile(new URL(asset.file, import.meta.url));
    return { contentType: asset.contentType, body };
  } catch {
    return null;
  }
}
