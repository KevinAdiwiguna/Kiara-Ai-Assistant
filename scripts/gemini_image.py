#!/usr/bin/env python3
import argparse
import asyncio
import base64
import json
import os
import shutil
import sqlite3
import subprocess
import sys
from pathlib import Path

from playwright.async_api import async_playwright


def parse_args():
    parser = argparse.ArgumentParser()
    parser.add_argument("--prompt", required=True)
    parser.add_argument("--input-image", default="")
    parser.add_argument("--aspect-ratio", default="16:9")
    parser.add_argument("--output", required=True)
    parser.add_argument("--timeout", type=int, default=180)
    return parser.parse_args()


def find_brave():
    for candidate in [
        os.environ.get("KIARA_BROWSER_BIN", ""),
        "/usr/bin/brave",
        "/opt/brave-bin/brave",
        "/usr/bin/brave-browser",
    ]:
        if candidate and os.path.exists(candidate):
            return candidate
    found = shutil.which("brave") or shutil.which("brave-browser")
    if found:
        return found
    raise RuntimeError("binary Brave tidak ditemukan")


def prepare_runtime_env():
    uid = os.getuid()
    os.environ.setdefault("XDG_RUNTIME_DIR", f"/run/user/{uid}")
    if not os.environ.get("DBUS_SESSION_BUS_ADDRESS"):
        bus = Path(f"/run/user/{uid}/bus")
        if bus.exists():
            os.environ["DBUS_SESSION_BUS_ADDRESS"] = f"unix:path={bus}"


def prepare_profile():
    source = Path(
        os.environ.get("KIARA_BRAVE_PROFILE", "~/.config/BraveSoftware/Brave-Browser")
    ).expanduser()
    target = Path(
        os.environ.get(
            "KIARA_GEMINI_PROFILE_DIR",
            "~/.local/share/kiara-agent/gemini-browser-profile",
        )
    ).expanduser()
    target.mkdir(parents=True, exist_ok=True)
    os.chmod(target, 0o700)
    (target / "Default").mkdir(parents=True, exist_ok=True)
    for relative in ["Local State", "Default/Preferences", "Default/Secure Preferences"]:
        src = source / relative
        dst = target / relative
        if src.exists():
            dst.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(src, dst)
    source_cookies = source / "Default" / "Cookies"
    target_cookies = target / "Default" / "Cookies"
    for suffix in ["", "-journal", "-wal", "-shm"]:
        candidate = Path(str(target_cookies) + suffix)
        if candidate.exists():
            candidate.unlink()
    if source_cookies.exists():
        try:
            src_db = sqlite3.connect(f"file:{source_cookies}?mode=ro", uri=True)
            dst_db = sqlite3.connect(target_cookies)
            src_db.backup(dst_db)
            dst_db.close()
            src_db.close()
            os.chmod(target_cookies, 0o600)
        except Exception as error:
            print(f"peringatan salin cookies Brave: {error}", file=sys.stderr)
    return target


def output_target(raw_output):
    target = Path(raw_output).expanduser()
    if target.suffix == "":
        target = Path(str(target) + ".png")
    target.parent.mkdir(parents=True, exist_ok=True)
    return target


def save_image_bytes(raw_bytes, mime, target):
    magic = raw_bytes[:16]
    if magic.startswith(b"\x89PNG\r\n\x1a\n"):
        source_suffix = ".png"
    elif magic.startswith(b"\xff\xd8\xff"):
        source_suffix = ".jpg"
    elif magic[0:4] == b"RIFF" and magic[8:12] == b"WEBP":
        source_suffix = ".webp"
    elif magic.startswith(b"GIF8"):
        source_suffix = ".gif"
    else:
        source_suffix = ".png" if "png" in (mime or "").lower() else ".img"
    suffix = target.suffix.lower()
    compatible = (
        (suffix == ".png" and source_suffix == ".png")
        or (suffix in [".jpg", ".jpeg"] and source_suffix == ".jpg")
        or (suffix == ".webp" and source_suffix == ".webp")
    )
    if compatible:
        target.write_bytes(raw_bytes)
        os.chmod(target, 0o644)
        return
    temporary = target.with_name(target.name + ".download" + source_suffix)
    temporary.write_bytes(raw_bytes)
    try:
        result = subprocess.run(
            [
                "/usr/bin/ffmpeg",
                "-y",
                "-loglevel",
                "error",
                "-i",
                str(temporary),
                str(target),
            ],
            capture_output=True,
            text=True,
        )
        if result.returncode != 0:
            raise RuntimeError(f"gagal mengonversi gambar: {result.stderr.strip()}")
    finally:
        if temporary.exists():
            temporary.unlink()
    os.chmod(target, 0o644)


