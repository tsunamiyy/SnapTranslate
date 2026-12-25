<script setup lang="ts">
import gsap from "gsap";
import { Flip } from "gsap/Flip";
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import AppIcon, { type IconName } from "../components/AppIcon.vue";
import OnboardingTour, { type TourStep } from "../components/OnboardingTour.vue";
import SegmentedSwitch, { type SegmentOption } from "../components/SegmentedSwitch.vue";
import ThemeSkyTransition from "../components/ThemeSkyTransition.vue";
import ToggleSwitch from "../components/ToggleSwitch.vue";
import { useI18n } from "../i18n";
import {
  events,
  Service,
  type Config,
  type HotkeyStatus,
  type PPOCRv6Status,
  type RapidInstallProgress,
  type RapidStatus,
  type TranslationRecord,
} from "../mygo";
import { renderInPlaceDataURL } from "../utils/inplaceRenderer";
import {
  langLabel,
  optionLabel,
  SOURCE_LANGS,
  TARGET_LANGS,
} from "../utils/languages";
import { translateImageSmart } from "../utils/ocrPipeline";

gsap.registerPlugin(Flip);

type NavKey = "translate" | "history" | "settings";

const { locale, t, fmt, setLocale, toggleLocale } = useI18n();

const activeNav = ref<NavKey>("translate");
const darkMode = ref(localStorage.getItem("snap_theme") === "dark");
const skyTransitionRef = ref<InstanceType<typeof ThemeSkyTransition> | null>(null);

// GSAP refs for the elastic sliding tab indicator & page transition
const navMenuRef = ref<HTMLElement | null>(null);
const navIndicatorRef = ref<HTMLElement | null>(null);
const viewContainerRef = ref<HTMLElement | null>(null);
const navBtnRefs: Partial<Record<NavKey, HTMLElement>> = {};
const navIconRefs: Partial<Record<NavKey, HTMLElement>> = {};

function setNavBtnRef(key: NavKey, el: unknown) {
  if (el instanceof HTMLElement) navBtnRefs[key] = el;
}

function setNavIconRef(key: NavKey, el: unknown) {
  if (el instanceof HTMLElement) navIconRefs[key] = el;
}

const navItems = computed<Array<{ key: NavKey; icon: IconName; label: string }>>(() => [
  { key: "translate", icon: "languages", label: t.value.nav.translate },
  { key: "history", icon: "history", label: t.value.nav.history },
  { key: "settings", icon: "settings", label: t.value.nav.settings },
]);

function animateNavIndicator(targetKey: NavKey, immediate = false) {
  const btn = navBtnRefs[targetKey];
  const indicator = navIndicatorRef.value;
  if (!btn || !indicator) return;

  const targetY = btn.offsetTop;
  const targetH = btn.offsetHeight;

  if (immediate) {
    gsap.set(indicator, {
      y: targetY,
      height: targetH,
      opacity: 1,
      scaleX: 1,
      scaleY: 1,
    });
    return;
  }

  // Liquid elastic morphing pill animation via GSAP
  gsap.killTweensOf(indicator);
  const tl = gsap.timeline();
  tl.to(
    indicator,
    {
      y: targetY,
      height: targetH,
      duration: 0.44,
      ease: "elastic.out(1, 0.62)",
    },
    0
  )
    .to(
      indicator,
      {
        scaleY: 1.22,
        scaleX: 0.88,
        duration: 0.12,
        ease: "power2.out",
      },
      0
    )
    .to(
      indicator,
      {
        scaleY: 1,
        scaleX: 1,
        duration: 0.34,
        ease: "elastic.out(1.1, 0.5)",
      },
      0.11
    );

  // Crisp icon micro-bounce + slight twist
  const iconEl = navIconRefs[targetKey];
  if (iconEl) {
    gsap.killTweensOf(iconEl);
    gsap.fromTo(
      iconEl,
      { scale: 0.76, rotation: -12 },
      { scale: 1, rotation: 0, duration: 0.45, ease: "back.out(2.4)" }
    );
  }
}

const NAV_ORDER: NavKey[] = ["translate", "history", "settings"];
let navTransitioning = false;

function animatePageEnter(dir: number) {
  const container = viewContainerRef.value;
  if (!container) return;
  gsap.killTweensOf(container);
  gsap.fromTo(
    container,
    { opacity: 0, y: 20 * dir, scale: 0.992 },
    {
      opacity: 1,
      y: 0,
      scale: 1,
      duration: 0.34,
      ease: "power3.out",
      clearProps: "transform,opacity",
    }
  );

  const cards = container.querySelectorAll(
    ".workspace-header, .subpage-header, .s-card, .history-card, .translator-card, .image-card, .shortcut-strip"
  );
  if (cards.length > 0) {
    gsap.killTweensOf(cards);
    gsap.fromTo(
      cards,
      { opacity: 0, y: 14 * dir },
      {
        opacity: 1,
        y: 0,
        duration: 0.36,
        stagger: 0.045,
        ease: "power3.out",
        clearProps: "transform,opacity",
      }
    );
  }
}

function switchNav(key: NavKey) {
  if (activeNav.value === key) {
    animateNavIndicator(key, false);
    return;
  }
  const prevIdx = NAV_ORDER.indexOf(activeNav.value);
  const nextIdx = NAV_ORDER.indexOf(key);
  const dir = nextIdx >= prevIdx ? 1 : -1;

  animateNavIndicator(key, false);

  const container = viewContainerRef.value;
  if (!container || navTransitioning) {
    activeNav.value = key;
    nextTick(() => animatePageEnter(dir));
    return;
  }

  navTransitioning = true;
  gsap.killTweensOf(container);
  gsap.to(container, {
    opacity: 0,
    y: -12 * dir,
    scale: 0.994,
    duration: 0.13,
    ease: "power2.in",
    onComplete: () => {
      activeNav.value = key;
      navTransitioning = false;
      nextTick(() => animatePageEnter(dir));
    },
  });
}

const imageMode = ref<"inplace" | "original" | "split">("original");
const imageCollapsed = ref(false);
const textCollapsed = ref(false);
const imageZoom = ref(1);
let targetZoom = 1;
const panX = ref(0);
const panY = ref(0);
const isPanning = ref(false);
const panStart = { x: 0, y: 0, origX: 0, origY: 0 };

const translatorCardRef = ref<HTMLElement | null>(null);
const translatorBodyRef = ref<HTMLElement | null>(null);
const imageCardRef = ref<HTMLElement | null>(null);

function applyZoom(next: number, immediate = false) {
  const clamped = Math.round(Math.max(0.5, Math.min(4, next)) * 100) / 100;
  targetZoom = clamped;
  if (immediate) {
    gsap.killTweensOf(imageZoom);
    gsap.killTweensOf(panX);
    gsap.killTweensOf(panY);
    imageZoom.value = clamped;
    if (clamped <= 1) {
      panX.value = 0;
      panY.value = 0;
    }
    return;
  }

  gsap.to(imageZoom, {
    value: clamped,
    duration: 0.12,
    ease: "power2.out",
    overwrite: true,
  });
  if (clamped <= 1) {
    gsap.to(panX, { value: 0, duration: 0.12, ease: "power2.out", overwrite: true });
    gsap.to(panY, { value: 0, duration: 0.12, ease: "power2.out", overwrite: true });
  }
}

function zoomIn() {
  applyZoom(targetZoom + 0.25);
}

function zoomOut() {
  applyZoom(targetZoom - 0.25);
}

function resetZoom() {
  applyZoom(1, true);
}

function onImageStageWheel(e: WheelEvent) {
  if (!hasImage.value) return;
  e.preventDefault();
  const step = e.deltaY < 0 ? 0.16 : -0.16;
  applyZoom(targetZoom + step);
}

function onViewportPointerDown(e: PointerEvent) {
  if (e.button !== 0 || targetZoom <= 1) return;
  isPanning.value = true;
  gsap.killTweensOf(panX);
  gsap.killTweensOf(panY);
  panStart.x = e.clientX;
  panStart.y = e.clientY;
  panStart.origX = panX.value;
  panStart.origY = panY.value;
  (e.currentTarget as HTMLElement)?.setPointerCapture?.(e.pointerId);
}

function onViewportPointerMove(e: PointerEvent) {
  if (!isPanning.value) return;
  panX.value = panStart.origX + (e.clientX - panStart.x);
  panY.value = panStart.origY + (e.clientY - panStart.y);
}

function onViewportPointerUp() {
  isPanning.value = false;
}

const previewImgTransform = computed(() => {
  const x = Math.round(panX.value * 10) / 10;
  const y = Math.round(panY.value * 10) / 10;
  const s = Math.round(imageZoom.value * 1000) / 1000;
  return `translate(${x}px, ${y}px) scale(${s})`;
});

async function setTextCollapsed(collapsed: boolean) {
  if (textCollapsed.value === collapsed) return;

  // Capture exact geometry of image card, preview images, and translator card for GPU Flip
  const flipTargets: Element[] = [];
  if (imageCardRef.value) {
    flipTargets.push(imageCardRef.value);
    imageCardRef.value
      .querySelectorAll(".image-stage, .viewport-box, .split-view")
      .forEach((el) => flipTargets.push(el));
  }
  if (translatorCardRef.value) {
    flipTargets.push(translatorCardRef.value);
  }

  const state = flipTargets.length > 0 ? Flip.getState(flipTargets) : null;
  textCollapsed.value = collapsed;
  await nextTick();

  if (state) {
    Flip.from(state, {
      duration: 0.42,
      ease: "power3.inOut",
      nested: true,
      prune: true,
      scale: false,
      clearProps: "transform",
    });
  }

  // Smoothly fade the newly visible panel in without fighting layout reflow
  const revealEl = collapsed
    ? translatorCardRef.value?.querySelector(".folded-text-bar")
    : translatorBodyRef.value;
  if (revealEl) {
    gsap.fromTo(
      revealEl,
      { opacity: 0, y: collapsed ? 6 : 10 },
      { opacity: 1, y: 0, duration: 0.28, delay: 0.08, ease: "power2.out", clearProps: "transform,opacity" }
    );
  }
}

function setImageMode(mode: "inplace" | "original" | "split") {
  if (imageMode.value === mode) return;
  const stage = imageCardRef.value?.querySelector(".image-stage");
  imageMode.value = mode;

  if (mode === "split") {
    imageCollapsed.value = false;
    void setTextCollapsed(true);
  } else if (stage) {
    nextTick(() => {
      gsap.fromTo(
        stage,
        { opacity: 0.55, scale: 0.985 },
        { opacity: 1, scale: 1, duration: 0.24, ease: "power2.out", clearProps: "transform,opacity" }
      );
    });
  }
}

const history = ref<TranslationRecord[]>([]);
const historyQuery = ref("");
const currentRecord = ref<TranslationRecord | null>(null);
const inPlaceDataUrl = ref("");
const sourceInput = ref("");
const translatedOutput = ref("");
const detectedLang = ref("");
const activeProvider = ref("Bing 免费翻译");
const activeOcrLabel = ref("");

const busy = ref(false);
const busyLabel = ref("");
const translating = ref(false);

type EngineKey = "bing" | "youdao" | "google" | "mymemory" | "llm";

const sourceLang = ref("auto");
const targetLang = ref("smart");
const engineChoice = ref<EngineKey>("bing");

function normalizeEngine(v: string | undefined): EngineKey {
  if (v === "youdao" || v === "google" || v === "mymemory" || v === "llm") return v;
  return "bing";
}

const topEngineOptions = computed<SegmentOption[]>(() => [
  { value: "bing", label: t.value.topbar.engineBing },
  { value: "youdao", label: t.value.topbar.engineYoudao },
  { value: "google", label: t.value.topbar.engineGoogle },
  { value: "llm", label: t.value.topbar.engineLLM },
]);

const imageModeOptions = computed<SegmentOption[]>(() => [
  { value: "original", label: t.value.studio.originalView },
  { value: "inplace", label: t.value.studio.inPlaceView, disabled: !hasInPlace.value },
  { value: "split", label: t.value.studio.splitView, disabled: !hasInPlace.value },
]);

const uiLangOptions: SegmentOption[] = [
  { value: "zh-CN", label: "简体中文" },
  { value: "en-US", label: "English" },
];

function onEngineSwitch(val: string) {
  const next = normalizeEngine(val);
  engineChoice.value = next;
  if (sourceInput.value.trim()) {
    void runTranslate(next);
  }
}

