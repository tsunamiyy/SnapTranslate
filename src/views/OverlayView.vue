<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from "vue";
import AppIcon from "../components/AppIcon.vue";
import { useI18n } from "../i18n";
import {
  events,
  Service,
  type CaptureSession,
  type TextBlock,
  type TranslationRecord,
} from "../mygo";
import { drawInPlaceBlocks, loadImage } from "../utils/inplaceRenderer";
import { translateImageSmart } from "../utils/ocrPipeline";

const { t } = useI18n();

type ToolType =
  | "select"
  | "rect"
  | "ellipse"
  | "arrow"
  | "pen"
  | "highlighter"
  | "mosaic"
  | "text";

interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

interface Annotation {
  id: number;
  type: Exclude<ToolType, "select">;
  color: string;
  size: number;
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  points?: Array<{ x: number; y: number }>;
  text?: string;
}

type HandleName =
  | "nw"
  | "n"
  | "ne"
  | "e"
  | "se"
  | "s"
  | "sw"
  | "w"
  | "move";

const COLORS = [
  "#ef4444",
  "#f97316",
  "#eab308",
  "#22c55e",
  "#06b6d4",
  "#3b82f6",
  "#ffffff",
  "#0f172a",
];

const SIZES = computed(() => [
  { label: t.value.overlay.sizeThin, value: 2 },
  { label: t.value.overlay.sizeMedium, value: 4 },
  { label: t.value.overlay.sizeThick, value: 8 },
]);

const canvasRef = ref<HTMLCanvasElement | null>(null);
const magCanvasRef = ref<HTMLCanvasElement | null>(null);
const textInputRef = ref<HTMLInputElement | null>(null);

const session = ref<CaptureSession | null>(null);
let sourceImg: HTMLImageElement | null = null;
let offscreenSource: HTMLCanvasElement | null = null;

// Selection in physical image pixel coordinates.
const selection = ref<Rect | null>(null);
const hoverWindow = ref<Rect | null>(null);
const pressedHoverWindow = ref<Rect | null>(null);
const isSelecting = ref(false);
const dragMoved = ref(false);
const activeHandle = ref<HandleName | null>(null);
const dragStart = ref({ x: 0, y: 0 });
const origSelection = ref<Rect | null>(null);

function detectHoverWindow(px: number, py: number): Rect | null {
  const wins = session.value?.windows;
  if (!wins || wins.length === 0) return null;
  for (const w of wins) {
    if (px >= w.x && px <= w.x + w.w && py >= w.y && py <= w.y + w.h) {
      return { x: w.x, y: w.y, w: w.w, h: w.h };
    }
  }
  return null;
}

const hoverWindowCss = computed(() => {
  const hw = pressedHoverWindow.value ?? hoverWindow.value;
  if (!hw || hasValidSelection.value || (isSelecting.value && dragMoved.value)) return null;
  return physToCssRect(hw);
});

// Cursor tracking for crosshair & magnifier.
const cursorCss = ref({ x: -100, y: -100 });
const cursorPhys = ref({ x: 0, y: 0 });
const cursorHex = ref("#000000");
let nativeMouseSeen = false;
let cursorPollTimer: number | null = null;

function stopCursorPoll() {
  if (cursorPollTimer !== null) {
    window.clearInterval(cursorPollTimer);
    cursorPollTimer = null;
  }
}

function startCursorPoll() {
  stopCursorPoll();
  nativeMouseSeen = false;
  let busy = false;
  cursorPollTimer = window.setInterval(async () => {
    if (nativeMouseSeen || hasValidSelection.value || !session.value || busy) {
      if (nativeMouseSeen || hasValidSelection.value) stopCursorPoll();
      return;
    }
    busy = true;
    try {
      const pos = await Service.getOverlayCursorPos();
      const s = session.value;
      if (s && pos.x >= 0 && pos.y >= 0 && !nativeMouseSeen && !hasValidSelection.value) {
        if (pos.x !== cursorPhys.value.x || pos.y !== cursorPhys.value.y) {
          cursorPhys.value = { x: pos.x, y: pos.y };
          cursorCss.value = {
            x: s.physWidth > 0 ? (pos.x / s.physWidth) * window.innerWidth : pos.x,
            y: s.physHeight > 0 ? (pos.y / s.physHeight) * window.innerHeight : pos.y,
          };
          hoverWindow.value = detectHoverWindow(pos.x, pos.y);
          renderCanvas();
          updateMagnifier();
        }
      }
    } finally {
      busy = false;
    }
  }, 24);
}

// Annotation state.
const activeTool = ref<ToolType>("select");
const activeColor = ref("#ef4444");
const activeSize = ref(4);
const annotations = ref<Annotation[]>([]);
const redoStack = ref<Annotation[]>([]);
const currentAnno = ref<Annotation | null>(null);
let annoSeq = 1;

// Text tool inline editor.
const textEditor = ref<{
  visible: boolean;
  cssX: number;
  cssY: number;
  physX: number;
  physY: number;
  value: string;
}>({
  visible: false,
  cssX: 0,
  cssY: 0,
  physX: 0,
  physY: 0,
  value: "",
});

// In-place translation state directly inside the overlay!
const translating = ref(false);
const translateError = ref("");
const translationRec = ref<TranslationRecord | null>(null);
const showInPlaceOverlay = ref(false);
const showQuickCard = ref(false);
const toastText = ref("");
let toastTimer: number | null = null;

function showToast(msg: string) {
  toastText.value = msg;
  if (toastTimer) window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    toastText.value = "";
  }, 1800);
}

const cssScaleX = computed(() => {
  const s = session.value;
  if (!s || window.innerWidth === 0) return 1;
  return s.physWidth / window.innerWidth;
});

const cssScaleY = computed(() => {
  const s = session.value;
  if (!s || window.innerHeight === 0) return 1;
  return s.physHeight / window.innerHeight;
});

function cssToPhys(cx: number, cy: number) {
  const s = session.value;
  if (!s) return { x: cx, y: cy };
  return {
    x: Math.max(0, Math.min(s.physWidth, Math.round((cx / window.innerWidth) * s.physWidth))),
    y: Math.max(0, Math.min(s.physHeight, Math.round((cy / window.innerHeight) * s.physHeight))),
  };
}

function physToCssRect(r: Rect) {
  const sx = cssScaleX.value || 1;
  const sy = cssScaleY.value || 1;
  return {
    x: r.x / sx,
    y: r.y / sy,
    w: r.w / sx,
    h: r.h / sy,
  };
}

const hasValidSelection = computed(() => {
  const r = selection.value;
  return r !== null && r.w >= 6 && r.h >= 6;
});

const selectionCss = computed(() => {
  if (!selection.value) return null;
  return physToCssRect(selection.value);
});

