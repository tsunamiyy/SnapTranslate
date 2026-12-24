<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import AppIcon from "../components/AppIcon.vue";
import SegmentedSwitch, { type SegmentOption } from "../components/SegmentedSwitch.vue";
import { useI18n } from "../i18n";
import { Service, type PinState } from "../mygo";
import { renderInPlaceDataURL } from "../utils/inplaceRenderer";
import { translateImageSmart } from "../utils/ocrPipeline";

const TOOLBAR_HEIGHT = 36;

const props = defineProps<{ pinId: string }>();
const { t, fmt } = useI18n();

const state = ref<PinState | null>(null);
const inPlaceUrl = ref("");
const viewMode = ref<"image" | "inplace" | "bilingual">("image");
const loading = ref(false);
const statusHint = ref("");
let hintTimer: number | null = null;
let imgAspectRatio = 1.4;

function flashHint(msg: string) {
  statusHint.value = msg;
  if (hintTimer) window.clearTimeout(hintTimer);
  hintTimer = window.setTimeout(() => {
    statusHint.value = "";
  }, 1500);
}

const activeImageUrl = computed(() => {
  if (viewMode.value === "inplace" && inPlaceUrl.value) {
    return inPlaceUrl.value;
  }
  return state.value?.imageDataUrl ?? "";
});

const pinViewOptions = computed<SegmentOption[]>(() => {
  const opts: SegmentOption[] = [
    { value: "image", label: t.value.pin.orig, title: `${t.value.pin.orig} (1)` },
  ];
  if (inPlaceUrl.value) {
    opts.push({ value: "inplace", label: t.value.pin.inPlace, title: `${t.value.pin.inPlace} (2)` });
  }
  if (state.value?.translatedText) {
    opts.push({ value: "bilingual", label: t.value.pin.bilingual, title: `${t.value.pin.bilingual} (3)` });
  }
  return opts;
});

async function refreshInPlace() {
  const s = state.value;
  if (!s || !s.imageDataUrl) return;
  if (s.blocks && s.blocks.length > 0) {
    inPlaceUrl.value = await renderInPlaceDataURL(s.imageDataUrl, s.blocks);
  } else {
    inPlaceUrl.value = "";
  }
}

async function loadPin() {
  if (!props.pinId) return;
  const s = await Service.getPinState(props.pinId);
  if (!s) return;
  state.value = s;
  if (s.width > 0 && s.height > 0) {
    imgAspectRatio = s.width / s.height;
  }
  if (s.viewMode === "inplace" || s.viewMode === "bilingual") {
    viewMode.value = s.viewMode;
  } else {
    viewMode.value = "image";
  }
  await refreshInPlace();
}

async function handleTranslate() {
  if (!props.pinId || !state.value?.imageDataUrl || loading.value) return;
  loading.value = true;
  flashHint(t.value.pin.hudTranslating);
  try {
    const rec = await translateImageSmart(state.value.imageDataUrl, {
      saveToHistory: true,
      focusMain: false,
    });
    if (rec) {
      const updated = await Service.updatePinTranslation(
        props.pinId,
        rec.blocks,
        rec.sourceText,
        rec.translatedText
      );
      if (updated) {
        state.value = updated;
        await refreshInPlace();
        if (updated.blocks.length > 0) {
          viewMode.value = "inplace";
          flashHint(t.value.pin.hudInPlaceReady);
        } else if (updated.translatedText) {
          viewMode.value = "bilingual";
          flashHint(t.value.pin.hudTextReady);
        } else {
          flashHint(t.value.pin.hudNoText);
        }
      }
    }
  } catch {
    flashHint(t.value.pin.hudFail);
  } finally {
    loading.value = false;
  }
}

async function copyImage() {
  if (!activeImageUrl.value) return;
  await Service.copyImageToClipboard(activeImageUrl.value);
  flashHint(t.value.pin.hudCopiedImg);
}

async function copyText() {
  const txt = state.value?.translatedText || state.value?.sourceText;
  if (!txt) {
    flashHint(t.value.pin.hudNoTrans);
    return;
  }
  await Service.copyTextToClipboard(txt);
  flashHint(t.value.pin.hudCopiedText);
}

async function saveImage() {
  if (!activeImageUrl.value) return;
  const p = await Service.saveImageDialog(activeImageUrl.value, "");
  if (p) flashHint(t.value.pin.hudSaved);
}