const cfg = ref<Config>({
  shortcutCapture: "Alt+A",
  shortcutTranslate: "Alt+T",
  shortcutCapturePin: "Alt+S",
  shortcutPin: "Alt+P",
  sourceLang: "auto",
  targetLang: "smart",
  ocrEngine: "ppocrv6",
  ppocrv6Dir: "",
  rapidOcrDir: "",
  rapidOcrModel: "ch-v4",
  visionBaseUrl: "https://open.bigmodel.cn/api/paas/v4",
  visionApiKey: "",
  visionModel: "glm-4v-flash",
  visionDirectTranslate: false,
  engine: "bing",
  llmBaseUrl: "https://api.openai.com/v1",
  llmApiKey: "",
  llmModel: "gpt-4o-mini",
  llmSystemPrompt: "",
  mergeParagraphs: true,
  saveDir: "",
  autoCopyResult: false,
  autoStart: false,
  onboardingCompleted: false,
});
const configPath = ref("");
const hotkeyStatus = ref<HotkeyStatus>({
  capture: "",
  translate: "",
  capturePin: "",
  pin: "",
  warnings: "",
});
const savingConfig = ref(false);
const testingLLM = ref(false);
const testLLMOutput = ref("");
const testingVision = ref(false);
const testVisionOutput = ref("");
const ppv6Status = ref<PPOCRv6Status | null>(null);
const testingPPv6 = ref(false);
const testPPv6Output = ref("");
const rapidStatus = ref<RapidStatus | null>(null);

async function refreshPPv6Status() {
  try {
    ppv6Status.value = await Service.getPPOCRv6Status(cfg.value.ppocrv6Dir);
  } catch {
    ppv6Status.value = null;
  }
}

async function pickPPv6Dir() {
  try {
    const st = await Service.pickPPOCRv6Dir();
    ppv6Status.value = st;
    if (st.installed) {
      cfg.value.ppocrv6Dir = st.dir;
      cfg.value.ocrEngine = "ppocrv6";
      notify("success", t.value.toast.ppv6PickOk);
    }
  } catch (err) {
    notify("error", String(err));
  }
}

async function testPPv6() {
  if (testingPPv6.value) return;
  testingPPv6.value = true;
  testPPv6Output.value = "";
  try {
    const res = await Service.testPPOCRv6(cfg.value.ppocrv6Dir);
    testPPv6Output.value = res;
    notify("success", t.value.toast.ppv6TestOk);
  } catch (err) {
    testPPv6Output.value = t.value.settings.testFail + String(err);
    notify("error", String(err));
  } finally {
    testingPPv6.value = false;
  }
}
const installingRapid = ref(false);
const rapidProgress = ref<RapidInstallProgress | null>(null);
const testingRapid = ref(false);
const testRapidOutput = ref("");

const rapidModelOptions = [
  { value: "ch-v4", label: "简体中文 / 中英混合 (PP-OCRv4 推荐)" },
  { value: "en", label: "English (PP-OCR)" },
  { value: "cht", label: "繁體中文 (PP-OCR)" },
  { value: "ja", label: "日本語 (PP-OCR)" },
  { value: "ko", label: "한국어 (PP-OCR)" },
  { value: "ru", label: "Русский (PP-OCR)" },
  { value: "ch-v3", label: "简体中文 (PP-OCRv3)" },
];

async function refreshRapidStatus() {
  try {
    rapidStatus.value = await Service.getRapidOCRStatus(
      cfg.value.rapidOcrDir,
      cfg.value.rapidOcrModel
    );
  } catch {
    rapidStatus.value = null;
  }
}

async function installRapidOCR() {
  if (installingRapid.value) return;
  installingRapid.value = true;
  testRapidOutput.value = "";
  rapidProgress.value = {
    stage: "downloading",
    percent: 0,
    downloaded: 0,
    total: 0,
    message: t.value.settings.rapidInstallingBtn,
  };
  try {
    const st = await Service.installRapidOCR();
    rapidStatus.value = st;
    if (st.installed) {
      cfg.value.rapidOcrDir = st.dir;
      cfg.value.rapidOcrModel = st.activeModel;
      cfg.value.ocrEngine = "rapidocr";
      notify("success", t.value.toast.rapidInstallOk);
    }
  } catch (err) {
    notify("error", String(err));
  } finally {
    installingRapid.value = false;
  }
}

async function pickRapidOCRDir() {
  try {
    const st = await Service.pickRapidOCRDir();
    rapidStatus.value = st;
    if (st.installed) {
      cfg.value.rapidOcrDir = st.dir;
      cfg.value.rapidOcrModel = st.activeModel;
      notify("success", t.value.toast.rapidPickOk);
    }
  } catch (err) {
    notify("error", String(err));
  }
}

async function testRapidOCR() {
  if (testingRapid.value) return;
  testingRapid.value = true;
  testRapidOutput.value = "";
  try {
    const res = await Service.testRapidOCR(cfg.value.rapidOcrDir, cfg.value.rapidOcrModel);
    testRapidOutput.value = res;
    notify("success", t.value.toast.rapidTestOk);
  } catch (err) {
    testRapidOutput.value = t.value.settings.testFail + String(err);
    notify("error", String(err));
  } finally {
    testingRapid.value = false;
  }
}

// Smooth GSAP accordion hooks for on-demand AI config drawers
function onDrawerEnter(el: Element, done: () => void) {
  gsap.fromTo(
    el,
    { height: 0, opacity: 0, y: -6, overflow: "hidden" },
    {
      height: "auto",
      opacity: 1,
      y: 0,
      duration: 0.34,
      ease: "power3.out",
      clearProps: "height,overflow,transform",
      onComplete: done,
    }
  );
}

function onDrawerLeave(el: Element, done: () => void) {
  const h = (el as HTMLElement).offsetHeight;
  gsap.fromTo(
    el,
    { height: h, opacity: 1, overflow: "hidden" },
    {
      height: 0,
      opacity: 0,
      y: -4,
      duration: 0.24,
      ease: "power2.inOut",
      onComplete: done,
    }
  );
}

function applyVisionPreset(preset: "zhipu" | "siliconflow" | "openai" | "ollama") {
  cfg.value.ocrEngine = "vision";
  if (preset === "zhipu") {
    cfg.value.visionBaseUrl = "https://open.bigmodel.cn/api/paas/v4";
    cfg.value.visionModel = "glm-4v-flash";
  } else if (preset === "siliconflow") {
    cfg.value.visionBaseUrl = "https://api.siliconflow.cn/v1";
    cfg.value.visionModel = "Qwen/Qwen2.5-VL-7B-Instruct";
  } else if (preset === "openai") {
    cfg.value.visionBaseUrl = "https://api.openai.com/v1";
    cfg.value.visionModel = "gpt-4o-mini";
  } else if (preset === "ollama") {
    cfg.value.visionBaseUrl = "http://127.0.0.1:11434/v1";
    cfg.value.visionModel = "qwen2.5vl:7b";
    cfg.value.visionApiKey = "ollama";
  }
}

function copyLLMConfigToVision() {
  cfg.value.visionBaseUrl = cfg.value.llmBaseUrl;
  cfg.value.visionApiKey = cfg.value.llmApiKey;
  if (!cfg.value.visionModel) {
    cfg.value.visionModel = cfg.value.llmModel;
  }
  notify("info", t.value.toast.visionCopied);
}

async function testVision() {
  testingVision.value = true;
  testVisionOutput.value = "";
  try {
    const res = await Service.testVisionConnection({ ...cfg.value });
    testVisionOutput.value = t.value.settings.testOk + res;
    notify("success", t.value.toast.visionOk);
  } catch (err) {
    testVisionOutput.value = t.value.settings.testFail + String(err);
    notify("error", t.value.toast.llmFail);
  } finally {
    testingVision.value = false;
  }
}

const toast = ref<{ level: string; message: string } | null>(null);
let toastTimer: number | null = null;

function notify(level: "info" | "success" | "error", message: string) {
  toast.value = { level, message };
  if (toastTimer) window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    toast.value = null;
  }, 2600);
}

function toggleTheme() {
  const nextDark = !darkMode.value;
  if (skyTransitionRef.value) {
    void skyTransitionRef.value.play(nextDark, () => {
      darkMode.value = nextDark;
      localStorage.setItem("snap_theme", nextDark ? "dark" : "light");
    });
  } else {
    darkMode.value = nextDark;
    localStorage.setItem("snap_theme", nextDark ? "dark" : "light");
  }
}

const hasImage = computed(() => !!currentRecord.value?.imageDataUrl);

const hasInPlace = computed(() => {
  return !!inPlaceDataUrl.value && (currentRecord.value?.blocks.length ?? 0) > 0;
});

const activeExportImageUrl = computed(() => {
  if (!currentRecord.value?.imageDataUrl) return "";
  if (imageMode.value === "inplace" && inPlaceDataUrl.value) {
    return inPlaceDataUrl.value;
  }
  return currentRecord.value.imageDataUrl;
});

const filteredHistory = computed(() => {
  const q = historyQuery.value.trim().toLowerCase();
  if (!q) return history.value;
  return history.value.filter(
    (item) =>
      item.sourceText.toLowerCase().includes(q) ||
      item.translatedText.toLowerCase().includes(q)
  );
});

async function selectRecord(rec: TranslationRecord | null) {
  currentRecord.value = rec;
  sourceInput.value = rec?.sourceText ?? "";
  translatedOutput.value = rec?.translatedText ?? "";
  detectedLang.value = rec?.detectedLang ?? "";
  activeProvider.value =
    rec?.provider ||
    (engineChoice.value === "llm"
      ? t.value.topbar.engineLLM
      : engineChoice.value === "youdao"
        ? t.value.topbar.engineYoudao
        : engineChoice.value === "google"
          ? t.value.topbar.engineGoogle
          : t.value.topbar.engineBing);
  activeOcrLabel.value = rec?.ocrLanguage || "";
  inPlaceDataUrl.value = "";
  imageCollapsed.value = false;
  resetZoom();

  if (!rec || !rec.imageDataUrl) return;
  if (rec.blocks && rec.blocks.length > 0) {
    inPlaceDataUrl.value = await renderInPlaceDataURL(rec.imageDataUrl, rec.blocks);
  }
}

watch(
  () => currentRecord.value?.blocks,
  async () => {
    const rec = currentRecord.value;
    if (rec && rec.imageDataUrl && rec.blocks.length > 0) {
      inPlaceDataUrl.value = await renderInPlaceDataURL(rec.imageDataUrl, rec.blocks);
    } else {
      inPlaceDataUrl.value = "";
    }
  },
  { deep: true }
);

function clearWorkspace() {
  currentRecord.value = null;
  sourceInput.value = "";
  translatedOutput.value = "";
  detectedLang.value = "";
  activeOcrLabel.value = "";
  inPlaceDataUrl.value = "";
  textCollapsed.value = false;
  resetZoom();
}

function swapLanguages() {
  const curTarget =
    targetLang.value === "smart"
      ? detectedLang.value === "zh-Hans" || detectedLang.value === "zh-CN"
        ? "en"
        : "zh-CN"
      : targetLang.value;
  const curSource =
    sourceLang.value === "auto" ? detectedLang.value || "en" : sourceLang.value;
  sourceLang.value = curTarget;
  targetLang.value = curSource === "zh-Hans" ? "zh-CN" : curSource;
  if (translatedOutput.value.trim()) {
    const nextSrc = translatedOutput.value;
    sourceInput.value = nextSrc;
    currentRecord.value = null;
    inPlaceDataUrl.value = "";
    void runTranslate();
  }
}

async function triggerCapture(mode: "capture" | "translate" | "pin") {
  try {
    await Service.startCapture(mode, true);
  } catch (err) {
    notify("error", t.value.toast.captureFail + String(err));
  }
}

async function handlePickFile() {
  try {
    const dataUrl = await Service.pickImageFile();
    if (!dataUrl) return;
    busy.value = true;
    busyLabel.value = t.value.toast.busyOcr;
    const rec = await translateImageSmart(dataUrl, {
      sourceLang: sourceLang.value,
      targetLang: targetLang.value,
      engineOverride: engineChoice.value,
      saveToHistory: true,
      focusMain: false,
    });
    if (rec) {
      await selectRecord(rec);
      history.value = await Service.getHistory();
      switchNav("translate");
      notify("success", t.value.toast.imgDone);
    }
  } catch (err) {
    notify("error", String(err));
  } finally {
    busy.value = false;
  }
}

async function handleClipboardTranslate() {
  busy.value = true;
  busyLabel.value = t.value.toast.busyClip;
  try {
    const dataUrl = await Service.readClipboardImageDataURL();
    if (!dataUrl) return;
    const rec = await translateImageSmart(dataUrl, {
      sourceLang: sourceLang.value,
      targetLang: targetLang.value,
      engineOverride: engineChoice.value,
      saveToHistory: true,
      focusMain: false,
    });
    if (rec) {
      await selectRecord(rec);
      history.value = await Service.getHistory();
      switchNav("translate");
      notify("success", t.value.toast.clipImgDone);
    }
  } catch (err) {
    notify("error", String(err));
  } finally {
    busy.value = false;
  }
}