// Position the floating toolbar neatly below or above the selection without clipping.
const toolbarStyle = computed(() => {
  const r = selectionCss.value;
  if (!r) return {};
  const estWidth = 680;
  const estHeight = 46;
  const vw = window.innerWidth;
  const vh = window.innerHeight;

  let left = r.x + r.w - estWidth;
  if (left < 12) left = Math.max(12, r.x);
  if (left + estWidth > vw - 12) left = Math.max(12, vw - estWidth - 12);

  let top = r.y + r.h + 10;
  if (top + estHeight > vh - 12) {
    top = r.y - estHeight - 10;
  }
  if (top < 12) {
    top = Math.max(12, r.y + r.h - estHeight - 10);
  }
  return {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
  };
});

// Position the secondary color/size bar right next to the main toolbar.
const subbarStyle = computed(() => {
  const r = selectionCss.value;
  if (!r) return {};
  const mainPos = toolbarStyle.value;
  const mainTop = parseFloat((mainPos.top as string) || "0");
  const mainLeft = parseFloat((mainPos.left as string) || "0");
  const vh = window.innerHeight;
  let top = mainTop + 52;
  if (top + 40 > vh - 8) {
    top = mainTop - 44;
  }
  return {
    left: `${Math.round(mainLeft)}px`,
    top: `${Math.round(Math.max(8, top))}px`,
  };
});

// Position quick translation summary card beside the selection.
const quickCardStyle = computed(() => {
  const r = selectionCss.value;
  if (!r) return {};
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const cardW = 360;
  const cardH = 240;

  let left = r.x + r.w + 14;
  if (left + cardW > vw - 12) {
    left = r.x - cardW - 14;
  }
  if (left < 12) {
    left = Math.max(12, vw - cardW - 16);
  }
  let top = Math.max(12, Math.min(vh - cardH - 12, r.y));
  return {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
  };
});

const magnifierStyle = computed(() => {
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const magW = 148;
  const magH = 166;
  let left = cursorCss.value.x + 22;
  let top = cursorCss.value.y + 22;
  if (left + magW > vw - 8) left = cursorCss.value.x - magW - 22;
  if (top + magH > vh - 8) top = cursorCss.value.y - magH - 22;
  return {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
  };
});

const showMagnifier = computed(() => {
  return (
    session.value !== null &&
    !hasValidSelection.value &&
    cursorCss.value.x >= 0
  );
});

const showStyleBar = computed(() => {
  return (
    hasValidSelection.value &&
    !isSelecting.value &&
    activeTool.value !== "select"
  );
});

async function loadSession(s: CaptureSession) {
  session.value = s;
  selection.value = null;
  hoverWindow.value = null;
  pressedHoverWindow.value = null;
  isSelecting.value = false;
  dragMoved.value = false;
  activeHandle.value = null;
  activeTool.value = "select";
  annotations.value = [];
  redoStack.value = [];
  currentAnno.value = null;
  textEditor.value.visible = false;
  translating.value = false;
  translateError.value = "";
  translationRec.value = null;
  showInPlaceOverlay.value = false;
  showQuickCard.value = false;

  // Immediately initialize crosshair, magnifier, and hovered window at the exact cursor location from Go
  const initPx = s.initCursorX ?? Math.round(s.physWidth / 2);
  const initPy = s.initCursorY ?? Math.round(s.physHeight / 2);
  cursorPhys.value = { x: initPx, y: initPy };
  cursorCss.value = {
    x: s.physWidth > 0 ? (initPx / s.physWidth) * window.innerWidth : window.innerWidth / 2,
    y: s.physHeight > 0 ? (initPy / s.physHeight) * window.innerHeight : window.innerHeight / 2,
  };
  hoverWindow.value = detectHoverWindow(initPx, initPy);

  const img = await loadImage(s.imageDataUrl);
  sourceImg = img;

  const off = document.createElement("canvas");
  off.width = s.physWidth;
  off.height = s.physHeight;
  const octx = off.getContext("2d", { willReadFrequently: true });
  if (octx) {
    octx.drawImage(img, 0, 0, s.physWidth, s.physHeight);
  }
  offscreenSource = off;

  await nextTick();
  const canvas = canvasRef.value;
  if (canvas) {
    canvas.width = s.physWidth;
    canvas.height = s.physHeight;
  }
  renderCanvas();
  updateMagnifier();
  startCursorPoll();

  // Notify Go backend right after the first frame is painted for zero-flicker reveal.
  requestAnimationFrame(() => {
    window.focus();
    void Service.notifyOverlayReady(s.sessionId);
  });
}

function renderCanvas() {
  const canvas = canvasRef.value;
  const s = session.value;
  if (!canvas || !s || !sourceImg) return;
  const ctx = canvas.getContext("2d");
  if (!ctx) return;

  ctx.clearRect(0, 0, canvas.width, canvas.height);
  ctx.drawImage(sourceImg, 0, 0, canvas.width, canvas.height);

  // Darken everything outside the selected (or auto-hovered window) region.
  ctx.save();
  ctx.fillStyle = "rgba(7, 11, 22, 0.52)";
  const sel = selection.value;
  const hasSel = !!(sel && sel.w > 0 && sel.h > 0);
  const previewWin = !hasSel
    ? (pressedHoverWindow.value ?? (!isSelecting.value ? hoverWindow.value : null))
    : null;
  const brightRect = hasSel ? sel : previewWin;

  if (brightRect && brightRect.w > 0 && brightRect.h > 0) {
    ctx.beginPath();
    ctx.rect(0, 0, canvas.width, canvas.height);
    ctx.rect(brightRect.x, brightRect.y, brightRect.w, brightRect.h);
    ctx.fill("evenodd");
  } else {
    ctx.fillRect(0, 0, canvas.width, canvas.height);
  }
  ctx.restore();

  // Draw annotations clipped inside selection.
  if (hasSel && sel) {
    ctx.save();
    ctx.beginPath();
    ctx.rect(sel.x, sel.y, sel.w, sel.h);
    ctx.clip();

    for (const anno of annotations.value) {
      drawAnnotation(ctx, anno);
    }
    if (currentAnno.value) {
      drawAnnotation(ctx, currentAnno.value);
    }

    // If in-place translation is active, paint translated text directly inside the box!
    if (
      showInPlaceOverlay.value &&
      translationRec.value &&
      translationRec.value.blocks.length > 0
    ) {
      drawInPlaceBlocks(
        ctx,
        translationRec.value.blocks,
        sel.x,
        sel.y,
        1,
        1
      );
    }
    ctx.restore();

    // Draw crisp selection border & resize handles.
    const lw = Math.max(1.5, cssScaleX.value * 1.5);
    ctx.save();
    ctx.strokeStyle = showInPlaceOverlay.value ? "#6366f1" : "#818cf8";
    ctx.lineWidth = lw;
    ctx.strokeRect(sel.x + lw / 2, sel.y + lw / 2, sel.w - lw, sel.h - lw);

    const hs = Math.max(6, cssScaleX.value * 7);
    const handles = getHandleCoords(sel);
    ctx.fillStyle = "#ffffff";
    ctx.strokeStyle = "#4f46e5";
    ctx.lineWidth = Math.max(1, cssScaleX.value * 1.4);
    for (const pt of Object.values(handles)) {
      ctx.fillRect(pt.x - hs / 2, pt.y - hs / 2, hs, hs);
      ctx.strokeRect(pt.x - hs / 2, pt.y - hs / 2, hs, hs);
    }
    ctx.restore();
  } else {
    // Draw crisp highlight frame around auto-detected window under cursor.
    if (previewWin && previewWin.w > 0 && previewWin.h > 0) {
      const lw = Math.max(2, cssScaleX.value * 2);
      ctx.save();
      ctx.strokeStyle = "#38bdf8";
      ctx.lineWidth = lw;
      ctx.strokeRect(
        previewWin.x + lw / 2,
        previewWin.y + lw / 2,
        previewWin.w - lw,
        previewWin.h - lw
      );
      ctx.restore();
    }

    if (cursorPhys.value.x >= 0 && cursorPhys.value.y >= 0) {
      // Full-screen crosshair lines before selection begins.
      ctx.save();
      ctx.strokeStyle = "rgba(56, 189, 248, 0.55)";
      ctx.lineWidth = Math.max(1, cssScaleX.value);
      ctx.setLineDash([6 * cssScaleX.value, 4 * cssScaleX.value]);
      ctx.beginPath();
      ctx.moveTo(cursorPhys.value.x, 0);
      ctx.lineTo(cursorPhys.value.x, canvas.height);
      ctx.moveTo(0, cursorPhys.value.y);
      ctx.lineTo(canvas.width, cursorPhys.value.y);
      ctx.stroke();
      ctx.restore();
    }
  }
}

