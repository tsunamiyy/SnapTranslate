import type { TextBlock } from "../mygo";

const FONT_FAMILY =
  '"Noto Sans SC", "PingFang SC", "HarmonyOS Sans SC", "Segoe UI Variable Text", "Microsoft YaHei", system-ui, sans-serif';

/**
 * Splits mixed CJK and Latin text into wrapped lines that fit within maxWidth.
 */
function wrapText(
  ctx: CanvasRenderingContext2D,
  text: string,
  maxWidth: number
): string[] {
  const paragraphs = text.split(/\r?\n/);
  const lines: string[] = [];

  for (const para of paragraphs) {
    if (!para) {
      lines.push("");
      continue;
    }
    let current = "";
    const tokens = para.match(/[A-Za-z0-9_'-]+|\s+|./gu) ?? [para];
    for (const token of tokens) {
      const candidate = current + token;
      if (ctx.measureText(candidate).width <= maxWidth || current === "") {
        if (current === "" && ctx.measureText(token).width > maxWidth) {
          let part = "";
          for (const ch of token) {
            if (ctx.measureText(part + ch).width > maxWidth && part !== "") {
              lines.push(part);
              part = ch;
            } else {
              part += ch;
            }
          }
          current = part;
        } else {
          current = candidate;
        }
      } else {
        lines.push(current.trimEnd());
        current = token.trimStart();
      }
    }
    if (current.length > 0) {
      lines.push(current.trimEnd());
    }
  }
  return lines.length > 0 ? lines : [text];
}

function drawRoundedRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number
) {
  const radius = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + radius, y);
  ctx.lineTo(x + w - radius, y);
  ctx.quadraticCurveTo(x + w, y, x + w, y + radius);
  ctx.lineTo(x + w, y + h - radius);
  ctx.quadraticCurveTo(x + w, y + h, x + w - radius, y + h);
  ctx.lineTo(x + radius, y + h);
  ctx.quadraticCurveTo(x, y + h, x, y + h - radius);
  ctx.lineTo(x, y + radius);
  ctx.quadraticCurveTo(x, y, x + radius, y);
  ctx.closePath();
}

/**
 * Computes maximum safe rightward width for a single-line label (e.g. a narrow Chinese menu
 * item translated into wider English) without colliding with neighboring blocks on the same row.
 */
function computeMaxExpandWidth(
  blocks: TextBlock[],
  idx: number,
  canvasRightLimit: number
): number {
  const cur = blocks[idx]!;
  let rightLimit = canvasRightLimit;
  const curMidY = cur.y + cur.height / 2;

  for (let j = 0; j < blocks.length; j++) {
    if (j === idx) continue;
    const other = blocks[j]!;
    const overlapsY =
      curMidY >= other.y - 4 && curMidY <= other.y + other.height + 4;
    if (overlapsY && other.x > cur.x + cur.width * 0.5) {
      rightLimit = Math.min(rightLimit, other.x - 6);
    }
  }
  return Math.max(cur.width, rightLimit - cur.x);
}

/**
 * Draws translated text blocks directly over their original bounding rectangles
 * on a Canvas 2D context, expanding single-line labels cleanly into adjacent whitespace
 * so translated text is crisp and never clipped.
 */