async function handleVisionRetranslate() {
  const img = currentRecord.value?.imageDataUrl;
  if (!img || busy.value) return;
  busy.value = true;
  busyLabel.value = t.value.toast.busyVision;
  try {
    const rec = await translateImageSmart(img, {
      sourceLang: sourceLang.value,
      targetLang: targetLang.value,
      ocrEngineOverride: "vision",
      engineOverride: engineChoice.value,
      saveToHistory: true,
      focusMain: false,
    });
    if (rec) {
      await selectRecord(rec);
      history.value = await Service.getHistory();
      notify("success", t.value.toast.visionDone);
    }
  } catch (err) {
    notify("error", String(err));
  } finally {
    busy.value = false;
  }
}

async function handleClipboardPin() {
  try {
    await Service.pinFromClipboard();
    notify("success", t.value.toast.clipPinDone);
  } catch (err) {
    notify("error", String(err));
  }
}

async function runTranslate(overrideEngine?: EngineKey) {
  if (translating.value) return;
  const chosenEngine = overrideEngine ?? engineChoice.value;
  engineChoice.value = chosenEngine;

  const text = sourceInput.value.trim();
  if (!text) {
    notify("info", t.value.toast.enterTextFirst);
    return;
  }

  translating.value = true;
  try {
    const rec = currentRecord.value;
    if (rec && rec.imageDataUrl) {
      const textChanged = text !== rec.sourceText.trim();
      const updated = await Service.retranslateBlocks({
        recordId: rec.id,
        blocks: textChanged ? [] : rec.blocks,
        sourceText: text,
        sourceLang: sourceLang.value,
        targetLang: targetLang.value,
        engineOverride: chosenEngine,
      });
      if (updated) {
        const merged: TranslationRecord = {
          ...rec,
          ...updated,
          imageDataUrl: rec.imageDataUrl,
          imageWidth: rec.imageWidth,
          imageHeight: rec.imageHeight,
        };
        await selectRecord(merged);
        history.value = await Service.getHistory();
      }
    } else {
      const res = await Service.translatePlainText(
        text,
        sourceLang.value,
        targetLang.value,
        chosenEngine
      );
      if (res) {
        translatedOutput.value = res.translatedText;
        detectedLang.value = res.detectedLang;
        activeProvider.value = res.provider;
      }
    }
  } catch (err) {
    notify("error", String(err));
  } finally {
    translating.value = false;
  }
}

async function copyText(text: string, label: string) {
  if (!text) return;
  await Service.copyTextToClipboard(text);
  notify("success", fmt(t.value.toast.copied, { label }));
}

async function copyActiveImage() {
  if (!activeExportImageUrl.value) return;
  await Service.copyImageToClipboard(activeExportImageUrl.value);
  notify(
    "success",
    imageMode.value === "inplace"
      ? t.value.toast.copiedInPlaceImg
      : t.value.toast.copiedOrigImg
  );
}

async function saveActiveImage() {
  if (!activeExportImageUrl.value) return;
  const saved = await Service.saveImageDialog(activeExportImageUrl.value, "");
  if (saved) notify("success", fmt(t.value.toast.savedTo, { path: saved }));
}

async function pinCurrentRecord() {
  const rec = currentRecord.value;
  if (!rec || !rec.imageDataUrl) return;
  await Service.createPin({
    imageDataUrl: rec.imageDataUrl,
    width: rec.imageWidth,
    height: rec.imageHeight,
    x: 0,
    y: 0,
    blocks: rec.blocks,
    sourceText: rec.sourceText,
    translatedText: rec.translatedText,
    viewMode: imageMode.value === "original" ? "image" : "inplace",
  });
  notify("success", t.value.toast.pinned);
}

async function openHistoryItem(item: TranslationRecord) {
  await selectRecord(item);
  switchNav("translate");
}

async function deleteHistoryItem(item: TranslationRecord, ev: Event) {
  ev.stopPropagation();
  const card = (ev.currentTarget as HTMLElement | null)?.closest(".history-card");
  if (card) {
    await new Promise<void>((resolve) => {
      gsap.to(card, {
        opacity: 0,
        scale: 0.9,
        y: -6,
        duration: 0.2,
        ease: "power2.in",
        onComplete: resolve,
      });
    });
  }
  history.value = await Service.deleteHistoryItem(item.id);
  if (currentRecord.value?.id === item.id) {
    clearWorkspace();
  }
  notify("info", t.value.toast.itemDeleted);
}

async function clearHistory() {
  await Service.clearHistory();
  history.value = [];
  if (currentRecord.value?.imageDataUrl) {
    clearWorkspace();
  }
  notify("info", t.value.toast.historyCleared);
}

async function toggleAutoStart(next: boolean) {
  try {
    const actual = await Service.setAutoStart(next);
    cfg.value.autoStart = actual;
    notify("success", actual ? t.value.toast.autoStartOn : t.value.toast.autoStartOff);
  } catch (err) {
    notify("error", String(err));
  }
}

async function pickSaveDir() {
  try {
    const picked = await Service.pickSaveDir(cfg.value.saveDir);
    if (!picked) return;
    cfg.value.saveDir = picked;
    const saved = await Service.saveConfig({ ...cfg.value });
    cfg.value = saved;
    notify("success", t.value.toast.saveDirUpdated);
  } catch (err) {
    notify("error", String(err));
  }
}

async function openSaveDir() {
  try {
    await Service.openSaveDir(cfg.value.saveDir);
  } catch (err) {
    notify("error", String(err));
  }
}

async function saveSettings() {
  savingConfig.value = true;
  try {
    const saved = await Service.saveConfig({ ...cfg.value });
    cfg.value = saved;
    sourceLang.value = saved.sourceLang;
    targetLang.value = saved.targetLang;
    engineChoice.value = normalizeEngine(saved.engine);
    hotkeyStatus.value = await Service.getHotkeyStatus();
    if (hotkeyStatus.value.warnings) {
      notify("error", t.value.toast.settingsHotkeyWarn + hotkeyStatus.value.warnings);
    } else {
      notify("success", t.value.toast.settingsSaved);
    }
  } catch (err) {
    notify("error", t.value.toast.settingsSaveFail + String(err));
  } finally {
    savingConfig.value = false;
  }
}

function applyLLMPreset(preset: "openai" | "deepseek" | "siliconflow" | "ollama") {
  cfg.value.engine = "llm";
  if (preset === "openai") {
    cfg.value.llmBaseUrl = "https://api.openai.com/v1";
    cfg.value.llmModel = "gpt-4o-mini";
  } else if (preset === "deepseek") {
    cfg.value.llmBaseUrl = "https://api.deepseek.com/v1";
    cfg.value.llmModel = "deepseek-chat";
  } else if (preset === "siliconflow") {
    cfg.value.llmBaseUrl = "https://api.siliconflow.cn/v1";
    cfg.value.llmModel = "Qwen/Qwen2.5-7B-Instruct";
  } else if (preset === "ollama") {
    cfg.value.llmBaseUrl = "http://127.0.0.1:11434/v1";
    cfg.value.llmModel = "qwen2.5:7b";
    cfg.value.llmApiKey = "ollama";
  }
}

async function testLLM() {
  testingLLM.value = true;
  testLLMOutput.value = "";
  try {
    const res = await Service.testLLMConnection({ ...cfg.value });
    testLLMOutput.value = t.value.settings.testOk + res;
    notify("success", t.value.toast.llmOk);
  } catch (err) {
    testLLMOutput.value = t.value.settings.testFail + String(err);
    notify("error", t.value.toast.llmFail);
  } finally {
    testingLLM.value = false;
  }
}

function onPaste(e: ClipboardEvent) {
  if (activeNav.value !== "translate") return;
  const items = e.clipboardData?.items;
  if (items) {
    for (const item of items) {
      if (item.type.startsWith("image/")) {
        e.preventDefault();
        const file = item.getAsFile();
        if (file) void translateDroppedFile(file);
        return;
      }
    }
  }

  const pastedText = e.clipboardData?.getData("text/plain") ?? "";
  if (!pastedText.trim()) return;

  const target = e.target as HTMLElement | null;
  const isSourceEditor = target instanceof HTMLTextAreaElement && target.classList.contains("editor-area");
  const isOtherEditable =
    !isSourceEditor &&
    target &&
    (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.isContentEditable);
  if (isOtherEditable) return;

  if (isSourceEditor) {
    // Allow native paste into the textarea, then auto-translate right after v-model updates
    window.setTimeout(() => {
      if (sourceInput.value.trim()) {
        void runTranslate();
      }
    }, 0);
  } else {
    // Global Ctrl+V anywhere in the translate view: paste into source editor and translate immediately
    e.preventDefault();
    currentRecord.value = null;
    inPlaceDataUrl.value = "";
    textCollapsed.value = false;
    sourceInput.value = pastedText;
    void runTranslate();
  }
}

function onDrop(e: DragEvent) {
  e.preventDefault();
  const file = e.dataTransfer?.files?.[0];
  if (file && file.type.startsWith("image/")) {
    void translateDroppedFile(file);
  }
}

async function translateDroppedFile(file: File) {
  const dataUrl = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = reject;
    reader.readAsDataURL(file);
  });
  busy.value = true;
  busyLabel.value = t.value.toast.busyOcr;
  try {
    const rec = await translateImageSmart(dataUrl, {
      sourceLang: sourceLang.value,
      targetLang: targetLang.value,
      engineOverride: engineChoice.value,
      saveToHistory: true,
      focusMain: false,
    });
    if (rec) {
      await selectRecord(rec);
      history.value = await Service.getHistory();
      switchNav("translate");
      notify("success", t.value.toast.dropDone);
    }
  } catch (err) {
    notify("error", String(err));
  } finally {
    busy.value = false;
  }
}

function onSourceKeyDown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
    e.preventDefault();
    void runTranslate();
  }
}

let offRecord: (() => void) | null = null;
let offNotice: (() => void) | null = null;
let offRapidProgress: (() => void) | null = null;
let autoTourTimer: number | null = null;
let onFirstVisibleForTour: (() => void) | null = null;

const tourOpen = ref(false);

const tourSteps = computed<TourStep[]>(() => {
  const s = t.value.tour.steps;
  return [
    {
      id: "welcome",
      title: s.welcomeTitle,
      description: s.welcomeDesc,
      icon: "sparkles",
      nav: "translate",
      placement: "center",
      welcomePills: [
        t.value.tour.welcomePill1,
        t.value.tour.welcomePill2,
        t.value.tour.welcomePill3,
      ],
    },
    {
      id: "quick-tools",
      title: s.quickToolsTitle,
      description: s.quickToolsDesc,
      icon: "scan-text",
      target: '[data-tour="quick-tools"]',
      nav: "translate",
      placement: "bottom",
      padding: 8,
      radius: 12,
      shortcuts: [
        cfg.value.shortcutTranslate,
        cfg.value.shortcutCapture,
        cfg.value.shortcutCapturePin,
        "Ctrl+V",
      ],
    },
    {
      id: "lang-bar",
      title: s.langBarTitle,
      description: s.langBarDesc,
      icon: "languages",
      target: '[data-tour="lang-bar"]',
      nav: "translate",
      placement: "bottom",
      padding: 8,
      radius: 12,
    },
    {
      id: "workspace",
      title: s.workspaceTitle,
      description: s.workspaceDesc,
      icon: "eye",
      target: '[data-tour="translator-card"]',
      nav: "translate",
      placement: "top",
      padding: 8,
      radius: 16,
      shortcuts: ["Ctrl+Enter"],
    },
    {
      id: "shortcuts",
      title: s.shortcutsTitle,
      description: s.shortcutsDesc,
      icon: "keyboard",
      target: '[data-tour="shortcut-strip"]',
      nav: "translate",
      placement: "top",
      padding: 6,
      radius: 12,
      shortcuts: [
        cfg.value.shortcutCapture,
        cfg.value.shortcutTranslate,
        cfg.value.shortcutCapturePin,
        cfg.value.shortcutPin,
        "P",
        "T",
        "C",
      ],
    },
    {
      id: "nav-rail",
      title: s.navRailTitle,
      description: s.navRailDesc,
      icon: "history",
      target: '[data-tour="nav-rail"]',
      nav: "translate",
      placement: "right",
      padding: 4,
      radius: 14,
    },
    {
      id: "settings",
      title: s.settingsTitle,
      description: s.settingsDesc,
      icon: "compass",
      target: '[data-tour="settings-tour-card"]',
      nav: "settings",
      placement: "top",
      padding: 8,
      radius: 14,
    },
  ];
});

function startTour() {
  if (activeNav.value !== "translate") {
    switchNav("translate");
  }
  tourOpen.value = true;
}

function onTourNavigate(nav: NavKey) {
  switchNav(nav);
}

function completeTour(returnToTranslate: boolean) {
  tourOpen.value = false;
  if (!cfg.value.onboardingCompleted) {
    cfg.value.onboardingCompleted = true;
    void Service.setOnboardingCompleted(true);
  }
  if (returnToTranslate && activeNav.value !== "translate") {
    switchNav("translate");
  }
}