function drawAnnotation(ctx: CanvasRenderingContext2D, anno: Annotation) {
  const scale = cssScaleX.value || 1;
  ctx.save();
  ctx.strokeStyle = anno.color;
  ctx.fillStyle = anno.color;
  ctx.lineWidth = anno.size * scale;
  ctx.lineCap = "round";
  ctx.lineJoin = "round";

  switch (anno.type) {
    case "rect": {
      const x = Math.min(anno.x1, anno.x2);
      const y = Math.min(anno.y1, anno.y2);
      const w = Math.abs(anno.x2 - anno.x1);
      const h = Math.abs(anno.y2 - anno.y1);
      ctx.strokeRect(x, y, w, h);
      break;
    }
    case "ellipse": {
      const cx = (anno.x1 + anno.x2) / 2;
      const cy = (anno.y1 + anno.y2) / 2;
      const rx = Math.abs(anno.x2 - anno.x1) / 2;
      const ry = Math.abs(anno.y2 - anno.y1) / 2;
      ctx.beginPath();
      ctx.ellipse(cx, cy, Math.max(1, rx), Math.max(1, ry), 0, 0, Math.PI * 2);
      ctx.stroke();
      break;
    }
    case "arrow": {
      drawArrow(ctx, anno.x1, anno.y1, anno.x2, anno.y2, anno.size * scale);
      break;
    }
    case "pen": {
      const pts = anno.points ?? [];
      if (pts.length > 1) {
        ctx.beginPath();
        ctx.moveTo(pts[0]!.x, pts[0]!.y);
        for (let i = 1; i < pts.length; i++) {
          ctx.lineTo(pts[i]!.x, pts[i]!.y);
        }
        ctx.stroke();
      }
      break;
    }
    case "highlighter": {
      const pts = anno.points ?? [];
      if (pts.length > 1) {
        ctx.globalAlpha = 0.35;
        ctx.lineWidth = Math.max(14, anno.size * 4) * scale;
        ctx.beginPath();
        ctx.moveTo(pts[0]!.x, pts[0]!.y);
        for (let i = 1; i < pts.length; i++) {
          ctx.lineTo(pts[i]!.x, pts[i]!.y);
        }
        ctx.stroke();
      }
      break;
    }
    case "mosaic": {
      drawMosaic(ctx, anno, Math.max(8, Math.round((anno.size + 6) * scale)));
      break;
    }
    case "text": {
      if (anno.text) {
        const fontSize = Math.round((14 + anno.size * 2.5) * scale);
        ctx.font = `600 ${fontSize}px "Noto Sans SC", "PingFang SC", "Segoe UI Variable Text", "Microsoft YaHei", sans-serif`;
        ctx.textBaseline = "top";
        // Soft drop shadow for readability on any background
        ctx.shadowColor = "rgba(0,0,0,0.55)";
        ctx.shadowBlur = 4 * scale;
        ctx.fillText(anno.text, anno.x1, anno.y1);
      }
      break;
    }
  }
  ctx.restore();
}

function drawArrow(
  ctx: CanvasRenderingContext2D,
  x1: number,
  y1: number,
  x2: number,
  y2: number,
  lineWidth: number
) {
  const dx = x2 - x1;
  const dy = y2 - y1;
  const dist = Math.hypot(dx, dy);
  if (dist < 2) return;
  const angle = Math.atan2(dy, dx);
  const headLen = Math.max(12, lineWidth * 4.2);

  ctx.beginPath();
  ctx.moveTo(x1, y1);
  ctx.lineTo(
    x2 - Math.cos(angle) * headLen * 0.65,
    y2 - Math.sin(angle) * headLen * 0.65
  );
  ctx.stroke();

  ctx.beginPath();
  ctx.moveTo(x2, y2);
  ctx.lineTo(
    x2 - headLen * Math.cos(angle - Math.PI / 6),
    y2 - headLen * Math.sin(angle - Math.PI / 6)
  );
  ctx.lineTo(
    x2 - headLen * Math.cos(angle + Math.PI / 6),
    y2 - headLen * Math.sin(angle + Math.PI / 6)
  );
  ctx.closePath();
  ctx.fill();
}

function drawMosaic(
  ctx: CanvasRenderingContext2D,
  anno: Annotation,
  blockSize: number
) {
  if (!offscreenSource) return;
  const octx = offscreenSource.getContext("2d", { willReadFrequently: true });
  if (!octx) return;

  const x = Math.max(0, Math.floor(Math.min(anno.x1, anno.x2)));
  const y = Math.max(0, Math.floor(Math.min(anno.y1, anno.y2)));
  const w = Math.min(offscreenSource.width - x, Math.ceil(Math.abs(anno.x2 - anno.x1)));
  const h = Math.min(offscreenSource.height - y, Math.ceil(Math.abs(anno.y2 - anno.y1)));
  if (w <= 0 || h <= 0) return;

  const imgData = octx.getImageData(x, y, w, h);
  const data = imgData.data;

  for (let by = 0; by < h; by += blockSize) {
    for (let bx = 0; bx < w; bx += blockSize) {
      const sampleX = Math.min(w - 1, bx + Math.floor(blockSize / 2));
      const sampleY = Math.min(h - 1, by + Math.floor(blockSize / 2));
      const idx = (sampleY * w + sampleX) * 4;
      ctx.fillStyle = `rgb(${data[idx]},${data[idx + 1]},${data[idx + 2]})`;
      ctx.fillRect(
        x + bx,
        y + by,
        Math.min(blockSize, w - bx),
        Math.min(blockSize, h - by)
      );
    }
  }
}