async function closeSelf() {
  if (props.pinId) {
    await Service.closePin(props.pinId);
  }
}

function onWheel(e: WheelEvent) {
  if (!props.pinId || !state.value) return;
  if (viewMode.value === "bilingual" && !e.ctrlKey) return;

  e.preventDefault();
  if (e.ctrlKey) {
    const delta = e.deltaY < 0 ? 0.08 : -0.08;
    const next = Math.max(0.3, Math.min(1, (state.value.opacity || 1) + delta));
    state.value.opacity = next;
    void Service.setPinOpacity(props.pinId, next);
    flashHint(fmt(t.value.pin.hudOpacity, { n: Math.round(next * 100) }));
    return;
  }

  const factor = e.deltaY < 0 ? 1.08 : 0.92;
  const nextW = Math.round(Math.max(300, Math.min(1560, window.innerWidth * factor)));
  const nextImgH = Math.round(Math.max(80, Math.min(1000, nextW / imgAspectRatio)));
  void Service.resizePin(props.pinId, nextW, nextImgH + TOOLBAR_HEIGHT);
  flashHint(`${nextW}×${nextImgH}`);
}

function onKeyDown(e: KeyboardEvent) {
  if (e.key === "Escape") {
    e.preventDefault();
    void closeSelf();
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "c") {
    e.preventDefault();
    if (viewMode.value === "bilingual") void copyText();
    else void copyImage();
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
    e.preventDefault();
    void saveImage();
    return;
  }
  if (e.key === "1") {
    viewMode.value = "image";
    return;
  }
  if (e.key === "2" && inPlaceUrl.value) {
    viewMode.value = "inplace";
    return;
  }
  if (e.key === "3" && state.value?.translatedText) {
    viewMode.value = "bilingual";
    return;
  }
  if (e.key.toLowerCase() === "t") {
    e.preventDefault();
    if (inPlaceUrl.value) {
      viewMode.value = viewMode.value === "inplace" ? "image" : "inplace";
    } else {
      void handleTranslate();
    }
  }
}

watch(
  () => props.pinId,
  () => {
    void loadPin();
  }
);

onMounted(() => {
  window.addEventListener("keydown", onKeyDown);
  void loadPin();
});

onUnmounted(() => {
  window.removeEventListener("keydown", onKeyDown);
});
</script>

<template>
  <div class="pin-shell" @wheel="onWheel">
    <!-- External Top Bar: permanently outside the image, never overlaps image content -->
    <header class="pin-topbar">
      <div class="bar-group">
        <span class="pin-dot" :title="t.pin.pinTooltip">
          <AppIcon name="pin" :size="13" />
        </span>
        <SegmentedSwitch
          :model-value="viewMode"
          :options="pinViewOptions"
          size="sm"
          variant="surface"
          @update:model-value="(v) => (viewMode = v as 'image' | 'inplace' | 'bilingual')"
        />

        <button
          v-if="!state?.translatedText"
          class="bar-btn primary"
          :disabled="loading"
          :title="`${t.pin.translate} (T)`"
          @click="handleTranslate"
        >
          {{ loading ? t.pin.translating : t.pin.translate }}
        </button>
      </div>

      <div class="drag-spacer">
        <span v-if="statusHint" class="status-pill">{{ statusHint }}</span>
      </div>

      <div class="bar-group">
        <button class="bar-btn" :title="`${t.pin.copyImg} (Ctrl+C)`" @click="copyImage">{{ t.pin.copyImg }}</button>
        <button
          v-if="state?.translatedText"
          class="bar-btn"
          :title="t.pin.copyText"
          @click="copyText"
        >{{ t.pin.copyText }}</button>
        <button class="bar-btn" :title="`${t.pin.save} (Ctrl+S)`" @click="saveImage">{{ t.pin.save }}</button>
        <button class="bar-btn close" :title="t.pin.close" @click="closeSelf">
          <AppIcon name="x" :size="13" />
        </button>
      </div>
    </header>

    <!-- Image Viewport -->
    <div v-if="viewMode !== 'bilingual'" class="pin-stage">
      <img
        v-if="activeImageUrl"
        :src="activeImageUrl"
        class="pin-img"
        draggable="false"
      />
    </div>

    <!-- Bilingual Text View -->
    <div v-else class="pin-bilingual">
      <div class="pin-text-scroll">
        <div class="bi-block">
          <div class="bi-label">{{ t.pin.labelTrans }}</div>
          <p class="bi-text main">{{ state?.translatedText }}</p>
        </div>
        <div class="bi-block source">
          <div class="bi-label">{{ t.pin.labelSource }}</div>
          <p class="bi-text sub">{{ state?.sourceText }}</p>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.pin-shell {
  display: flex;
  flex-direction: column;
  width: 100vw;
  height: 100vh;
  background: #ffffff;
  border: 1px solid rgba(15, 23, 42, 0.12);
  overflow: hidden;
  user-select: none;
}