function scheduleFirstRunTour() {
  const trigger = () => {
    if (autoTourTimer !== null) window.clearTimeout(autoTourTimer);
    autoTourTimer = window.setTimeout(() => {
      autoTourTimer = null;
      if (!cfg.value.onboardingCompleted && !tourOpen.value) {
        startTour();
      }
    }, 420);
  };

  if (!document.hidden) {
    trigger();
    return;
  }

  onFirstVisibleForTour = () => {
    if (!document.hidden) {
      if (onFirstVisibleForTour) {
        document.removeEventListener("visibilitychange", onFirstVisibleForTour);
        onFirstVisibleForTour = null;
      }
      trigger();
    }
  };
  document.addEventListener("visibilitychange", onFirstVisibleForTour);
}

onMounted(async () => {
  window.addEventListener("paste", onPaste);

  await nextTick();
  animateNavIndicator(activeNav.value, true);

  const [loadedCfg, path, hk, hist, v6Status, rStatus] = await Promise.all([
    Service.getConfig(),
    Service.getConfigPath(),
    Service.getHotkeyStatus(),
    Service.getHistory(),
    Service.getPPOCRv6Status(""),
    Service.getRapidOCRStatus("", ""),
  ]);
  cfg.value = loadedCfg;
  ppv6Status.value = v6Status;
  rapidStatus.value = rStatus;
  sourceLang.value = loadedCfg.sourceLang;
  targetLang.value = loadedCfg.targetLang;
  engineChoice.value = normalizeEngine(loadedCfg.engine);
  configPath.value = path;
  hotkeyStatus.value = hk;
  history.value = hist;
  if (hist.length > 0 && hist[0]) {
    await selectRecord(hist[0]);
  }

  if (!loadedCfg.onboardingCompleted) {
    scheduleFirstRunTour();
  }

  offRecord = events.snapTranslationRecord.on(async (rec) => {
    if (tourOpen.value) {
      completeTour(false);
    }
    history.value = await Service.getHistory();
    await selectRecord(rec);
    switchNav("translate");
  });

  offNotice = events.snapNotice.on((note) => {
    const lvl = note.level === "error" || note.level === "success" ? note.level : "info";
    notify(lvl, note.message);
  });

  offRapidProgress = events.snapRapidocrProgress.on((prog) => {
    rapidProgress.value = prog;
  });
});

onUnmounted(() => {
  window.removeEventListener("paste", onPaste);
  if (autoTourTimer !== null) window.clearTimeout(autoTourTimer);
  if (onFirstVisibleForTour) {
    document.removeEventListener("visibilitychange", onFirstVisibleForTour);
  }
  offRecord?.();
  offNotice?.();
  offRapidProgress?.();
});
</script>