function updateMagnifier() {
  if (!showMagnifier.value || !offscreenSource || !magCanvasRef.value) return;
  const mctx = magCanvasRef.value.getContext("2d");
  const octx = offscreenSource.getContext("2d", { willReadFrequently: true });
  if (!mctx || !octx) return;

  const grid = 15; // 15x15 pixels zoomed into 135x135
  const half = Math.floor(grid / 2);
  const px = cursorPhys.value.x;
  const py = cursorPhys.value.y;

  mctx.imageSmoothingEnabled = false;
  mctx.fillStyle = "#0f172a";
  mctx.fillRect(0, 0, 135, 135);
  mctx.drawImage(
    offscreenSource,
    px - half,
    py - half,
    grid,
    grid,
    0,
    0,
    135,
    135
  );

  // Center pixel reticle
  const cell = 135 / grid;
  mctx.strokeStyle = "rgba(56, 189, 248, 0.9)";
  mctx.lineWidth = 1.5;
  mctx.strokeRect(half * cell, half * cell, cell, cell);

  // Sample exact center pixel RGB
  const sx = Math.max(0, Math.min(offscreenSource.width - 1, px));
  const sy = Math.max(0, Math.min(offscreenSource.height - 1, py));
  const pixel = octx.getImageData(sx, sy, 1, 1).data;
  const hex =
    "#" +
    [pixel[0] ?? 0, pixel[1] ?? 0, pixel[2] ?? 0]
      .map((v) => v.toString(16).padStart(2, "0"))
      .join("")
      .toUpperCase();
  cursorHex.value = hex;
}

function getHandleCoords(r: Rect): Record<Exclude<HandleName, "move">, { x: number; y: number }> {
  return {
    nw: { x: r.x, y: r.y },
    n: { x: r.x + r.w / 2, y: r.y },
    ne: { x: r.x + r.w, y: r.y },
    e: { x: r.x + r.w, y: r.y + r.h / 2 },
    se: { x: r.x + r.w, y: r.y + r.h },
    s: { x: r.x + r.w / 2, y: r.y + r.h },
    sw: { x: r.x, y: r.y + r.h },
    w: { x: r.x, y: r.y + r.h / 2 },
  };
}

function hitTestHandle(px: number, py: number, r: Rect): HandleName | null {
  const tol = Math.max(10, cssScaleX.value * 11);
  const handles = getHandleCoords(r);
  for (const [name, pt] of Object.entries(handles)) {
    if (Math.abs(px - pt.x) <= tol && Math.abs(py - pt.y) <= tol) {
      return name as HandleName;
    }
  }
  if (px >= r.x && px <= r.x + r.w && py >= r.y && py <= r.y + r.h) {
    return "move";
  }
  return null;
}

function insideSelection(px: number, py: number): boolean {
  const r = selection.value;
  return !!r && px >= r.x && px <= r.x + r.w && py >= r.y && py <= r.y + r.h;
}

function onPointerDown(e: PointerEvent) {
  if (e.button === 2) return; // handled by contextmenu
  if (textEditor.value.visible) {
    commitTextAnnotation();
    return;
  }

  const pt = cssToPhys(e.clientX, e.clientY);

  // Drawing tool inside existing selection.
  if (hasValidSelection.value && activeTool.value !== "select" && insideSelection(pt.x, pt.y)) {
    if (activeTool.value === "text") {
      textEditor.value = {
        visible: true,
        cssX: e.clientX,
        cssY: e.clientY,
        physX: pt.x,
        physY: pt.y,
        value: "",
      };
      nextTick(() => textInputRef.value?.focus());
      return;
    }

    currentAnno.value = {
      id: annoSeq++,
      type: activeTool.value,
      color: activeColor.value,
      size: activeSize.value,
      x1: pt.x,
      y1: pt.y,
      x2: pt.x,
      y2: pt.y,
      points:
        activeTool.value === "pen" || activeTool.value === "highlighter"
          ? [{ x: pt.x, y: pt.y }]
          : undefined,
    };
    (e.target as HTMLElement)?.setPointerCapture?.(e.pointerId);
    renderCanvas();
    return;
  }

  // Resize or move existing selection when in select mode.
  if (hasValidSelection.value && selection.value) {
    const hit = hitTestHandle(pt.x, pt.y, selection.value);
    if (hit) {
      activeHandle.value = hit;
      dragStart.value = pt;
      origSelection.value = { ...selection.value };
      (e.target as HTMLElement)?.setPointerCapture?.(e.pointerId);
      return;
    }
  }

  // Start a fresh selection (supports single-click to adopt hovered window OR drag for custom area).
  const candidateWin = !hasValidSelection.value
    ? (hoverWindow.value ? { ...hoverWindow.value } : detectHoverWindow(pt.x, pt.y))
    : null;
  isSelecting.value = true;
  dragMoved.value = false;
  pressedHoverWindow.value = candidateWin;
  dragStart.value = pt;
  selection.value = null;
  annotations.value = [];
  redoStack.value = [];
  translationRec.value = null;
  showInPlaceOverlay.value = false;
  showQuickCard.value = false;
  activeTool.value = "select";
  (e.target as HTMLElement)?.setPointerCapture?.(e.pointerId);
  renderCanvas();
}

function onPointerMove(e: PointerEvent | MouseEvent) {
  nativeMouseSeen = true;
  stopCursorPoll();
  cursorCss.value = { x: e.clientX, y: e.clientY };
  const pt = cssToPhys(e.clientX, e.clientY);
  cursorPhys.value = pt;

  if (currentAnno.value) {
    if (currentAnno.value.points) {
      currentAnno.value.points.push(pt);
    } else {
      currentAnno.value.x2 = pt.x;
      currentAnno.value.y2 = pt.y;
    }
    renderCanvas();
    return;
  }

  if (isSelecting.value) {
    const dist = Math.hypot(pt.x - dragStart.value.x, pt.y - dragStart.value.y);
    const dragThreshold = Math.max(6, cssScaleX.value * 5);
    if (!dragMoved.value && dist >= dragThreshold) {
      dragMoved.value = true;
      pressedHoverWindow.value = null;
    }
    if (dragMoved.value) {
      const x = Math.min(dragStart.value.x, pt.x);
      const y = Math.min(dragStart.value.y, pt.y);
      const w = Math.abs(pt.x - dragStart.value.x);
      const h = Math.abs(pt.y - dragStart.value.y);
      selection.value = { x, y, w, h };
    }
    renderCanvas();
    return;
  }

  if (activeHandle.value && origSelection.value && session.value) {
    const o = origSelection.value;
    const dx = pt.x - dragStart.value.x;
    const dy = pt.y - dragStart.value.y;
    const maxW = session.value.physWidth;
    const maxH = session.value.physHeight;
    let { x, y, w, h } = o;

    if (activeHandle.value === "move") {
      x = Math.max(0, Math.min(maxW - w, o.x + dx));
      y = Math.max(0, Math.min(maxH - h, o.y + dy));
    } else {
      let left = o.x;
      let right = o.x + o.w;
      let top = o.y;
      let bottom = o.y + o.h;
      if (activeHandle.value.includes("w")) left = Math.min(right - 10, Math.max(0, o.x + dx));
      if (activeHandle.value.includes("e")) right = Math.max(left + 10, Math.min(maxW, o.x + o.w + dx));
      if (activeHandle.value.includes("n")) top = Math.min(bottom - 10, Math.max(0, o.y + dy));
      if (activeHandle.value.includes("s")) bottom = Math.max(top + 10, Math.min(maxH, o.y + o.h + dy));
      x = left;
      y = top;
      w = right - left;
      h = bottom - top;
    }
    selection.value = { x, y, w, h };
    // Clear stale in-place blocks if selection changed size.
    if (activeHandle.value !== "move" && showInPlaceOverlay.value) {
      showInPlaceOverlay.value = false;
      translationRec.value = null;
    }
    renderCanvas();
    return;
  }

  if (!hasValidSelection.value) {
    hoverWindow.value = detectHoverWindow(pt.x, pt.y);
    renderCanvas();
    updateMagnifier();
  }
}