async def collect_images(page):
    return await page.evaluate(
        """() => [...document.querySelectorAll('img')].map(img => ({
            src: img.currentSrc || img.src || '',
            width: img.naturalWidth || 0,
            height: img.naturalHeight || 0,
            alt: img.alt || '',
            cls: (img.className || '').toString()
        })).filter(item => item.src !== '')"""
    )


async def fetch_image_payload(page, context, source):
    if source.startswith("data:"):
        header, data = source.split(",", 1)
        mime = header[5:].split(";")[0]
        return base64.b64decode(data), mime
    if source.startswith("blob:"):
        try:
            payload = await page.evaluate(
                """(src) => {
                    const img = [...document.images].find(item => (item.currentSrc || item.src) === src);
                    if (!img) {
                        throw new Error('elemen gambar tidak ditemukan');
                    }
                    const canvas = document.createElement('canvas');
                    canvas.width = img.naturalWidth;
                    canvas.height = img.naturalHeight;
                    const context = canvas.getContext('2d');
                    context.drawImage(img, 0, 0);
                    const dataUrl = canvas.toDataURL('image/png');
                    return { mime: 'image/png', data: dataUrl.split(',')[1] };
                }""",
                source,
            )
            return base64.b64decode(payload["data"]), payload.get("mime", "image/png")
        except Exception:
            payload = await page.evaluate(
                """async (src) => {
                    const response = await fetch(src);
                    const blob = await response.blob();
                    const buffer = await blob.arrayBuffer();
                    const bytes = new Uint8Array(buffer);
                    let binary = '';
                    const chunk = 0x8000;
                    for (let index = 0; index < bytes.length; index += chunk) {
                        binary += String.fromCharCode.apply(null, bytes.subarray(index, index + chunk));
                    }
                    return { mime: blob.type || '', data: btoa(binary) };
                }""",
                source,
            )
            return base64.b64decode(payload["data"]), payload.get("mime", "")
    response = await context.request.get(source)
    if not response.ok:
        raise RuntimeError(f"gagal mengunduh gambar: HTTP {response.status}")
    return await response.body(), response.headers.get("content-type", "")