<template>
  <div
    class="app-frame"
    :class="{ dark: darkMode }"
    @dragover.prevent
    @drop="onDrop"
  >
    <!-- Minimalist Left Navigation Rail with GSAP Elastic Pill -->
    <aside class="nav-rail" data-tour="nav-rail">
      <div class="rail-brand" :title="`${t.appName} · ${t.appSubtitle}`">
        <img src="/app-icon.png" alt="SnapTranslate" class="logo-img" draggable="false" />
      </div>

      <nav ref="navMenuRef" class="rail-menu">
        <!-- GSAP animated floating pill behind active tab -->
        <div ref="navIndicatorRef" class="nav-indicator">
          <span class="nav-bar-accent" />
        </div>

        <button
          v-for="item in navItems"
          :key="item.key"
          :ref="(el) => setNavBtnRef(item.key, el)"
          class="rail-item"
          :class="{ active: activeNav === item.key }"
          @click="switchNav(item.key)"
        >
          <span :ref="(el) => setNavIconRef(item.key, el)" class="rail-icon">
            <AppIcon :name="item.icon" :size="18" :stroke-width="activeNav === item.key ? 2 : 1.7" />
          </span>
          <span class="rail-label">{{ item.label }}</span>
          <span v-if="item.key === 'history' && history.length > 0" class="rail-badge">
            {{ history.length }}
          </span>
        </button>
      </nav>

      <div class="rail-bottom">
        <button
          class="rail-icon-btn lang-toggle"
          :title="t.nav.switchLang"
          @click="toggleLocale"
        >
          {{ locale === "zh-CN" ? "EN" : "中" }}
        </button>
        <button
          class="rail-icon-btn"
          :title="darkMode ? t.nav.switchToLight : t.nav.switchToDark"
          @click="toggleTheme"
        >
          <AppIcon :name="darkMode ? 'sun' : 'moon'" :size="16" />
        </button>
      </div>
    </aside>

    <!-- Main Content Column -->
    <div ref="viewContainerRef" class="main-col">
      <!-- ==================== TRANSLATE WORKSPACE ==================== -->
      <template v-if="activeNav === 'translate'">
        <header class="workspace-header">
          <div class="lang-bar" data-tour="lang-bar">
            <select v-model="sourceLang" class="lang-select">
              <option v-for="l in SOURCE_LANGS" :key="l.code" :value="l.code">
                {{ optionLabel(l, locale) }}
              </option>
            </select>

            <button class="swap-btn" :title="t.topbar.swapLang" @click="swapLanguages">
              <AppIcon name="swap" :size="15" />
            </button>

            <select
              v-model="targetLang"
              class="lang-select"
              @change="sourceInput.trim() && runTranslate()"
            >
              <option v-for="l in TARGET_LANGS" :key="l.code" :value="l.code">
                {{ optionLabel(l, locale) }}
              </option>
            </select>

            <SegmentedSwitch
              :model-value="engineChoice === 'mymemory' ? 'bing' : engineChoice"
              :options="topEngineOptions"
              variant="surface"
              style="margin-left: 6px"
              @change="onEngineSwitch"
            />
          </div>

          <div class="quick-tools" data-tour="quick-tools">
            <button
              class="action-btn primary"
              :title="`${t.topbar.tipSnapTranslate} (${cfg.shortcutTranslate})`"
              @click="triggerCapture('translate')"
            >
              <AppIcon name="scan-text" :size="15" />
              <span>{{ t.topbar.snapTranslate }}</span>
              <kbd>{{ cfg.shortcutTranslate }}</kbd>
            </button>
            <button
              class="action-btn"
              :title="`${t.topbar.tipSnapCapture} (${cfg.shortcutCapture})`"
              @click="triggerCapture('capture')"
            >
              <AppIcon name="crop" :size="14" />
              <span>{{ t.topbar.snapCapture }}</span>
              <kbd>{{ cfg.shortcutCapture }}</kbd>
            </button>
            <button
              class="action-btn"
              :title="`${t.topbar.tipSnapPin} (${cfg.shortcutCapturePin})`"
              @click="triggerCapture('pin')"
            >
              <AppIcon name="pin" :size="14" />
              <span>{{ t.topbar.snapPin }}</span>
              <kbd>{{ cfg.shortcutCapturePin }}</kbd>
            </button>
            <button
              class="action-btn ghost"
              :title="t.topbar.tipClipboard"
              @click="handleClipboardTranslate"
            >
              <AppIcon name="clipboard" :size="14" />
              <span>{{ t.topbar.translateClipboard }}</span>
            </button>
            <button
              class="action-btn ghost"
              :title="t.topbar.tipImport"
              @click="handlePickFile"
            >
              <AppIcon name="image" :size="14" />
              <span>{{ t.topbar.importImage }}</span>
            </button>
          </div>
        </header>

        <div class="translate-body">
          <!-- Optional Visual Screenshot Preview & In-Place Comparison Card -->
          <section
            v-if="hasImage && currentRecord"
            ref="imageCardRef"
            class="image-card"
            :class="{ collapsed: imageCollapsed, expanded: textCollapsed && !imageCollapsed }"
          >
            <div class="image-card-bar">
              <div class="bar-left">
                <button class="collapse-btn" @click="imageCollapsed = !imageCollapsed; if (imageCollapsed) setTextCollapsed(false)">
                  <AppIcon :name="imageCollapsed ? 'chevron-right' : 'chevron-down'" :size="14" />
                  <span>{{ imageCollapsed ? t.studio.expandPreview : t.studio.imageView }}</span>
                </button>
                <SegmentedSwitch
                  v-if="!imageCollapsed"
                  :model-value="imageMode"
                  :options="imageModeOptions"
                  size="sm"
                  variant="solid"
                  @update:model-value="(v) => setImageMode(v as 'inplace' | 'original' | 'split')"
                />
              </div>

              <div class="bar-right">
                <div v-if="!imageCollapsed" class="zoom-group">
                  <button class="zoom-btn" :title="t.studio.zoomOut" @click="zoomOut">
                    <AppIcon name="zoom-out" :size="13" />
                  </button>
                  <button class="zoom-val" :title="t.studio.zoomReset" @click="resetZoom">
                    {{ Math.round(imageZoom * 100) }}%
                  </button>
                  <button class="zoom-btn" :title="t.studio.zoomIn" @click="zoomIn">
                    <AppIcon name="zoom-in" :size="13" />
                  </button>
                </div>
                <button
                  v-if="!imageCollapsed"
                  class="mini-action"
                  @click="setTextCollapsed(!textCollapsed)"
                >
                  <AppIcon :name="textCollapsed ? 'chevron-down' : 'chevron-right'" :size="13" />
                  <span>{{ textCollapsed ? t.studio.expandTextBtn : t.studio.foldTextBtn }}</span>
                </button>
                <button
                  class="mini-action"
                  :title="t.studio.aiVisionTip"
                  @click="handleVisionRetranslate"
                >
                  <AppIcon name="sparkles" :size="13" />
                  <span>{{ t.studio.aiVisionBtn }}</span>
                </button>
                <button class="mini-action" @click="pinCurrentRecord">
                  <AppIcon name="pin" :size="13" />
                  <span>{{ t.studio.pin }}</span>
                </button>
                <button class="mini-action" @click="copyActiveImage">
                  <AppIcon name="copy" :size="13" />
                  <span>{{ t.studio.copyImg }}</span>
                </button>
                <button class="mini-action" @click="saveActiveImage">
                  <AppIcon name="download" :size="13" />
                  <span>{{ t.studio.savePng }}</span>
                </button>
                <button
                  class="mini-action muted"
                  :title="t.studio.closeImageTip"
                  @click="clearWorkspace"
                >
                  <AppIcon name="x" :size="14" />
                </button>
              </div>
            </div>

            <div
              v-if="!imageCollapsed"
              class="image-stage"
            >
              <!-- Side-by-side independent clipped viewports: zero overlap, synced drag-pan & zoom -->
              <div v-if="imageMode === 'split' && hasInPlace" class="split-view">
                <div class="split-item">
                  <span class="split-tag">{{ t.studio.originalTag }}</span>
                  <div
                    class="viewport-box"
                    :class="{ pannable: imageZoom > 1, grabbing: isPanning }"
                    @wheel="onImageStageWheel"
                    @pointerdown="onViewportPointerDown"
                    @pointermove="onViewportPointerMove"
                    @pointerup="onViewportPointerUp"
                    @pointercancel="onViewportPointerUp"
                  >
                    <img
                      :src="currentRecord.imageDataUrl"
                      class="preview-img"
                      :style="{ transform: previewImgTransform }"
                      draggable="false"
                    />
                  </div>
                </div>
                <div class="split-item">
                  <span class="split-tag accent">{{ t.studio.inPlaceTag }}</span>
                  <div
                    class="viewport-box"
                    :class="{ pannable: imageZoom > 1, grabbing: isPanning }"
                    @wheel="onImageStageWheel"
                    @pointerdown="onViewportPointerDown"
                    @pointermove="onViewportPointerMove"
                    @pointerup="onViewportPointerUp"
                    @pointercancel="onViewportPointerUp"
                  >
                    <img
                      :src="inPlaceDataUrl"
                      class="preview-img"
                      :style="{ transform: previewImgTransform }"
                      draggable="false"
                    />
                  </div>
                </div>
              </div>

              <!-- Single independent clipped viewport -->
              <div
                v-else
                class="viewport-box single"
                :class="{ pannable: imageZoom > 1, grabbing: isPanning }"
                @wheel="onImageStageWheel"
                @pointerdown="onViewportPointerDown"
                @pointermove="onViewportPointerMove"
                @pointerup="onViewportPointerUp"
                @pointercancel="onViewportPointerUp"
              >
                <img
                  :src="imageMode === 'inplace' && hasInPlace ? inPlaceDataUrl : currentRecord.imageDataUrl"
                  class="preview-img"
                  :style="{ transform: previewImgTransform }"
                  draggable="false"
                />
              </div>

              <div v-if="imageZoom > 1" class="pan-hint-pill">
                {{ t.studio.dragPanHint }}
              </div>
            </div>
          </section>

          <!-- Dual-Pane Translator Card (GSAP foldable when focusing on screenshot comparison) -->
          <section
            ref="translatorCardRef"
            class="translator-card"
            :class="{ folded: textCollapsed }"
            data-tour="translator-card"
          >
            <!-- Compact folded bar to expand text panes back with GSAP -->
            <div v-if="textCollapsed" class="folded-text-bar" @click="setTextCollapsed(false)">
              <div class="folded-left">
                <AppIcon name="chevron-right" :size="14" />
                <span>{{ t.studio.foldTextBar }}</span>
                <span v-if="activeOcrLabel && hasImage" class="ocr-chip">{{ activeOcrLabel }}</span>
                <span v-if="activeProvider" class="provider-chip">{{ activeProvider }}</span>
              </div>
              <div class="folded-right" @click.stop>
                <button
                  class="mini-action"
                  :disabled="!translatedOutput"
                  @click="copyText(translatedOutput, t.toast.targetLabel)"
                >
                  <AppIcon name="copy" :size="13" />
                  <span>{{ t.studio.copyTranslation }}</span>
                </button>
                <button class="mini-action" @click="setTextCollapsed(false)">
                  {{ t.studio.expandTextBtn }}
                </button>
              </div>
            </div>

            <div v-show="!textCollapsed" ref="translatorBodyRef" class="translator-grid">
            <div class="pane source-pane">
              <div class="pane-top">
                <span class="pane-title">
                  {{ hasImage ? t.studio.ocrSource : t.studio.textSource }}
                  <span v-if="activeOcrLabel && hasImage" class="ocr-chip">{{ activeOcrLabel }}</span>
                  <span v-if="detectedLang" class="lang-chip">{{ langLabel(detectedLang, locale) }}</span>
                </span>
                <button v-if="sourceInput" class="text-btn" @click="clearWorkspace">
                  {{ t.studio.clear }}
                </button>
              </div>

              <textarea
                v-model="sourceInput"
                class="editor-area"
                :placeholder="t.studio.placeholder"
                @keydown="onSourceKeyDown"
              />

              <div class="pane-footer">
                <span class="char-count">{{ fmt(t.studio.chars, { n: sourceInput.length }) }}</span>
                <div class="footer-actions">
                  <button
                    v-if="sourceInput"
                    class="text-btn"
                    @click="copyText(sourceInput, t.toast.sourceLabel)"
                  >
                    <AppIcon name="copy" :size="13" />
                    <span>{{ t.studio.copySource }}</span>
                  </button>
                  <button
                    class="translate-btn"
                    :disabled="!sourceInput.trim() || translating"
                    @click="runTranslate()"
                  >
                    {{ translating ? t.studio.translating : t.studio.translate }}
                  </button>
                </div>
              </div>
            </div>

            <div class="pane target-pane">
              <div class="pane-top">
                <span class="pane-title">
                  {{ t.studio.translationTitle }}
                  <span v-if="activeProvider" class="provider-chip">{{ activeProvider }}</span>
                </span>
                <span v-if="translating" class="inline-loading">{{ t.studio.translatingInline }}</span>
              </div>

              <div class="output-area" :class="{ empty: !translatedOutput }">
                <template v-if="translatedOutput">{{ translatedOutput }}</template>
                <template v-else>{{ t.studio.outputEmpty }}</template>
              </div>

              <div class="pane-footer">
                <span class="char-count">{{ fmt(t.studio.chars, { n: translatedOutput.length }) }}</span>
                <div class="footer-actions">
                  <button
                    v-if="hasImage"
                    class="text-btn"
                    @click="pinCurrentRecord"
                  >
                    <AppIcon name="pin" :size="13" />
                    <span>{{ t.studio.pinToDesktop }}</span>
                  </button>
                  <button
                    class="copy-primary-btn"
                    :disabled="!translatedOutput"
                    @click="copyText(translatedOutput, t.toast.targetLabel)"
                  >
                    <AppIcon name="copy" :size="14" />
                    <span>{{ t.studio.copyTranslation }}</span>
                  </button>
                </div>
              </div>
            </div>
            </div>
          </section>

          <!-- Subtle Shortcut Footer Strip -->
          <footer class="shortcut-strip" data-tour="shortcut-strip">
            <button class="strip-item" @click="triggerCapture('capture')">
              <kbd>{{ cfg.shortcutCapture }}</kbd> {{ t.studio.stripCapture }}
            </button>
            <button class="strip-item" @click="triggerCapture('translate')">
              <kbd>{{ cfg.shortcutTranslate }}</kbd> {{ t.studio.stripTranslate }}
            </button>
            <button class="strip-item" @click="triggerCapture('pin')">
              <kbd>{{ cfg.shortcutCapturePin }}</kbd> {{ t.studio.stripCapturePin }}
            </button>
            <button class="strip-item" @click="handleClipboardPin">
              <kbd>{{ cfg.shortcutPin }}</kbd> {{ t.studio.stripClipboardPin }}
            </button>
            <span class="strip-tip">
              {{ t.studio.stripTipPrefix }} <kbd>P</kbd> {{ t.studio.stripTipPin }} <kbd>T</kbd> {{ t.studio.stripTipTrans }}
            </span>
          </footer>
        </div>
      </template>

      <!-- ==================== HISTORY VIEW ==================== -->
      <template v-else-if="activeNav === 'history'">
        <header class="subpage-header">
          <div>
            <h2>{{ t.history.title }}</h2>
            <p>{{ t.history.subtitle }}</p>
          </div>
          <div class="subpage-actions">
            <div class="search-wrap">
              <AppIcon name="search" :size="14" class="search-ico" />
              <input
                v-model="historyQuery"
                class="search-input"
                :placeholder="t.history.searchPlaceholder"
              />
            </div>
            <button
              v-if="history.length > 0"
              class="action-btn danger"
              @click="clearHistory"
            >{{ t.history.clearAll }}</button>
          </div>
        </header>

        <div class="subpage-scroll">
          <div v-if="filteredHistory.length === 0" class="empty-state">
            <div class="empty-icon">
              <AppIcon name="history" :size="30" :stroke-width="1.5" />
            </div>
            <p>
              {{
                history.length === 0
                  ? fmt(t.history.emptyNone, { key: cfg.shortcutTranslate })
                  : t.history.emptySearch
              }}
            </p>
          </div>

          <div v-else class="history-grid">
            <article
              v-for="item in filteredHistory"
              :key="item.id"
              class="history-card ripple-card"
              @click="openHistoryItem(item)"
            >
              <img v-if="item.imageDataUrl" :src="item.imageDataUrl" class="hcard-thumb" />
              <div class="hcard-body">
                <div class="hcard-meta">
                  <span>{{ item.createdAt }}</span>
                  <div class="hcard-meta-right">
                    <span class="provider-chip">{{ item.provider }}</span>
                    <button
                      class="hcard-del-btn"
                      :title="t.history.deleteItem"
                      @click="deleteHistoryItem(item, $event)"
                    >
                      <AppIcon name="trash" :size="13" />
                    </button>
                  </div>
                </div>
                <p class="hcard-tr">{{ item.translatedText || t.history.noText }}</p>
                <p class="hcard-src">{{ item.sourceText }}</p>
              </div>
            </article>
          </div>
        </div>
      </template>

      <!-- ==================== SETTINGS VIEW ==================== -->
      <template v-else>
        <header class="subpage-header">
          <div>
            <h2>{{ t.settings.title }}</h2>
            <p>{{ t.settings.subtitle }}</p>
          </div>
          <button class="action-btn primary" :disabled="savingConfig" @click="saveSettings">
            <AppIcon name="check" :size="15" />
            <span>{{ savingConfig ? t.settings.saving : t.settings.save }}</span>
          </button>
        </header>

        <div class="subpage-scroll">
          <div class="settings-wrap">
            <section class="s-card">
              <div class="s-row-between">
                <div>
                  <h3>{{ t.settings.uiLangTitle }}</h3>
                  <p class="s-desc" style="margin-bottom: 0">{{ t.settings.uiLangDesc }}</p>
                </div>
                <SegmentedSwitch
                  :model-value="locale"
                  :options="uiLangOptions"
                  variant="solid"
                  @update:model-value="(v) => setLocale(v as 'zh-CN' | 'en-US')"
                />
              </div>
            </section>

            <section class="s-card">
              <h3>{{ t.settings.hotkeyTitle }}</h3>
              <p class="s-desc">{{ t.settings.hotkeyDesc }}</p>
              <div class="grid-4">
                <label class="s-field">
                  <span>{{ t.settings.hkCapture }}</span>
                  <input v-model="cfg.shortcutCapture" class="s-input" placeholder="Alt+A" />
                </label>
                <label class="s-field">
                  <span>{{ t.settings.hkTranslate }}</span>
                  <input v-model="cfg.shortcutTranslate" class="s-input" placeholder="Alt+T" />
                </label>
                <label class="s-field">
                  <span>{{ t.settings.hkCapturePin }}</span>
                  <input v-model="cfg.shortcutCapturePin" class="s-input" placeholder="Alt+S" />
                </label>
                <label class="s-field">
                  <span>{{ t.settings.hkClipboardPin }}</span>
                  <input v-model="cfg.shortcutPin" class="s-input" placeholder="Alt+P" />
                </label>
              </div>
              <div v-if="hotkeyStatus.warnings" class="warn-banner">{{ hotkeyStatus.warnings }}</div>
            </section>

            <section class="s-card">
              <h3>{{ t.settings.ocrTitle }}</h3>
              <div
                class="engine-grid"
                :style="{ marginBottom: cfg.ocrEngine !== 'windows' ? '14px' : '0' }"
              >
                <div
                  class="engine-card ripple-card"
                  :class="{ active: cfg.ocrEngine === 'ppocrv6' }"
                  @click="cfg.ocrEngine = 'ppocrv6'; refreshPPv6Status()"
                >
                  <div class="ec-title">
                    <AppIcon name="cpu" :size="15" />
                    <span>{{ t.settings.ocrPPv6Title }}</span>
                    <span v-if="ppv6Status?.installed" class="status-pill ready">{{ t.settings.rapidReady }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.ocrPPv6Desc }}</div>
                </div>
                <div
                  class="engine-card ripple-card"
                  :class="{ active: cfg.ocrEngine === 'windows' }"
                  @click="cfg.ocrEngine = 'windows'"
                >
                  <div class="ec-title">
                    <AppIcon name="monitor" :size="15" />
                    <span>{{ t.settings.ocrWinTitle }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.ocrWinDesc }}</div>
                </div>
                <div
                  class="engine-card ripple-card"
                  :class="{ active: cfg.ocrEngine === 'rapidocr' }"
                  @click="cfg.ocrEngine = 'rapidocr'; refreshRapidStatus()"
                >
                  <div class="ec-title">
                    <AppIcon name="cpu" :size="15" />
                    <span>{{ t.settings.ocrRapidTitle }}</span>
                    <span
                      v-if="rapidStatus?.installed"
                      class="status-pill ready"
                    >{{ t.settings.rapidReady }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.ocrRapidDesc }}</div>
                </div>
                <div
                  class="engine-card ripple-card"
                  :class="{ active: cfg.ocrEngine === 'vision' }"
                  @click="cfg.ocrEngine = 'vision'"
                >
                  <div class="ec-title">
                    <AppIcon name="sparkles" :size="15" />
                    <span>{{ t.settings.ocrVisionTitle }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.ocrVisionDesc }}</div>
                </div>
              </div>

              <!-- On-demand Pure Go ONNX + PP-OCRv6 config drawer -->
              <Transition :css="false" @enter="onDrawerEnter" @leave="onDrawerLeave">
                <div v-if="cfg.ocrEngine === 'ppocrv6'" class="llm-box">
                  <div class="rapid-status-row">
                    <span class="rapid-dot" :class="{ ready: ppv6Status?.installed }" />
                    <span class="rapid-status-text">
                      {{ ppv6Status?.installed ? ppv6Status.message : t.settings.ppv6Missing }}
                    </span>
                  </div>
                  <div v-if="ppv6Status?.installed" class="s-field" style="margin-top: 10px">
                    <span>{{ t.settings.rapidDirLabel }}</span>
                    <input :value="ppv6Status.dir" class="s-input dir-picker-input" readonly />
                  </div>
                  <div class="test-bar" style="margin-top: 12px">
                    <button
                      v-if="ppv6Status?.installed"
                      class="action-btn primary"
                      :disabled="testingPPv6"
                      @click="testPPv6"
                    >
                      {{ testingPPv6 ? t.settings.ppv6TestingBtn : t.settings.ppv6TestBtn }}
                    </button>
                    <button class="action-btn" @click="pickPPv6Dir">
                      <span>{{ t.settings.ppv6PickBtn }}</span>
                    </button>
                    <span v-if="testPPv6Output" class="test-msg">{{ testPPv6Output }}</span>
                  </div>
                </div>
              </Transition>

              <!-- On-demand RapidOCR-json (ONNX + PP-OCRv4) config drawer -->
              <Transition :css="false" @enter="onDrawerEnter" @leave="onDrawerLeave">
                <div v-if="cfg.ocrEngine === 'rapidocr'" class="llm-box">
                  <div class="rapid-status-row">
                    <span class="rapid-dot" :class="{ ready: rapidStatus?.installed }" />
                    <span class="rapid-status-text">
                      {{ rapidStatus?.installed ? rapidStatus.message : t.settings.rapidMissing }}
                    </span>
                  </div>

                  <div v-if="installingRapid && rapidProgress" class="rapid-progress-wrap">
                    <div class="rapid-progress-track">
                      <div
                        class="rapid-progress-fill"
                        :style="{ width: `${Math.max(4, Math.min(100, rapidProgress.percent))}%` }"
                      />
                    </div>
                    <span class="rapid-progress-msg">{{ rapidProgress.message }}</span>
                  </div>

                  <div v-if="rapidStatus?.installed" class="grid-2" style="margin-top: 10px">
                    <label class="s-field">
                      <span>{{ t.settings.rapidModelLabel }}</span>
                      <select v-model="cfg.rapidOcrModel" class="s-input" @change="refreshRapidStatus">
                        <option
                          v-for="opt in rapidModelOptions"
                          :key="opt.value"
                          :value="opt.value"
                          :disabled="rapidStatus.models.length > 0 && !rapidStatus.models.includes(opt.value)"
                        >
                          {{ opt.label }}
                        </option>
                      </select>
                    </label>
                    <div class="s-field">
                      <span>{{ t.settings.rapidDirLabel }}</span>
                      <input :value="rapidStatus.dir" class="s-input dir-picker-input" readonly />
                    </div>
                  </div>

                  <div class="test-bar" style="margin-top: 12px">
                    <button
                      v-if="!rapidStatus?.installed"
                      class="action-btn primary"
                      :disabled="installingRapid"
                      @click="installRapidOCR"
                    >
                      <AppIcon name="download" :size="14" />
                      <span>{{ installingRapid ? t.settings.rapidInstallingBtn : t.settings.rapidInstallBtn }}</span>
                    </button>
                    <button
                      v-if="rapidStatus?.installed"
                      class="action-btn"
                      :disabled="testingRapid"
                      @click="testRapidOCR"
                    >
                      {{ testingRapid ? t.settings.rapidTestingBtn : t.settings.rapidTestBtn }}
                    </button>
                    <button class="action-btn" :disabled="installingRapid" @click="pickRapidOCRDir">
                      <span>{{ t.settings.rapidPickBtn }}</span>
                    </button>
                    <span v-if="testRapidOutput" class="test-msg">{{ testRapidOutput }}</span>
                  </div>
                </div>
              </Transition>

              <!-- On-demand Vision LLM config drawer (only shown when AI Vision OCR is selected) -->
              <Transition :css="false" @enter="onDrawerEnter" @leave="onDrawerLeave">
                <div v-if="cfg.ocrEngine === 'vision'" class="llm-box">
                  <div class="preset-bar">
                    <span>{{ t.settings.visionPresets }}</span>
                    <button class="mini-action" @click="applyVisionPreset('zhipu')">智谱 GLM-4V-Flash</button>
                    <button class="mini-action" @click="applyVisionPreset('siliconflow')">SiliconFlow Qwen-VL</button>
                    <button class="mini-action" @click="applyVisionPreset('openai')">OpenAI 4o-mini</button>
                    <button class="mini-action" @click="applyVisionPreset('ollama')">Ollama</button>
                    <button class="mini-action" style="margin-left: auto" @click="copyLLMConfigToVision">
                      {{ t.settings.visionReuseBtn }}
                    </button>
                  </div>

                  <div class="grid-2">
                    <label class="s-field">
                      <span>{{ t.settings.visionBaseUrl }}</span>
                      <input v-model="cfg.visionBaseUrl" class="s-input" placeholder="https://open.bigmodel.cn/api/paas/v4" />
                    </label>
                    <label class="s-field">
                      <span>{{ t.settings.visionModel }}</span>
                      <input v-model="cfg.visionModel" class="s-input" placeholder="glm-4v-flash / gpt-4o-mini" />
                    </label>
                  </div>

                  <label class="s-field" style="margin-top: 10px">
                    <span>{{ t.settings.visionApiKey }}</span>
                    <input v-model="cfg.visionApiKey" type="password" class="s-input" placeholder="sk-..." />
                  </label>

                  <div class="toggle-row" style="margin-top: 10px" @click="cfg.visionDirectTranslate = !cfg.visionDirectTranslate">
                    <span>{{ t.settings.visionDirectToggle }}</span>
                    <ToggleSwitch v-model="cfg.visionDirectTranslate" @click.stop />
                  </div>

                  <div class="test-bar">
                    <button class="action-btn" :disabled="testingVision" @click="testVision">
                      {{ testingVision ? t.settings.testingBtn : t.settings.visionTestBtn }}
                    </button>
                    <span v-if="testVisionOutput" class="test-msg">{{ testVisionOutput }}</span>
                  </div>
                </div>
              </Transition>
            </section>

            <section class="s-card">
              <h3>{{ t.settings.engineTitle }}</h3>
              <div v-if="cfg.ocrEngine === 'vision'" class="pipeline-hint">
                <AppIcon name="sparkles" :size="13" />
                <span>
                  {{ cfg.visionDirectTranslate ? t.settings.visionLinkDirect : t.settings.visionLinkTwoStage }}
                </span>
              </div>
              <div class="engine-grid-5" :style="{ marginBottom: cfg.engine === 'llm' ? '14px' : '0' }">
                <div
                  class="engine-card ripple-card"
                  :class="{ active: cfg.engine === 'bing' }"
                  @click="cfg.engine = 'bing'"
                >
                  <div class="ec-title">
                    <AppIcon name="sparkles" :size="15" />
                    <span>{{ t.settings.engBingTitle }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.engBingDesc }}</div>
                </div>
                <div
                  class="engine-card ripple-card"
                  :class="{ active: cfg.engine === 'youdao' }"
                  @click="cfg.engine = 'youdao'"
                >
                  <div class="ec-title">
                    <AppIcon name="languages" :size="15" />
                    <span>{{ t.settings.engYoudaoTitle }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.engYoudaoDesc }}</div>
                </div>
                <div
                  class="engine-card ripple-card"
                  :class="{ active: cfg.engine === 'google' }"
                  @click="cfg.engine = 'google'"
                >
                  <div class="ec-title">
                    <AppIcon name="sparkles" :size="15" />
                    <span>{{ t.settings.engGoogleTitle }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.engGoogleDesc }}</div>
                </div>
                <div
                  class="engine-card ripple-card"
                  :class="{ active: cfg.engine === 'mymemory' }"
                  @click="cfg.engine = 'mymemory'"
                >
                  <div class="ec-title">
                    <AppIcon name="monitor" :size="15" />
                    <span>{{ t.settings.engMyMemoryTitle }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.engMyMemoryDesc }}</div>
                </div>
                <div
                  class="engine-card ripple-card span-2"
                  :class="{ active: cfg.engine === 'llm' }"
                  @click="cfg.engine = 'llm'"
                >
                  <div class="ec-title">
                    <AppIcon name="bot" :size="15" />
                    <span>{{ t.settings.engLLMTitle }}</span>
                  </div>
                  <div class="ec-desc">{{ t.settings.engLLMDesc }}</div>
                </div>
              </div>

              <!-- On-demand Text LLM config drawer (only shown when Custom LLM is selected) -->
              <Transition :css="false" @enter="onDrawerEnter" @leave="onDrawerLeave">
                <div v-if="cfg.engine === 'llm'" class="llm-box">
                  <div class="preset-bar">
                    <span>{{ t.settings.presets }}</span>
                    <button class="mini-action" @click="applyLLMPreset('openai')">OpenAI</button>
                    <button class="mini-action" @click="applyLLMPreset('deepseek')">DeepSeek</button>
                    <button class="mini-action" @click="applyLLMPreset('siliconflow')">SiliconFlow</button>
                    <button class="mini-action" @click="applyLLMPreset('ollama')">Ollama</button>
                  </div>

                  <div class="grid-2">
                    <label class="s-field">
                      <span>{{ t.settings.baseUrl }}</span>
                      <input v-model="cfg.llmBaseUrl" class="s-input" placeholder="https://api.openai.com/v1" />
                    </label>
                    <label class="s-field">
                      <span>{{ t.settings.model }}</span>
                      <input v-model="cfg.llmModel" class="s-input" placeholder="gpt-4o-mini / deepseek-chat" />
                    </label>
                  </div>

                  <label class="s-field" style="margin-top: 10px">
                    <span>{{ t.settings.apiKey }}</span>
                    <input v-model="cfg.llmApiKey" type="password" class="s-input" placeholder="sk-..." />
                  </label>

                  <label class="s-field" style="margin-top: 10px">
                    <span>{{ t.settings.systemPrompt }}</span>
                    <textarea v-model="cfg.llmSystemPrompt" class="s-input" rows="2" />
                  </label>

                  <div class="test-bar">
                    <button class="action-btn" :disabled="testingLLM" @click="testLLM">
                      {{ testingLLM ? t.settings.testingBtn : t.settings.testBtn }}
                    </button>
                    <span v-if="testLLMOutput" class="test-msg">{{ testLLMOutput }}</span>
                  </div>
                </div>
              </Transition>
            </section>

            <section class="s-card">
              <h3>{{ t.settings.generalTitle }}</h3>
              <div class="grid-2">
                <label class="s-field">
                  <span>{{ t.settings.defaultSource }}</span>
                  <select v-model="cfg.sourceLang" class="s-input">
                    <option v-for="l in SOURCE_LANGS" :key="l.code" :value="l.code">
                      {{ optionLabel(l, locale) }}
                    </option>
                  </select>
                </label>
                <label class="s-field">
                  <span>{{ t.settings.defaultTarget }}</span>
                  <select v-model="cfg.targetLang" class="s-input">
                    <option v-for="l in TARGET_LANGS" :key="l.code" :value="l.code">
                      {{ optionLabel(l, locale) }}
                    </option>
                  </select>
                </label>
              </div>
              <div class="s-field" style="margin-top: 10px">
                <span>{{ t.settings.saveDir }}</span>
                <div class="dir-picker-row">
                  <input v-model="cfg.saveDir" class="s-input dir-picker-input" />
                  <button type="button" class="action-btn" @click="pickSaveDir">
                    <span>{{ t.settings.browseDir }}</span>
                  </button>
                  <button type="button" class="action-btn ghost" @click="openSaveDir">
                    <span>{{ t.settings.openDir }}</span>
                  </button>
                </div>
              </div>
              <div class="check-list">
                <div class="toggle-row" @click="toggleAutoStart(!cfg.autoStart)">
                  <span>{{ t.settings.autoStart }}</span>
                  <ToggleSwitch :model-value="cfg.autoStart" @update:model-value="toggleAutoStart" @click.stop />
                </div>
                <div class="toggle-row" @click="cfg.mergeParagraphs = !cfg.mergeParagraphs">
                  <span>{{ t.settings.mergeParagraphs }}</span>
                  <ToggleSwitch v-model="cfg.mergeParagraphs" @click.stop />
                </div>
                <div class="toggle-row" @click="cfg.autoCopyResult = !cfg.autoCopyResult">
                  <span>{{ t.settings.autoCopy }}</span>
                  <ToggleSwitch v-model="cfg.autoCopyResult" @click.stop />
                </div>
              </div>
              <div class="cfg-path">{{ t.settings.configPath }}{{ configPath }}</div>
            </section>

            <section class="s-card" data-tour="settings-tour-card">
              <div class="s-row-between">
                <div>
                  <h3>{{ t.settings.tourTitle }}</h3>
                  <p class="s-desc" style="margin-bottom: 0">{{ t.settings.tourDesc }}</p>
                </div>
                <button class="action-btn" @click="startTour">
                  <AppIcon name="compass" :size="15" />
                  <span>{{ t.settings.tourBtn }}</span>
                </button>
              </div>
            </section>
          </div>
        </div>
      </template>
    </div>

    <!-- Busy Loading Overlay -->
    <div v-if="busy" class="busy-mask">
      <div class="busy-card">
        <div class="spinner" />
        <span>{{ busyLabel }}</span>
      </div>
    </div>

    <!-- Toast -->
    <div v-if="toast" class="toast" :class="toast.level">
      {{ toast.message }}
    </div>

    <!-- GSAP Sunrise / Sunset Theme Transition -->
    <ThemeSkyTransition ref="skyTransitionRef" />

    <!-- First-Run & Replayable Spotlight Onboarding Tour -->
    <OnboardingTour
      :open="tourOpen"
      :steps="tourSteps"
      :current-nav="activeNav"
      @navigate="onTourNavigate"
      @finish="completeTour(true)"
      @skip="completeTour(false)"
    />
  </div>