function onPointerUp() {
  if (currentAnno.value) {
    annotations.value.push(currentAnno.value);
    redoStack.value = [];
    currentAnno.value = null;
    renderCanvas();
    return;
  }

  if (isSelecting.value) {
    isSelecting.value = false;
    if (
      !dragMoved.value &&
      pressedHoverWindow.value &&
      pressedHoverWindow.value.w >= 8 &&
      pressedHoverWindow.value.h >= 8
    ) {
      // Single click: adopt auto-detected window rect as the active selection!
      selection.value = { ...pressedHoverWindow.value };
    }
    pressedHoverWindow.value = null;
    dragMoved.value = false;

    if (!hasValidSelection.value) {
      selection.value = null;
      hoverWindow.value = detectHoverWindow(cursorPhys.value.x, cursorPhys.value.y);
    } else if (session.value?.mode === "translate") {
      // Auto-trigger screenshot translation when launched via Alt+T!
      void runInPlaceTranslate();
    } else if (session.value?.mode === "pin") {
      // Auto-pin immediately when launched via Alt+S!
      void pinSelection();
    }
    renderCanvas();
    return;
  }

  if (activeHandle.value) {
    activeHandle.value = null;
    origSelection.value = null;
    renderCanvas();
  }
}

function onContextMenu(e: MouseEvent) {
  e.preventDefault();
  if (textEditor.value.visible) {
    textEditor.value.visible = false;
    return;
  }
  if (hasValidSelection.value) {
    selection.value = null;
    annotations.value = [];
    translationRec.value = null;
    showInPlaceOverlay.value = false;
    showQuickCard.value = false;
    activeTool.value = "select";
    hoverWindow.value = detectHoverWindow(cursorPhys.value.x, cursorPhys.value.y);
    renderCanvas();
  } else {
    void cancelOverlay();
  }
}

function commitTextAnnotation() {
  const text = textEditor.value.value.trim();
  if (text) {
    annotations.value.push({
      id: annoSeq++,
      type: "text",
      color: activeColor.value,
      size: activeSize.value,
      x1: textEditor.value.physX,
      y1: textEditor.value.physY,
      x2: textEditor.value.physX,
      y2: textEditor.value.physY,
      text,
    });
    redoStack.value = [];
  }
  textEditor.value.visible = false;
  textEditor.value.value = "";
  renderCanvas();
}

function undo() {
  const popped = annotations.value.pop();
  if (popped) {
    redoStack.value.push(popped);
    renderCanvas();
  }
}

function redo() {
  const popped = redoStack.value.pop();
  if (popped) {
    annotations.value.push(popped);
    renderCanvas();
  }
}

function exportSelectionDataURL(includeInPlace: boolean): string | null {
  const sel = selection.value;
  if (!sel || !sourceImg) return null;

  const out = document.createElement("canvas");
  out.width = Math.max(1, Math.round(sel.w));
  out.height = Math.max(1, Math.round(sel.h));
  const ctx = out.getContext("2d");
  if (!ctx) return null;

  ctx.drawImage(sourceImg, sel.x, sel.y, sel.w, sel.h, 0, 0, out.width, out.height);

  ctx.save();
  ctx.translate(-sel.x, -sel.y);
  for (const anno of annotations.value) {
    drawAnnotation(ctx, anno);
  }
  ctx.restore();

  if (
    includeInPlace &&
    showInPlaceOverlay.value &&
    translationRec.value &&
    translationRec.value.blocks.length > 0
  ) {
    drawInPlaceBlocks(ctx, translationRec.value.blocks, 0, 0, 1, 1);
  }

  return out.toDataURL("image/png");
}

async function copySelectionImage() {
  const url = exportSelectionDataURL(true);
  if (!url) return;
  try {
    await Service.copyImageToClipboard(url);
    await Service.closeOverlay();
  } catch (err) {
    showToast(t.value.overlay.toastCopyFail + String(err));
  }
}

async function saveSelectionImage() {
  const url = exportSelectionDataURL(true);
  if (!url) return;
  try {
    await Service.closeOverlay();
    await Service.saveImageDialog(url, "");
  } catch (err) {
    showToast(t.value.overlay.toastSaveFail + String(err));
  }
}

async function pinSelection() {
  const sel = selection.value;
  const s = session.value;
  if (!sel || !s) return;
  // Pass base annotated image + translation blocks so the pin window can switch freely
  // between Original, In-place Translation, and Bilingual views!
  const baseUrl = exportSelectionDataURL(false);
  if (!baseUrl) return;

  const cssR = physToCssRect(sel);
  const rec = translationRec.value;
  const blocks: TextBlock[] = rec?.blocks ?? [];

  try {
    await Service.createPin({
      imageDataUrl: baseUrl,
      width: Math.round(cssR.w),
      height: Math.round(cssR.h),
      x: Math.round(s.displayX + cssR.x),
      y: Math.round(s.displayY + cssR.y),
      blocks,
      sourceText: rec?.sourceText ?? "",
      translatedText: rec?.translatedText ?? "",
      viewMode: showInPlaceOverlay.value && blocks.length > 0 ? "inplace" : "image",
    });
    await Service.closeOverlay();
  } catch (err) {
    showToast(t.value.overlay.toastPinFail + String(err));
  }
}

async function runInPlaceTranslate() {
  const baseUrl = exportSelectionDataURL(false);
  if (!baseUrl || translating.value) return;

  translating.value = true;
  translateError.value = "";
  try {
    const rec = await translateImageSmart(baseUrl, {
      saveToHistory: true,
      focusMain: false,
    });
    if (rec) {
      translationRec.value = rec;
      // Default to keeping the crisp original image visible in the selection while
      // showing the side translation card; user can click "原位译" (or press T) to overlay.
      showInPlaceOverlay.value = false;
      showQuickCard.value = true;
      if (rec.blocks.length === 0 && !rec.translatedText) {
        showToast(t.value.overlay.toastNoText);
      }
      renderCanvas();
    }
  } catch (err) {
    translateError.value = String(err);
    showToast(t.value.overlay.toastTransFail + String(err));
  } finally {
    translating.value = false;
  }
}