async def run(args):
    prepare_runtime_env()
    brave = find_brave()
    profile = prepare_profile()
    input_image = Path(args.input_image).expanduser() if args.input_image else None
    if input_image is not None and not input_image.is_file():
        raise RuntimeError(f"gambar input tidak ditemukan: {input_image}")
    target = output_target(args.output)
    ratio = (args.aspect_ratio or "16:9").strip() or "16:9"
    prompt = args.prompt.strip()
    if not prompt:
        raise RuntimeError("prompt wajib diisi")
    if input_image is not None:
        instruction = (
            f"Gunakan gambar referensi yang diunggah sebagai acuan utama dan pertahankan karakter/elemen utamanya. "
            f"Buatkan gambar wallpaper baru dengan rasio aspek {ratio}. {prompt}"
        )
    else:
        instruction = f"Buatkan gambar dengan rasio aspek {ratio}. {prompt}"

    async with async_playwright() as playwright:
        context = await playwright.chromium.launch_persistent_context(
            user_data_dir=str(profile),
            executable_path=brave,
            headless=False,
            accept_downloads=True,
            ignore_default_args=["--password-store=basic", "--use-mock-keychain"],
            args=[
                "--no-first-run",
                "--no-default-browser-check",
                "--disable-blink-features=AutomationControlled",
                "--window-size=1400,1000",
            ],
            viewport={"width": 1400, "height": 1000},
        )
        page = context.pages[0] if context.pages else await context.new_page()
        try:
            await page.goto(
                "https://gemini.google.com/app",
                wait_until="domcontentloaded",
                timeout=60000,
            )
            await page.wait_for_timeout(4000)
            editor = page.locator(
                'div[contenteditable="true"][aria-label*="perintah"], div[contenteditable="true"][aria-label*="prompt"], div.ql-editor[contenteditable="true"]'
            ).first
            try:
                await editor.wait_for(state="visible", timeout=30000)
            except Exception:
                body = (await page.locator("body").inner_text()).strip()[:300]
                raise RuntimeError(
                    f"editor Gemini tidak ditemukan; pastikan sesi Brave sudah login Google ({body})"
                )
            await editor.click()
            await page.keyboard.press("Control+A")
            await page.keyboard.press("Backspace")

            if input_image is not None:
                file_input = page.locator('input[type="file"][accept*="image"]').first
                if await file_input.count() == 0:
                    file_input = page.locator('input[type="file"]').first
                if await file_input.count() == 0:
                    raise RuntimeError("input upload gambar Gemini tidak ditemukan")
                await file_input.set_input_files(str(input_image))
                await page.wait_for_timeout(4000)
                upload_body = (await page.locator("body").inner_text()).lower()
                if "mengunggah" in upload_body or "uploading" in upload_body:
                    await page.wait_for_timeout(4000)

            baseline = {
                item["src"]
                for item in await collect_images(page)
                if item.get("src") and item.get("width", 0) >= 128
            }
            await editor.click()
            await page.keyboard.insert_text(instruction)
            await page.wait_for_timeout(800)
            send_button = page.locator(
                'button[aria-label="Kirim pesan"], button[aria-label="Send message"], button[aria-label="Send"]'
            ).first
            if await send_button.count() > 0 and await send_button.is_visible():
                await send_button.click()
            else:
                await page.keyboard.press("Enter")

            deadline = asyncio.get_event_loop().time() + max(args.timeout, 30)
            generated = None
            while asyncio.get_event_loop().time() < deadline:
                await page.wait_for_timeout(2500)
                images = await collect_images(page)
                candidates = [
                    item
                    for item in images
                    if item["src"] not in baseline
                    and item.get("width", 0) >= 512
                    and item.get("height", 0) >= 512
                    and not item["src"].startswith("https://ssl.gstatic.com")
                    and not item["src"].startswith("https://www.gstatic.com")
                ]
                if candidates:
                    await page.wait_for_timeout(4000)
                    images = await collect_images(page)
                    candidates = [
                        item
                        for item in images
                        if item["src"] not in baseline
                        and item.get("width", 0) >= 512
                        and item.get("height", 0) >= 512
                        and not item["src"].startswith("https://ssl.gstatic.com")
                        and not item["src"].startswith("https://www.gstatic.com")
                    ]
                    if candidates:
                        generated = max(
                            candidates,
                            key=lambda item: item.get("width", 0) * item.get("height", 0),
                        )
                        break
            if generated is None:
                body = (await page.locator("body").inner_text()).strip()[-500:]
                raise RuntimeError(f"Gemini tidak menghasilkan gambar dalam batas waktu ({body})")
            raw_bytes, mime = await fetch_image_payload(page, context, generated["src"])
            if not raw_bytes:
                raise RuntimeError("hasil gambar Gemini kosong")
            save_image_bytes(raw_bytes, mime, target)
            return {
                "ok": True,
                "output_path": str(target.resolve()),
                "width": generated.get("width", 0),
                "height": generated.get("height", 0),
                "mime": mime or "image/png",
            }
        finally:
            await context.close()


def main():
    try:
        args = parse_args()
        result = asyncio.run(run(args))
        print(json.dumps(result, ensure_ascii=False))
    except Exception as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