</template>

<style scoped>
/* Refined Monochrome-Obsidian Light Theme (Apple / Notion / Linear inspired) */
.app-frame {
  --bg-app: #f7f7f8;
  --bg-rail: #fbfbfc;
  --bg-card: #ffffff;
  --bg-subtle: #f2f2f4;
  --bg-hover: #e9e9ed;
  --border: rgba(24, 24, 27, 0.08);
  --border-strong: rgba(24, 24, 27, 0.16);
  --divider: rgba(24, 24, 27, 0.06);
  --text-main: #18181b;
  --text-sub: #52525b;
  --text-muted: #9ca3af;

  /* Timeless Obsidian Primary Buttons — calm, crisp, zero cheap blue glare */
  --primary-bg: linear-gradient(180deg, #2b2b30 0%, #18181b 100%);
  --primary-bg-hover: linear-gradient(180deg, #3a3a40 0%, #242429 100%);
  --primary-border: rgba(24, 24, 27, 0.85);
  --primary-fg: #ffffff;
  --primary-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.14),
    0 1px 2px rgba(0, 0, 0, 0.18), 0 4px 12px rgba(0, 0, 0, 0.08);

  /* Subtle teal-slate accent for status chips & focus rings */
  --accent: #0f766e;
  --accent-soft: rgba(15, 118, 110, 0.09);
  --accent-ring: rgba(24, 24, 27, 0.12);
  --accent-text: #0f766e;

  --nav-pill-bg: #ffffff;
  --nav-pill-border: rgba(24, 24, 27, 0.08);
  --nav-pill-shadow: 0 2px 8px rgba(0, 0, 0, 0.06), 0 1px 2px rgba(0, 0, 0, 0.04);

  --shadow-card: 0 1px 2px rgba(0, 0, 0, 0.03), 0 6px 20px rgba(0, 0, 0, 0.028);
  --shadow-btn: 0 1px 2px rgba(0, 0, 0, 0.04);

  display: flex;
  width: 100vw;
  height: 100vh;
  background: var(--bg-app);
  color: var(--text-main);
}

/* Refined Obsidian Dark Theme (Vercel / Raycast inspired) */
.app-frame.dark {
  --bg-app: #0c0d10;
  --bg-rail: #111217;
  --bg-card: #16171d;
  --bg-subtle: rgba(255, 255, 255, 0.055);
  --bg-hover: rgba(255, 255, 255, 0.095);
  --border: rgba(255, 255, 255, 0.085);
  --border-strong: rgba(255, 255, 255, 0.17);
  --divider: rgba(255, 255, 255, 0.065);
  --text-main: #f4f4f5;
  --text-sub: #a1a1aa;
  --text-muted: #71717a;

  /* Crisp pearl-white primary button in dark mode */
  --primary-bg: linear-gradient(180deg, #ffffff 0%, #e4e4e7 100%);
  --primary-bg-hover: linear-gradient(180deg, #ffffff 0%, #f4f4f5 100%);
  --primary-border: rgba(255, 255, 255, 0.7);
  --primary-fg: #18181b;
  --primary-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.9),
    0 2px 8px rgba(0, 0, 0, 0.4);

  --accent: #2dd4bf;
  --accent-soft: rgba(45, 212, 191, 0.12);
  --accent-ring: rgba(255, 255, 255, 0.16);
  --accent-text: #5eead4;

  --nav-pill-bg: rgba(255, 255, 255, 0.09);
  --nav-pill-border: rgba(255, 255, 255, 0.12);
  --nav-pill-shadow: 0 4px 14px rgba(0, 0, 0, 0.3);

  --shadow-card: 0 1px 3px rgba(0, 0, 0, 0.32), 0 10px 28px rgba(0, 0, 0, 0.24);
  --shadow-btn: 0 1px 2px rgba(0, 0, 0, 0.24);
}

/* Left Rail */
.nav-rail {
  width: 72px;
  flex-shrink: 0;
  background: var(--bg-rail);
  border-right: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 16px 8px 14px;
  gap: 18px;
}

.rail-brand {
  margin-bottom: 2px;
}

.logo-img {
  width: 38px;
  height: 38px;
  border-radius: 10px;
  display: block;
  filter: drop-shadow(0 3px 8px rgba(0, 0, 0, 0.16));
}

.rail-menu {
  position: relative;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
}

/* GSAP floating elastic indicator pill */
.nav-indicator {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  border-radius: 11px;
  background: var(--nav-pill-bg);
  border: 1px solid var(--nav-pill-border);
  box-shadow: var(--nav-pill-shadow);
  pointer-events: none;
  opacity: 0;
  z-index: 0;
  transform-origin: center center;
}

.nav-bar-accent {
  position: absolute;
  left: -1px;
  top: 24%;
  bottom: 24%;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: var(--text-main);
}

.rail-item {
  position: relative;
  z-index: 1;
  width: 100%;
  padding: 10px 4px;
  border-radius: 11px;
  border: none;
  background: transparent;
  color: var(--text-sub);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  transition: color 0.16s ease;
}

.rail-item:hover {
  color: var(--text-main);
}

.rail-item.active {
  color: var(--text-main);
  font-weight: 600;
}

.rail-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.rail-label {
  font-size: 11px;
}

.rail-badge {
  position: absolute;
  top: 5px;
  right: 5px;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--text-main);
  color: var(--bg-card);
  font-size: 10px;
  font-weight: 600;
  display: flex;
  align-items: center;
  justify-content: center;
}

.rail-bottom {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.rail-icon-btn {
  width: 36px;
  height: 36px;
  border-radius: 10px;
  border: 1px solid var(--border);
  background: var(--bg-card);
  color: var(--text-sub);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: var(--shadow-btn);
  transition: all 0.15s;
}

.rail-icon-btn.lang-toggle {
  font-size: 12px;
  font-weight: 600;
}

.rail-icon-btn:hover {
  background: var(--bg-hover);
  color: var(--text-main);
  border-color: var(--border-strong);
}

/* Main Column */
.main-col {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

/* Workspace Header */
.workspace-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 22px;
  background: var(--bg-card);
  border-bottom: 1px solid var(--border);
  flex-wrap: wrap;
}

.lang-bar {
  display: flex;
  align-items: center;
  gap: 8px;
}

.lang-select {
  height: 34px;
  padding: 0 11px;
  border-radius: 9px;
  border: 1px solid var(--border);
  background: var(--bg-app);
  color: var(--text-main);
  font-size: 13px;
  font-weight: 500;
  outline: none;
  cursor: pointer;
  transition: border-color 0.15s, box-shadow 0.15s;
}

.lang-select:focus {
  border-color: var(--border-strong);
  box-shadow: 0 0 0 3px var(--accent-ring);
}

.swap-btn {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  border: 1px solid var(--border);
  background: var(--bg-card);
  color: var(--text-sub);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: var(--shadow-btn);
  transition: all 0.15s;
}

.swap-btn:hover {
  background: var(--bg-subtle);
  color: var(--text-main);
  border-color: var(--border-strong);
}

.engine-switch {
  display: flex;
  background: var(--bg-subtle);
  padding: 3px;
  border-radius: 9px;
  margin-left: 6px;
  border: 1px solid var(--divider);
}

.eng-pill {
  height: 26px;
  padding: 0 11px;
  border-radius: 7px;
  border: none;
  background: transparent;
  color: var(--text-sub);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s;
}

.eng-pill.active {
  background: var(--bg-card);
  color: var(--text-main);
  font-weight: 600;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.08);
}

.quick-tools {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.action-btn {
  height: 34px;
  padding: 0 12px;
  border-radius: 9px;
  border: 1px solid var(--border);
  background: var(--bg-card);
  color: var(--text-main);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  box-shadow: var(--shadow-btn);
  transition: background 0.15s, border-color 0.15s, transform 0.12s, box-shadow 0.15s;
}

.action-btn:hover:not(:disabled) {
  background: var(--bg-subtle);
  border-color: var(--border-strong);
}

.action-btn:active:not(:disabled) {
  transform: scale(0.98);
}

.action-btn.primary {
  background: var(--primary-bg);
  border: 1px solid var(--primary-border);
  color: var(--primary-fg);
  box-shadow: var(--primary-shadow);
}

.action-btn.primary:hover:not(:disabled) {
  background: var(--primary-bg-hover);
  transform: translateY(-0.5px);
}

.action-btn.ghost {
  background: transparent;
  border-color: transparent;
  box-shadow: none;
  color: var(--text-sub);
}

.action-btn.ghost:hover {
  background: var(--bg-subtle);
  color: var(--text-main);
}

.action-btn.danger {
  color: #dc2626;
  border-color: rgba(220, 38, 38, 0.22);
}

.action-btn kbd {
  font-family: var(--font-mono);
  font-size: 10.5px;
  padding: 1px 5px;
  border-radius: 5px;
  background: rgba(24, 24, 27, 0.06);
  color: inherit;
}

.action-btn.primary kbd {
  background: rgba(255, 255, 255, 0.16);
}

.app-frame.dark .action-btn.primary kbd {
  background: rgba(24, 24, 27, 0.12);
}

/* Workspace Body */
.translate-body {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 16px 22px 12px;
  overflow: hidden;
}

/* Image Preview Card — NO CSS max-height/flex transition (GSAP Flip handles smooth GPU motion) */
.image-card {
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 14px;
  box-shadow: var(--shadow-card);
  display: flex;
  flex-direction: column;
  max-height: 46%;
  overflow: hidden;
  flex-shrink: 0;
  will-change: transform;
}

.image-card.expanded {
  flex: 1;
  max-height: 100%;
  min-height: 0;
}

.image-card.expanded .preview-img {
  max-height: 100%;
}

.image-card.collapsed {
  max-height: none;
}

.image-card-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 14px;
  border-bottom: 1px solid var(--divider);
  background: var(--bg-subtle);
}

.image-card.collapsed .image-card-bar {
  border-bottom: none;
}

.bar-left,
.bar-right {
  display: flex;
  align-items: center;
  gap: 7px;
}

.collapse-btn {
  border: none;
  background: transparent;
  color: var(--text-sub);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  padding: 4px 8px;
  border-radius: 7px;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.collapse-btn:hover {
  background: var(--bg-hover);
  color: var(--text-main);
}

.seg-tabs {
  display: flex;
  background: var(--bg-card);
  border: 1px solid var(--border);
  padding: 2px;
  border-radius: 8px;
}

.seg-tab {
  padding: 4px 11px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--text-sub);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s;
}

.seg-tab.active {
  background: var(--primary-bg);
  color: var(--primary-fg);
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.14);
}