async function runStudioTranslate() {
  if (translationRec.value) {
    await openInMainStudio();
    return;
  }
  const baseUrl = exportSelectionDataURL(false);
  if (!baseUrl) return;
  await Service.closeOverlay();
  await Service.showMainWindow();
  try {
    await translateImageSmart(baseUrl, {
      saveToHistory: true,
      focusMain: true,
    });
  } catch {
    // Error will be surfaced in studio
  }
}

async function copyTranslatedText() {
  const txt = translationRec.value?.translatedText;
  if (!txt) return;
  await Service.copyTextToClipboard(txt);
  showToast(t.value.overlay.toastCopiedText);
}

function toggleInPlaceView() {
  if (!translationRec.value?.blocks.length) {
    void runInPlaceTranslate();
    return;
  }
  showInPlaceOverlay.value = !showInPlaceOverlay.value;
  renderCanvas();
}

async function openInMainStudio() {
  await Service.closeOverlay();
  await Service.showMainWindow();
}

async function cancelOverlay() {
  stopCursorPoll();
  await Service.closeOverlay();
}

function onKeyDown(e: KeyboardEvent) {
  if (textEditor.value.visible) {
    if (e.key === "Escape") {
      textEditor.value.visible = false;
      e.preventDefault();
    }
    return;
  }

  if (e.key === "Escape") {
    e.preventDefault();
    void cancelOverlay();
    return;
  }

  if (e.key === "Enter" && hasValidSelection.value) {
    e.preventDefault();
    void copySelectionImage();
    return;
  }

  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "c" && hasValidSelection.value) {
    e.preventDefault();
    void copySelectionImage();
    return;
  }

  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "z") {
    e.preventDefault();
    if (e.shiftKey) redo();
    else undo();
    return;
  }

  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "y") {
    e.preventDefault();
    redo();
    return;
  }

  if (e.key.toLowerCase() === "c" && !hasValidSelection.value && showMagnifier.value) {
    e.preventDefault();
    void Service.copyTextToClipboard(cursorHex.value).then(() => Service.closeOverlay());
    return;
  }

  if (e.key.toLowerCase() === "t" && hasValidSelection.value) {
    e.preventDefault();
    if (translationRec.value) {
      toggleInPlaceView();
    } else {
      void runInPlaceTranslate();
    }
    return;
  }

  if ((e.key.toLowerCase() === "p" || e.key === "F3") && hasValidSelection.value) {
    e.preventDefault();
    void pinSelection();
  }
}

let offCapture: (() => void) | null = null;

onMounted(async () => {
  window.addEventListener("keydown", onKeyDown);
  window.addEventListener("pointermove", onPointerMove);
  window.addEventListener("mousemove", onPointerMove);
  offCapture = events.snapOverlayCapture.on((s) => {
    void loadSession(s);
  });

  const existing = await Service.getCurrentCapture();
  if (existing) {
    await loadSession(existing);
  }
});

onUnmounted(() => {
  stopCursorPoll();
  window.removeEventListener("keydown", onKeyDown);
  window.removeEventListener("pointermove", onPointerMove);
  window.removeEventListener("mousemove", onPointerMove);
  offCapture?.();
});
</script>