.pin-topbar {
  height: 36px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 0 9px;
  background: linear-gradient(180deg, #fafbfe 0%, #f4f6fa 100%);
  border-bottom: 1px solid rgba(15, 23, 42, 0.075);
  --app-region: drag;
}

.bar-group {
  display: flex;
  align-items: center;
  gap: 4px;
  --app-region: no-drag;
}

.pin-dot {
  display: inline-flex;
  align-items: center;
  color: #52525b;
  margin-right: 2px;
  --app-region: drag;
}

.drag-spacer {
  flex: 1;
  min-width: 14px;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  --app-region: drag;
}

.status-pill {
  font-size: 11px;
  color: #0f766e;
  background: rgba(15, 118, 110, 0.1);
  padding: 2px 9px;
  border-radius: 999px;
  white-space: nowrap;
}

.seg-group {
  display: flex;
  background: rgba(15, 23, 42, 0.06);
  padding: 2px;
  border-radius: 7px;
}

.seg-btn {
  height: 22px;
  padding: 0 9px;
  border: none;
  border-radius: 5.5px;
  background: transparent;
  color: #52525b;
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: all 0.14s;
}

.seg-btn.active {
  background: #ffffff;
  color: #18181b;
  font-weight: 600;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.09);
}

.bar-btn {
  height: 24px;
  padding: 0 9px;
  border-radius: 7px;
  border: 1px solid rgba(15, 23, 42, 0.09);
  background: #ffffff;
  color: #27272a;
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  box-shadow: 0 1px 1.5px rgba(15, 23, 42, 0.04);
  transition: background 0.14s, border-color 0.14s, transform 0.1s;
}

.bar-btn:hover:not(:disabled) {
  background: #f4f6fa;
  border-color: rgba(15, 23, 42, 0.16);
}

.bar-btn.primary {
  background: linear-gradient(180deg, #2b2b30 0%, #18181b 100%);
  border-color: rgba(24, 24, 27, 0.85);
  color: #ffffff;
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.14),
    0 1px 3px rgba(0, 0, 0, 0.2);
}

.bar-btn.primary:hover:not(:disabled) {
  background: linear-gradient(180deg, #3a3a40 0%, #242429 100%);
}

.bar-btn.close {
  border-color: transparent;
  background: transparent;
  box-shadow: none;
  color: #71717a;
  padding: 0 6px;
}

.bar-btn.close:hover {
  background: rgba(239, 68, 68, 0.12);
  color: #dc2626;
}

.pin-stage {
  flex: 1;
  min-height: 0;
  width: 100%;
  background: #ffffff;
  --app-region: drag;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}

.pin-img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  display: block;
  pointer-events: none;
}

.pin-bilingual {
  flex: 1;
  min-height: 0;
  background: #f8f9fc;
  display: flex;
  flex-direction: column;
}

.pin-text-scroll {
  flex: 1;
  overflow-y: auto;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  user-select: text;
}

.bi-block {
  background: #ffffff;
  border: 1px solid rgba(15, 23, 42, 0.075);
  border-radius: 10px;
  padding: 10px 13px;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.04);
}

.bi-label {
  font-size: 11px;
  font-weight: 600;
  color: #0f766e;
  margin-bottom: 4px;
}

.bi-block.source .bi-label {
  color: #71717a;
}

.bi-text {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
  line-height: 1.7;
}

.bi-text.main {
  font-size: 14.5px;
  color: #18181b;
}

.bi-text.sub {
  font-size: 12.5px;
  color: #52525b;
}
</style>