.seg-tab:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.mini-action {
  height: 27px;
  padding: 0 9px;
  border-radius: 7px;
  border: 1px solid var(--border);
  background: var(--bg-card);
  color: var(--text-main);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  box-shadow: var(--shadow-btn);
  transition: all 0.14s;
}

.mini-action:hover {
  background: var(--bg-hover);
  border-color: var(--border-strong);
}

.mini-action.muted {
  border-color: transparent;
  background: transparent;
  box-shadow: none;
  color: var(--text-muted);
  padding: 0 6px;
}

.zoom-group {
  display: inline-flex;
  align-items: center;
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 7px;
  padding: 1px;
  box-shadow: var(--shadow-btn);
}

.zoom-btn {
  width: 24px;
  height: 24px;
  border: none;
  border-radius: 5px;
  background: transparent;
  color: var(--text-sub);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.zoom-btn:hover {
  background: var(--bg-subtle);
  color: var(--text-main);
}

.zoom-val {
  min-width: 42px;
  height: 24px;
  padding: 0 5px;
  border: none;
  border-radius: 5px;
  background: transparent;
  color: var(--text-main);
  font-family: var(--font-mono);
  font-size: 11px;
  font-weight: 500;
  cursor: pointer;
}

.zoom-val:hover {
  background: var(--bg-subtle);
}

.image-stage {
  position: relative;
  flex: 1;
  min-height: 140px;
  overflow: hidden;
  padding: 12px;
  display: flex;
  align-items: stretch;
  justify-content: center;
  background: var(--bg-app);
}

.split-view {
  width: 100%;
  height: 100%;
  min-height: 0;
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 12px;
}

.split-item {
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.viewport-box {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  width: 100%;
  height: 100%;
  overflow: hidden;
  border-radius: 10px;
  border: 1px solid var(--border);
  background: var(--bg-card);
  display: flex;
  align-items: center;
  justify-content: center;
  user-select: none;
  isolation: isolate;
  contain: layout paint style;
  transform: translateZ(0);
}

.viewport-box.pannable {
  cursor: grab;
}

.viewport-box.grabbing {
  cursor: grabbing;
}

.preview-img {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
  display: block;
  transform-origin: center center;
  backface-visibility: hidden;
  pointer-events: none;
}

.pan-hint-pill {
  position: absolute;
  bottom: 18px;
  right: 20px;
  padding: 4px 10px;
  border-radius: 999px;
  background: rgba(24, 24, 27, 0.72);
  color: #f4f4f5;
  font-size: 11px;
  backdrop-filter: blur(8px);
  pointer-events: none;
}

.split-tag {
  font-size: 11.5px;
  color: var(--text-sub);
}

.split-tag.accent {
  color: var(--accent-text);
  font-weight: 600;
}

/* Dual Translator Card */
.translator-card {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 16px;
  box-shadow: var(--shadow-card);
  overflow: hidden;
}

.translator-card.folded {
  flex: 0 0 auto;
}

.folded-text-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 16px;
  background: var(--bg-card);
  cursor: pointer;
  transition: background 0.14s;
}

.folded-text-bar:hover {
  background: var(--bg-subtle);
}

.folded-left,
.folded-right {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--text-sub);
}