<template>
  <div
    class="overlay-root"
    @contextmenu="onContextMenu"
  >
    <canvas
      ref="canvasRef"
      class="overlay-canvas"
      :class="{
        'cursor-crosshair': !hasValidSelection || activeTool !== 'select',
        'cursor-move': hasValidSelection && activeTool === 'select',
      }"
      @pointerdown="onPointerDown"
      @pointerup="onPointerUp"
    />

    <!-- Top helper pill before selection -->
    <div v-if="!hasValidSelection" class="hint-banner">
      <span>{{ t.overlay.dragHint }}</span>
      <span class="sep">·</span>
      <span><kbd>C</kbd> {{ t.overlay.pickColor }} ({{ cursorHex }})</span>
      <span class="sep">·</span>
      <span><kbd>Esc</kbd> {{ t.overlay.exitHint }}</span>
      <span v-if="session?.mode === 'translate'" class="mode-badge">{{ t.overlay.modeTranslate }}</span>
      <span v-else-if="session?.mode === 'pin'" class="mode-badge pin">{{ t.overlay.modePin }}</span>
    </div>

    <!-- Pixel Magnifier -->
    <div v-if="showMagnifier" class="magnifier" :style="magnifierStyle">
      <canvas ref="magCanvasRef" width="135" height="135" class="mag-canvas" />
      <div class="mag-info">
        <div class="mag-row">
          <span class="swatch" :style="{ backgroundColor: cursorHex }"></span>
          <span class="mono">{{ cursorHex }}</span>
        </div>
        <div class="mag-pos mono">{{ cursorPhys.x }}, {{ cursorPhys.y }}</div>
      </div>
    </div>

    <!-- Auto-detected window size badge while hovering -->
    <div
      v-if="!hasValidSelection && hoverWindow && hoverWindowCss"
      class="size-badge"
      :style="{
        left: `${Math.max(8, Math.round(hoverWindowCss.x))}px`,
        top: `${Math.max(8, Math.round(hoverWindowCss.y > 34 ? hoverWindowCss.y - 28 : hoverWindowCss.y + 8))}px`,
      }"
    >
      {{ Math.round(hoverWindow.w) }} × {{ Math.round(hoverWindow.h) }}
      <span class="badge-tag"> · {{ t.overlay.clickToSelect }}</span>
    </div>

    <!-- Selection size badge -->
    <div
      v-if="hasValidSelection && selection && selectionCss"
      class="size-badge"
      :style="{
        left: `${Math.max(8, Math.round(selectionCss.x))}px`,
        top: `${Math.max(8, Math.round(selectionCss.y - 28))}px`,
      }"
    >
      {{ Math.round(selection.w) }} × {{ Math.round(selection.h) }}
      <span v-if="translating" class="badge-spinner"> · {{ t.overlay.recognizing }}</span>
      <span v-else-if="showInPlaceOverlay" class="badge-tag"> · {{ t.overlay.inPlaceTag }}</span>
    </div>

    <!-- Inline Text Input for Text Annotation -->
    <input
      v-if="textEditor.visible"
      ref="textInputRef"
      v-model="textEditor.value"
      class="inline-text-input"
      :placeholder="t.overlay.textPlaceholder"
      :style="{
        left: `${textEditor.cssX}px`,
        top: `${textEditor.cssY}px`,
        color: activeColor,
      }"
      @keydown.enter.prevent="commitTextAnnotation"
      @blur="commitTextAnnotation"
    />

    <!-- Main Floating Toolbar -->
    <div
      v-if="hasValidSelection && !isSelecting"
      class="toolbar"
      :style="toolbarStyle"
      @pointerdown.stop
    >
      <div class="tool-group">
        <button
          class="tool-btn"
          :class="{ active: activeTool === 'rect' }"
          :title="t.overlay.toolRect"
          @click="activeTool = activeTool === 'rect' ? 'select' : 'rect'"
        ><AppIcon name="square" :size="15" /></button>
        <button
          class="tool-btn"
          :class="{ active: activeTool === 'ellipse' }"
          :title="t.overlay.toolEllipse"
          @click="activeTool = activeTool === 'ellipse' ? 'select' : 'ellipse'"
        ><AppIcon name="circle" :size="15" /></button>
        <button
          class="tool-btn"
          :class="{ active: activeTool === 'arrow' }"
          :title="t.overlay.toolArrow"
          @click="activeTool = activeTool === 'arrow' ? 'select' : 'arrow'"
        ><AppIcon name="arrow-up-right" :size="16" /></button>
        <button
          class="tool-btn"
          :class="{ active: activeTool === 'pen' }"
          :title="t.overlay.toolPen"
          @click="activeTool = activeTool === 'pen' ? 'select' : 'pen'"
        ><AppIcon name="pen" :size="15" /></button>
        <button
          class="tool-btn"
          :class="{ active: activeTool === 'highlighter' }"
          :title="t.overlay.toolHighlighter"
          @click="activeTool = activeTool === 'highlighter' ? 'select' : 'highlighter'"
        ><AppIcon name="highlighter" :size="15" /></button>
        <button
          class="tool-btn"
          :class="{ active: activeTool === 'mosaic' }"
          :title="t.overlay.toolMosaic"
          @click="activeTool = activeTool === 'mosaic' ? 'select' : 'mosaic'"
        ><AppIcon name="grid" :size="15" /></button>
        <button
          class="tool-btn"
          :class="{ active: activeTool === 'text' }"
          :title="t.overlay.toolText"
          @click="activeTool = activeTool === 'text' ? 'select' : 'text'"
        ><AppIcon name="type" :size="15" /></button>
        <button
          class="tool-btn"
          :disabled="annotations.length === 0"
          :title="t.overlay.toolUndo"
          @click="undo"
        ><AppIcon name="undo" :size="15" /></button>
      </div>

      <div class="divider" />

      <div class="tool-group">
        <button
          class="action-btn accent"
          :class="{ active: showInPlaceOverlay }"
          :disabled="translating"
          :title="`${t.overlay.btnInPlace} (T)`"
          @click="translationRec ? toggleInPlaceView() : runInPlaceTranslate()"
        >
          <AppIcon :name="showInPlaceOverlay ? 'eye' : 'languages'" :size="14" />
          <span>{{ translating ? t.overlay.btnTranslating : showInPlaceOverlay ? t.overlay.btnShowOrig : t.overlay.btnInPlace }}</span>
        </button>
        <button
          class="action-btn"
          :disabled="translating"
          :title="t.overlay.btnStudioTip"
          @click="runStudioTranslate"
        >
          <AppIcon name="monitor" :size="14" />
          <span>{{ t.overlay.btnStudio }}</span>
        </button>
        <button
          class="action-btn"
          :title="t.overlay.btnPin"
          @click="pinSelection"
        >
          <AppIcon name="pin" :size="14" />
          <span>{{ t.overlay.btnPin }}</span>
        </button>
        <button
          class="tool-btn"
          :title="t.overlay.btnSave"
          @click="saveSelectionImage"
        ><AppIcon name="download" :size="15" /></button>
        <button
          class="action-btn primary"
          :title="`${t.overlay.btnCopy} (Enter / Ctrl+C)`"
          @click="copySelectionImage"
        >
          <AppIcon name="check" :size="14" />
          <span>{{ t.overlay.btnCopy }}</span>
        </button>
        <button
          class="tool-btn danger"
          :title="t.overlay.btnCancel"
          @click="cancelOverlay"
        ><AppIcon name="x" :size="15" /></button>
      </div>
    </div>

    <!-- Secondary Annotation Style Bar -->
    <div
      v-if="showStyleBar"
      class="style-bar"
      :style="subbarStyle"
      @pointerdown.stop
    >
      <div class="size-pills">
        <button
          v-for="sz in SIZES"
          :key="sz.value"
          class="size-pill"
          :class="{ active: activeSize === sz.value }"
          @click="activeSize = sz.value"
        >
          {{ sz.label }}
        </button>
      </div>
      <div class="divider" />
      <div class="color-dots">
        <button
          v-for="c in COLORS"
          :key="c"
          class="color-dot"
          :class="{ active: activeColor === c }"
          :style="{ backgroundColor: c }"
          @click="activeColor = c"
        />
      </div>
    </div>

    <!-- Quick Translation Result Floating Card -->
    <div
      v-if="showQuickCard && translationRec"
      class="quick-card"
      :style="quickCardStyle"
      @pointerdown.stop
    >
      <div class="quick-header">
        <span class="quick-title">
          {{ t.overlay.quickTitle }} · {{ translationRec.provider }}
        </span>
        <div class="quick-actions">
          <button class="mini-btn" @click="copyTranslatedText">{{ t.overlay.quickCopy }}</button>
          <button class="mini-btn" @click="openInMainStudio">{{ t.overlay.quickStudio }}</button>
          <button class="mini-btn" @click="showQuickCard = false">✕</button>
        </div>
      </div>
      <div class="quick-body">
        <p v-if="translationRec.translatedText" class="quick-translated">
          {{ translationRec.translatedText }}
        </p>
        <p v-else class="quick-empty">{{ t.overlay.quickEmpty }}</p>
        <details v-if="translationRec.sourceText" class="quick-source">
          <summary>{{ t.overlay.quickShowSource }}</summary>
          <p>{{ translationRec.sourceText }}</p>
        </details>
      </div>
    </div>

    <!-- Toast -->
    <div v-if="toastText" class="overlay-toast">{{ toastText }}</div>
  </div>
</template>

<style scoped>
.overlay-root {
  position: fixed;
  inset: 0;
  overflow: hidden;
  user-select: none;
  background: #000;
}

.overlay-canvas {
  display: block;
  width: 100vw;
  height: 100vh;
}

.cursor-crosshair {
  cursor: crosshair;
}

.cursor-move {
  cursor: default;
}

.hint-banner {
  position: fixed;
  top: 18px;
  left: 50%;
  transform: translateX(-50%);
  background: rgba(15, 23, 42, 0.88);
  backdrop-filter: blur(12px);
  color: #e2e8f0;
  border: 1px solid rgba(148, 163, 184, 0.25);
  border-radius: 999px;
  padding: 7px 18px;
  font-size: 13px;
  display: flex;
  align-items: center;
  gap: 8px;
  pointer-events: none;
  box-shadow: 0 10px 30px rgba(0, 0, 0, 0.4);
}

.hint-banner kbd {
  background: rgba(255, 255, 255, 0.14);
  border-radius: 4px;
  padding: 1px 6px;
  font-family: ui-monospace, Consolas, monospace;
  font-size: 12px;
}

.hint-banner .sep {
  color: #64748b;
}