export function drawInPlaceBlocks(
  ctx: CanvasRenderingContext2D,
  blocks: TextBlock[],
  offsetX = 0,
  offsetY = 0,
  scaleX = 1,
  scaleY = 1
) {
  ctx.save();
  ctx.textBaseline = "top";
  ctx.textAlign = "left";

  const canvasW = (ctx.canvas?.width || 2000) - offsetX;
  const rightMarginPx = Math.max(6, canvasW / Math.max(scaleX, 0.01) - 6);

  for (let idx = 0; idx < blocks.length; idx++) {
    const block = blocks[idx]!;
    const translated = (block.translated || "").trim();
    if (!translated || block.width <= 2 || block.height <= 2) continue;

    const pad = Math.max(2, Math.min(5, block.height * 0.12));
    const isSingleLine = (block.lineCount || 1) <= 1 && !translated.includes("\n");

    let targetW = block.width;
    let chosenFontSize = Math.max(
      11,
      Math.min(48, (block.height / Math.max(1, block.lineCount || 1)) * 0.78)
    );

    // For single-line labels (menus, buttons, headings), expand smoothly into free right whitespace
    // before shrinking font size so short Chinese labels translated to English never get clipped!
    if (isSingleLine) {
      const preferredSize = Math.max(11.5, Math.min(36, block.height * 0.76));
      ctx.font = `500 ${preferredSize.toFixed(1)}px ${FONT_FAMILY}`;
      const neededW = ctx.measureText(translated).width + 8;
      if (neededW > block.width) {
        const maxW = computeMaxExpandWidth(blocks, idx, rightMarginPx);
        targetW = Math.min(maxW, Math.max(block.width, neededW));
      }
      chosenFontSize = preferredSize;
    }

    const bx = offsetX + (block.x - pad) * scaleX;
    const by = offsetY + (block.y - pad) * scaleY;
    const bw = (targetW + pad * 2) * scaleX;
    const bh = (block.height + pad * 2) * scaleY;

    // Paint cleanly over original text using sampled surrounding background color.
    ctx.fillStyle = block.bgColor || "#ffffff";
    drawRoundedRect(ctx, bx, by, bw, bh, Math.min(5, bh * 0.2));
    ctx.fill();

    const innerPadX = Math.max(2, Math.min(5, bw * 0.03));
    const innerPadY = Math.max(1, Math.min(4, bh * 0.04));
    const availW = Math.max(12, bw - innerPadX * 2);
    const availH = Math.max(10, bh - innerPadY * 2);

    let bestSize = 10;
    let bestLines = [translated];

    if (isSingleLine) {
      // Fit neatly on a single line first down to 10.5px, otherwise wrap cleanly.
      let lo = 10.5;
      let hi = Math.max(lo, chosenFontSize * scaleY);
      ctx.font = `500 ${hi.toFixed(1)}px ${FONT_FAMILY}`;
      if (ctx.measureText(translated).width <= availW) {
        bestSize = hi;
        bestLines = [translated];
      } else {
        ctx.font = `500 ${lo.toFixed(1)}px ${FONT_FAMILY}`;
        if (ctx.measureText(translated).width <= availW) {
          for (let i = 0; i < 8; i++) {
            const mid = (lo + hi) / 2;
            ctx.font = `500 ${mid.toFixed(1)}px ${FONT_FAMILY}`;
            if (ctx.measureText(translated).width <= availW) {
              bestSize = mid;
              lo = mid;
            } else {
              hi = mid;
            }
          }
          bestLines = [translated];
        } else {
          // Multi-line fallback inside expanded box
          let wLo = 9.5;
          let wHi = Math.max(wLo, chosenFontSize * scaleY);
          for (let i = 0; i < 8; i++) {
            const mid = (wLo + wHi) / 2;
            ctx.font = `500 ${mid.toFixed(1)}px ${FONT_FAMILY}`;
            const wrapped = wrapText(ctx, translated, availW);
            if (wrapped.length * mid * 1.2 <= availH + 2) {
              bestSize = mid;
              bestLines = wrapped;
              wLo = mid;
            } else {
              wHi = mid;
            }
          }
        }
      }
    } else {
      let lo = 9.5;
      let hi = Math.max(12, chosenFontSize * scaleY);
      for (let iter = 0; iter < 10; iter++) {
        const mid = (lo + hi) / 2;
        ctx.font = `500 ${mid.toFixed(1)}px ${FONT_FAMILY}`;
        const wrapped = wrapText(ctx, translated, availW);
        if (wrapped.length * mid * 1.24 <= availH + 2) {
          bestSize = mid;
          bestLines = wrapped;
          lo = mid;
        } else {
          hi = mid;
        }
      }
    }

    ctx.font = `500 ${bestSize.toFixed(1)}px ${FONT_FAMILY}`;
    const lineHeight = bestSize * 1.22;
    const totalTextH = bestLines.length * lineHeight;
    const startY = by + Math.max(innerPadY, (bh - totalTextH) / 2);

    ctx.save();
    drawRoundedRect(ctx, bx, by, bw, bh, Math.min(5, bh * 0.2));
    ctx.clip();
    ctx.fillStyle = block.fgColor || "#18181b";

    for (let i = 0; i < bestLines.length; i++) {
      const line = bestLines[i] ?? "";
      ctx.fillText(line, bx + innerPadX, startY + i * lineHeight);
    }
    ctx.restore();
  }

  ctx.restore();
}

/**
 * Loads a data URL into an HTMLImageElement.
 */
export function loadImage(dataUrl: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => resolve(img);
    img.onerror = (e) => reject(e);
    img.src = dataUrl;
  });
}

/**
 * Produces a crisp 3x HiDPI PNG data URL with translated text painted directly in place.
 * Upscaling the canvas before drawing translated text keeps the text razor-sharp even
 * when zoomed in up to 400% in the preview viewport!
 */
export async function renderInPlaceDataURL(
  imageDataUrl: string,
  blocks: TextBlock[]
): Promise<string> {
  const img = await loadImage(imageDataUrl);
  const origW = img.naturalWidth || img.width;
  const origH = img.naturalHeight || img.height;

  // Choose up to 3x supersampling while capping total output dimension to stay snappy in memory.
  const maxDim = Math.max(origW, origH, 1);
  const hiDpiScale = Math.max(1, Math.min(3, Math.floor((3600 / maxDim) * 10) / 10));

  const canvas = document.createElement("canvas");
  canvas.width = Math.round(origW * hiDpiScale);
  canvas.height = Math.round(origH * hiDpiScale);
  const ctx = canvas.getContext("2d");
  if (!ctx) return imageDataUrl;

  ctx.imageSmoothingEnabled = true;
  ctx.imageSmoothingQuality = "high";
  ctx.drawImage(img, 0, 0, canvas.width, canvas.height);

  if (blocks.length > 0) {
    drawInPlaceBlocks(ctx, blocks, 0, 0, hiDpiScale, hiDpiScale);
  }
  return canvas.toDataURL("image/png");
}