.translator-grid {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 1fr 1fr;
}

.pane {
  display: flex;
  flex-direction: column;
  min-height: 0;
}

.source-pane {
  border-right: 1px solid var(--divider);
}

.pane-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 13px 20px 8px;
}

.pane-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-sub);
  display: inline-flex;
  align-items: center;
  gap: 7px;
}

.lang-chip,
.provider-chip {
  font-size: 11px;
  font-weight: 500;
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent-text);
}

.ocr-chip {
  font-size: 11px;
  font-weight: 500;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--bg-subtle);
  color: var(--text-sub);
  border: 1px solid var(--border);
}

.inline-loading {
  font-size: 12px;
  color: var(--accent-text);
}

.editor-area {
  flex: 1;
  width: 100%;
  resize: none;
  border: none;
  outline: none;
  background: transparent;
  color: var(--text-main);
  padding: 8px 20px;
  font-size: 15.5px;
  line-height: 1.78;
}

.editor-area::placeholder {
  color: var(--text-muted);
  font-size: 14px;
}

.output-area {
  flex: 1;
  overflow-y: auto;
  padding: 8px 20px;
  font-size: 16px;
  line-height: 1.8;
  color: var(--text-main);
  white-space: pre-wrap;
  word-break: break-word;
  user-select: text;
}

.output-area.empty {
  color: var(--text-muted);
  font-size: 14px;
}

.pane-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 20px 12px;
  border-top: 1px solid var(--divider);
}

.char-count {
  font-size: 12px;
  color: var(--text-muted);
}

.footer-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.text-btn {
  border: none;
  background: transparent;
  color: var(--text-sub);
  font-size: 12.5px;
  font-weight: 500;
  padding: 6px 10px;
  border-radius: 8px;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  transition: background 0.14s, color 0.14s;
}

.text-btn:hover {
  background: var(--bg-subtle);
  color: var(--text-main);
}

.translate-btn,
.copy-primary-btn {
  height: 33px;
  padding: 0 16px;
  border-radius: 9px;
  border: 1px solid var(--primary-border);
  background: var(--primary-bg);
  color: var(--primary-fg);
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  box-shadow: var(--primary-shadow);
  transition: background 0.15s, transform 0.12s, box-shadow 0.15s;
}

.translate-btn:hover:not(:disabled),
.copy-primary-btn:hover:not(:disabled) {
  background: var(--primary-bg-hover);
  transform: translateY(-0.5px);
}

.translate-btn:active:not(:disabled),
.copy-primary-btn:active:not(:disabled) {
  transform: scale(0.98);
}

.translate-btn:disabled,
.copy-primary-btn:disabled {
  opacity: 0.38;
  box-shadow: none;
  cursor: not-allowed;
}

/* Bottom Shortcut Strip */
.shortcut-strip {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12px;
  color: var(--text-sub);
}

.strip-item {
  border: 1px solid var(--border);
  background: var(--bg-card);
  color: var(--text-sub);
  border-radius: 999px;
  padding: 4px 11px;
  font-size: 11.5px;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  box-shadow: var(--shadow-btn);
  transition: all 0.14s;
}

.strip-item:hover {
  border-color: var(--border-strong);
  color: var(--text-main);
}

.strip-item kbd,
.strip-tip kbd {
  font-family: var(--font-mono);
  font-size: 11px;
  background: var(--bg-subtle);
  padding: 0 5px;
  border-radius: 4px;
  color: var(--text-main);
}

.strip-tip {
  margin-left: auto;
  font-size: 11.5px;
  color: var(--text-muted);
}

/* Subpages (History & Settings) */
.subpage-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 16px 24px;
  background: var(--bg-card);
  border-bottom: 1px solid var(--border);
}

.subpage-header h2 {
  margin: 0 0 3px;
  font-size: 17px;
  font-weight: 600;
  color: var(--text-main);
}

.subpage-header p {
  margin: 0;
  font-size: 12.5px;
  color: var(--text-muted);
}

.subpage-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.search-wrap {
  position: relative;
  display: flex;
  align-items: center;
}

.search-ico {
  position: absolute;
  left: 11px;
  color: var(--text-muted);
  pointer-events: none;
}

.search-input {
  height: 34px;
  width: 230px;
  padding: 0 12px 0 32px;
  border-radius: 9px;
  border: 1px solid var(--border);
  background: var(--bg-app);
  color: var(--text-main);
  font-size: 13px;
  outline: none;
  transition: border-color 0.15s, box-shadow 0.15s;
}

.search-input:focus {
  border-color: var(--border-strong);
  box-shadow: 0 0 0 3px var(--accent-ring);
}

.subpage-scroll {
  flex: 1;
  overflow-y: auto;
  padding: 20px 24px;
}

.empty-state {
  text-align: center;
  padding: 64px 20px;
  color: var(--text-muted);
}

.empty-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 56px;
  height: 56px;
  border-radius: 16px;
  background: var(--bg-subtle);
  color: var(--text-sub);
  margin-bottom: 12px;
}

.history-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 14px;
}

.history-card {
  display: flex;
  gap: 12px;
  padding: 13px;
  border-radius: 14px;
  background: var(--bg-card);
  border: 1px solid var(--border);
  box-shadow: var(--shadow-card);
  cursor: pointer;
  transition: border-color 0.16s, transform 0.16s, box-shadow 0.16s;
}

.history-card:hover {
  border-color: var(--border-strong);
  transform: translateY(-1.5px);
}

.hcard-thumb {
  width: 78px;
  height: 78px;
  border-radius: 9px;
  object-fit: cover;
  border: 1px solid var(--border);
  flex-shrink: 0;
  background: var(--bg-subtle);
}

.hcard-body {
  min-width: 0;
  flex: 1;
}

.hcard-meta {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 11px;
  color: var(--text-muted);
  margin-bottom: 6px;
}

.hcard-meta-right {
  display: flex;
  align-items: center;
  gap: 5px;
}

.hcard-del-btn {
  width: 24px;
  height: 24px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0.72;
  transition: background 0.14s, color 0.14s, opacity 0.14s;
}

.history-card:hover .hcard-del-btn {
  opacity: 1;
}

.hcard-del-btn:hover {
  background: rgba(239, 68, 68, 0.12);
  color: #dc2626;
}

.hcard-tr {
  margin: 0 0 4px;
  font-size: 13.5px;
  font-weight: 500;
  color: var(--text-main);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.hcard-src {
  margin: 0;
  font-size: 12px;
  color: var(--text-sub);
  display: -webkit-box;
  -webkit-line-clamp: 1;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

/* Settings */
.settings-wrap {
  max-width: 840px;
  margin: 0 auto;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.s-card {
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 14px;
  padding: 18px 22px;
  box-shadow: var(--shadow-card);
}

.s-row-between {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.s-card h3 {
  margin: 0 0 6px;
  font-size: 15px;
  font-weight: 600;
  color: var(--text-main);
}

.s-desc {
  margin: 0 0 14px;
  font-size: 12.5px;
  color: var(--text-sub);
}

.grid-4 {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 10px;
}

.grid-3 {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 10px;
}

.grid-2 {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 12px;
}

.s-field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  font-size: 12.5px;
  color: var(--text-sub);
}

.s-input {
  background: var(--bg-app);
  border: 1px solid var(--border);
  border-radius: 9px;
  padding: 8px 11px;
  color: var(--text-main);
  font-size: 13px;
  outline: none;
  transition: border-color 0.15s, box-shadow 0.15s;
}

.s-input:focus {
  border-color: var(--border-strong);
  box-shadow: 0 0 0 3px var(--accent-ring);
}

.dir-picker-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.dir-picker-input {
  flex: 1;
  min-width: 0;
  font-family: var(--font-mono);
  font-size: 12.5px;
}

.warn-banner {
  margin-top: 10px;
  padding: 9px 12px;
  border-radius: 9px;
  background: rgba(250, 204, 21, 0.14);
  border: 1px solid rgba(234, 179, 8, 0.35);
  color: #a16207;
  font-size: 12px;
}

.engine-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
  margin-bottom: 14px;
}

.engine-grid-5 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
  margin-bottom: 14px;
}

.engine-card.span-2 {
  grid-column: span 2;
}

.status-pill.ready {
  margin-left: auto;
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 10.5px;
  font-weight: 600;
  background: var(--accent-soft);
  color: var(--accent-text);
}

.rapid-status-row {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12.5px;
  color: var(--text-sub);
}

.rapid-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #f59e0b;
  flex-shrink: 0;
}

.rapid-dot.ready {
  background: #10b981;
  box-shadow: 0 0 0 3px rgba(16, 185, 129, 0.16);
}

.rapid-progress-wrap {
  margin-top: 10px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.rapid-progress-track {
  width: 100%;
  height: 6px;
  border-radius: 999px;
  background: var(--bg-subtle);
  overflow: hidden;
}

.rapid-progress-fill {
  height: 100%;
  border-radius: 999px;
  background: var(--text-main);
  transition: width 0.22s ease;
}

.rapid-progress-msg {
  font-size: 11.5px;
  color: var(--text-muted);
}

.toggle-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 12px;
  border-radius: 10px;
  background: var(--bg-app);
  border: 1px solid var(--border);
  font-size: 13px;
  color: var(--text-main);
  cursor: pointer;
  transition: border-color 0.14s, background 0.14s;
}

.toggle-row:hover {
  border-color: var(--border-strong);
}

.engine-card {
  padding: 13px 15px;
  border-radius: 12px;
  border: 1px solid var(--border);
  background: var(--bg-app);
  cursor: pointer;
  transition: border-color 0.16s, background 0.16s, box-shadow 0.16s;
}

.engine-card:hover {
  border-color: var(--border-strong);
}

.engine-card.active {
  border-color: var(--text-main);
  background: var(--bg-card);
  box-shadow: 0 0 0 1px var(--text-main), var(--shadow-card);
}

.ec-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-main);
  margin-bottom: 5px;
}

.ec-desc {
  font-size: 12px;
  color: var(--text-sub);
  line-height: 1.55;
}

.llm-box {
  border-top: 1px solid var(--divider);
  padding-top: 12px;
}

.pipeline-hint {
  display: flex;
  align-items: center;
  gap: 7px;
  margin: 2px 0 12px;
  padding: 8px 12px;
  border-radius: 9px;
  background: var(--accent-soft);
  color: var(--accent-text);
  font-size: 12px;
  font-weight: 500;
}

.preset-bar {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 10px;
  font-size: 12px;
  color: var(--text-sub);
}

.test-bar {
  margin-top: 12px;
  display: flex;
  align-items: center;
  gap: 10px;
}

.test-msg {
  font-size: 12.5px;
  color: var(--accent-text);
}

.check-list {
  margin-top: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.check-row {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  color: var(--text-main);
  cursor: pointer;
}

.cfg-path {
  margin-top: 12px;
  font-size: 11.5px;
  color: var(--text-muted);
  font-family: var(--font-mono);
}

/* Busy & Toast */
.busy-mask {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.24);
  backdrop-filter: blur(4px);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 50;
}

.busy-card {
  background: var(--bg-card);
  border: 1px solid var(--border);
  border-radius: 14px;
  padding: 16px 24px;
  display: flex;
  align-items: center;
  gap: 12px;
  font-size: 13.5px;
  box-shadow: 0 16px 36px rgba(0, 0, 0, 0.16);
}

.spinner {
  width: 18px;
  height: 18px;
  border-radius: 999px;
  border: 2.5px solid var(--border-strong);
  border-top-color: var(--text-main);
  animation: spin 0.7s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

.toast {
  position: fixed;
  bottom: 20px;
  right: 20px;
  padding: 10px 16px;
  border-radius: 11px;
  font-size: 13px;
  background: #18181b;
  color: #fafafa;
  box-shadow: 0 12px 28px rgba(0, 0, 0, 0.24);
  z-index: 60;
}

.toast.success {
  background: #15803d;
}

.toast.error {
  background: #b91c1c;
}
</style>