.mode-badge {
  background: linear-gradient(180deg, #5658e8 0%, #4643d3 100%);
  color: #fff;
  padding: 2px 10px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
}

.mode-badge.pin {
  background: linear-gradient(135deg, #059669, #0d9488);
}

.magnifier {
  position: fixed;
  width: 147px;
  background: rgba(15, 23, 42, 0.94);
  border: 1px solid rgba(148, 163, 184, 0.35);
  border-radius: 10px;
  padding: 5px;
  pointer-events: none;
  box-shadow: 0 12px 28px rgba(0, 0, 0, 0.55);
}

.mag-canvas {
  display: block;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.15);
}

.mag-info {
  margin-top: 5px;
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 11px;
  color: #e2e8f0;
}

.mag-row {
  display: flex;
  align-items: center;
  gap: 5px;
}

.swatch {
  width: 10px;
  height: 10px;
  border-radius: 2px;
  border: 1px solid rgba(255, 255, 255, 0.4);
}

.mono {
  font-family: ui-monospace, Consolas, monospace;
}

.size-badge {
  position: fixed;
  background: rgba(15, 23, 42, 0.88);
  color: #f8fafc;
  font-size: 12px;
  font-family: ui-monospace, Consolas, monospace;
  padding: 3px 9px;
  border-radius: 6px;
  border: 1px solid rgba(148, 163, 184, 0.3);
  pointer-events: none;
}

.badge-spinner {
  color: #38bdf8;
  font-family: "Microsoft YaHei UI", sans-serif;
}

.badge-tag {
  color: #34d399;
  font-family: "Microsoft YaHei UI", sans-serif;
}

.inline-text-input {
  position: fixed;
  background: rgba(15, 23, 42, 0.78);
  border: 1px dashed #38bdf8;
  border-radius: 4px;
  padding: 3px 8px;
  font-size: 16px;
  font-weight: 600;
  outline: none;
  min-width: 140px;
  z-index: 30;
}

.toolbar,
.style-bar {
  position: fixed;
  display: flex;
  align-items: center;
  gap: 6px;
  background: rgba(16, 23, 41, 0.92);
  backdrop-filter: blur(18px);
  border: 1px solid rgba(255, 255, 255, 0.12);
  border-radius: 12px;
  padding: 5px 9px;
  box-shadow: 0 14px 36px rgba(0, 0, 0, 0.45), inset 0 1px 0 rgba(255, 255, 255, 0.08);
  z-index: 20;
}

.tool-group {
  display: flex;
  align-items: center;
  gap: 4px;
}

.divider {
  width: 1px;
  height: 22px;
  background: rgba(148, 163, 184, 0.25);
  margin: 0 2px;
}

.tool-btn {
  width: 30px;
  height: 30px;
  border-radius: 7px;
  border: none;
  background: transparent;
  color: #e2e8f0;
  font-size: 15px;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: background 0.12s, color 0.12s;
}

.tool-btn:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.12);
}

.tool-btn.active {
  background: #fafafa;
  color: #18181b;
}

.tool-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.tool-btn.danger:hover {
  background: rgba(239, 68, 68, 0.25);
  color: #fca5a5;
}

.action-btn {
  height: 30px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(39, 39, 42, 0.9);
  color: #f4f4f5;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  transition: all 0.12s;
}

.action-btn:hover:not(:disabled) {
  background: rgba(63, 63, 70, 0.95);
  border-color: rgba(255, 255, 255, 0.25);
}

.action-btn.accent {
  background: linear-gradient(180deg, #fafafa 0%, #e4e4e7 100%);
  border-color: rgba(255, 255, 255, 0.6);
  color: #18181b;
  font-weight: 600;
}

.action-btn.accent.active {
  background: linear-gradient(180deg, #14b8a6 0%, #0f766e 100%);
  color: #ffffff;
}

.action-btn.primary {
  background: linear-gradient(180deg, #16a34a 0%, #15803d 100%);
  border-color: rgba(134, 239, 172, 0.3);
  color: #fff;
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.2);
}

.action-btn.primary:hover {
  background: #15803d;
}

.size-pills {
  display: flex;
  gap: 4px;
}

.size-pill {
  padding: 3px 8px;
  border-radius: 5px;
  border: none;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  cursor: pointer;
}

.size-pill.active {
  background: rgba(59, 130, 246, 0.32);
  color: #fff;
}

.color-dots {
  display: flex;
  align-items: center;
  gap: 6px;
}

.color-dot {
  width: 18px;
  height: 18px;
  border-radius: 999px;
  border: 2px solid rgba(255, 255, 255, 0.25);
  cursor: pointer;
  transition: transform 0.1s;
}

.color-dot.active {
  transform: scale(1.2);
  border-color: #38bdf8;
  box-shadow: 0 0 0 2px rgba(56, 189, 248, 0.35);
}

.quick-card {
  position: fixed;
  width: 360px;
  max-height: 300px;
  display: flex;
  flex-direction: column;
  background: rgba(15, 23, 42, 0.95);
  backdrop-filter: blur(14px);
  border: 1px solid rgba(56, 189, 248, 0.35);
  border-radius: 12px;
  color: #f1f5f9;
  box-shadow: 0 18px 40px rgba(0, 0, 0, 0.55);
  z-index: 25;
  overflow: hidden;
}

.quick-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 9px 12px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.2);
  background: rgba(30, 41, 59, 0.65);
}

.quick-title {
  font-size: 12.5px;
  font-weight: 600;
  color: #38bdf8;
}

.quick-actions {
  display: flex;
  gap: 5px;
}

.mini-btn {
  padding: 3px 8px;
  border-radius: 6px;
  border: 1px solid rgba(148, 163, 184, 0.25);
  background: rgba(15, 23, 42, 0.7);
  color: #e2e8f0;
  font-size: 11.5px;
  cursor: pointer;
}

.mini-btn:hover {
  background: rgba(51, 65, 85, 0.9);
}

.quick-body {
  padding: 12px;
  overflow-y: auto;
  user-select: text;
}

.quick-translated {
  margin: 0;
  font-size: 14px;
  line-height: 1.65;
  white-space: pre-wrap;
  word-break: break-word;
}

.quick-empty {
  margin: 0;
  color: #94a3b8;
  font-size: 13px;
}

.quick-source {
  margin-top: 10px;
  border-top: 1px solid rgba(148, 163, 184, 0.16);
  padding-top: 8px;
  font-size: 12px;
  color: #94a3b8;
}

.quick-source summary {
  cursor: pointer;
  color: #cbd5e1;
}

.quick-source p {
  margin: 6px 0 0;
  white-space: pre-wrap;
}

.overlay-toast {
  position: fixed;
  bottom: 28px;
  left: 50%;
  transform: translateX(-50%);
  background: rgba(15, 23, 42, 0.94);
  color: #f8fafc;
  border: 1px solid rgba(56, 189, 248, 0.4);
  padding: 8px 18px;
  border-radius: 999px;
  font-size: 13px;
  z-index: 40;
}
</style>
