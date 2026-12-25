<script setup lang="ts">
import { computed, nextTick, onUnmounted, reactive, ref, watch } from "vue";
import gsap from "gsap";
import AppIcon, { type IconName } from "./AppIcon.vue";
import { useI18n } from "../i18n";

export type TourNav = "translate" | "history" | "settings";

export interface TourStep {
  id: string;
  title: string;
  description: string;
  icon?: IconName;
  target?: string;
  nav?: TourNav;
  placement?: "auto" | "top" | "bottom" | "left" | "right" | "center";
  padding?: number;
  radius?: number;
  shortcuts?: string[];
  welcomePills?: string[];
}

const props = defineProps<{
  open: boolean;
  steps: TourStep[];
  currentNav: TourNav;
}>();

const emit = defineEmits<{
  (e: "navigate", nav: TourNav): void;
  (e: "finish"): void;
  (e: "skip"): void;
}>();

const { t, fmt } = useI18n();

const stepIndex = ref(0);
const rendered = ref(false);
const backdropRef = ref<HTMLElement | null>(null);
const cardRef = ref<HTMLElement | null>(null);
const cardInnerRef = ref<HTMLElement | null>(null);

const spot = reactive({
  x: 0,
  y: 0,
  w: 0,
  h: 0,
  r: 14,
  opacity: 0,
});

const cardPos = reactive({
  x: 0,
  y: 0,
});

let measureRunId = 0;
let spotTween: gsap.core.Tween | null = null;
let cardTween: gsap.core.Tween | null = null;
let scrollTween: gsap.core.Tween | null = null;

const activeStep = computed<TourStep | null>(() => props.steps[stepIndex.value] ?? null);
const isFirst = computed(() => stepIndex.value <= 0);
const isLast = computed(() => stepIndex.value >= props.steps.length - 1);
const isWelcome = computed(() => !activeStep.value?.target);

function findScrollParent(el: HTMLElement): HTMLElement | null {
  let cur: HTMLElement | null = el.parentElement;
  while (cur) {
    const style = window.getComputedStyle(cur);
    if (
      (style.overflowY === "auto" || style.overflowY === "scroll") &&
      cur.scrollHeight > cur.clientHeight + 4
    ) {
      return cur;
    }
    cur = cur.parentElement;
  }
  return null;
}

function computeCardPosition(
  targetRect: { x: number; y: number; w: number; h: number } | null,
  placement: TourStep["placement"] = "auto"
): { x: number; y: number } {
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const margin = 16;
  const gap = 16;

  const cardEl = cardRef.value;
  const cardW = cardEl ? cardEl.offsetWidth || 384 : 384;
  const cardH = cardEl ? cardEl.offsetHeight || 250 : 250;

  if (!targetRect || placement === "center") {
    return {
      x: Math.round(Math.max(margin, (vw - cardW) / 2)),
      y: Math.round(Math.max(margin, (vh - cardH) / 2)),
    };
  }

  const spaceBottom = vh - (targetRect.y + targetRect.h) - margin;
  const spaceTop = targetRect.y - margin;
  const spaceRight = vw - (targetRect.x + targetRect.w) - margin;
  const spaceLeft = targetRect.x - margin;

  const candidates: Record<"bottom" | "top" | "right" | "left", { fits: boolean; space: number }> = {
    bottom: { fits: spaceBottom >= cardH + gap, space: spaceBottom },
    top: { fits: spaceTop >= cardH + gap, space: spaceTop },
    right: { fits: spaceRight >= cardW + gap, space: spaceRight },
    left: { fits: spaceLeft >= cardW + gap, space: spaceLeft },
  };

  const opposite: Record<"bottom" | "top" | "right" | "left", "bottom" | "top" | "right" | "left"> = {
    bottom: "top",
    top: "bottom",
    right: "left",
    left: "right",
  };

  let chosen: "bottom" | "top" | "right" | "left" | "inside" = "inside";

  if (placement && placement !== "auto") {
    const order: Array<"bottom" | "top" | "right" | "left"> = [
      placement,
      opposite[placement],
      ...(["bottom", "top", "right", "left"] as const).filter(
        (s) => s !== placement && s !== opposite[placement]
      ),
    ];
    const match = order.find((s) => candidates[s].fits);
    chosen = match ?? "inside";
  } else {
    const order: Array<"bottom" | "top" | "right" | "left"> = ["bottom", "top", "right", "left"];
    const match = order.find((s) => candidates[s].fits);
    chosen = match ?? "inside";
  }

  let x = 0;
  let y = 0;

  if (chosen === "bottom") {
    x = targetRect.x + targetRect.w / 2 - cardW / 2;
    y = targetRect.y + targetRect.h + gap;
  } else if (chosen === "top") {
    x = targetRect.x + targetRect.w / 2 - cardW / 2;
    y = targetRect.y - cardH - gap;
  } else if (chosen === "right") {
    x = targetRect.x + targetRect.w + gap;
    y = targetRect.y + targetRect.h / 2 - cardH / 2;
  } else if (chosen === "left") {
    x = targetRect.x - cardW - gap;
    y = targetRect.y + targetRect.h / 2 - cardH / 2;
  } else {
    // Target spans most of the viewport (e.g. main studio editor): float cleanly centered over it
    x = targetRect.x + targetRect.w / 2 - cardW / 2;
    y = targetRect.y + targetRect.h / 2 - cardH / 2;
  }

  x = Math.max(margin, Math.min(vw - cardW - margin, x));
  y = Math.max(margin, Math.min(vh - cardH - margin, y));

  return { x: Math.round(x), y: Math.round(y) };
}

function getSpotlightRect(el: HTMLElement, padding: number, radius: number) {
  const r = el.getBoundingClientRect();
  const x = Math.max(4, r.left - padding);
  const y = Math.max(4, r.top - padding);
  const w = Math.min(window.innerWidth - x - 4, r.width + padding * 2);
  const h = Math.min(window.innerHeight - y - 4, r.height + padding * 2);
  return { x, y, w, h, r: radius };
}

function animateStepContent() {
  if (!cardInnerRef.value) return;
  gsap.fromTo(
    cardInnerRef.value,
    { opacity: 0, y: 8 },
    { opacity: 1, y: 0, duration: 0.26, ease: "power2.out", clearProps: "transform,opacity" }
  );
}

async function syncCurrentStep(immediate = false) {
  const runId = ++measureRunId;
  const step = activeStep.value;
  if (!step || !props.open) return;

  // Switch tab if needed and allow MainStudio transition to mount DOM
  if (step.nav && step.nav !== props.currentNav) {
    emit("navigate", step.nav);
    await nextTick();
    await new Promise((r) => window.setTimeout(r, 170));
    if (runId !== measureRunId || !props.open) return;
  }

  await nextTick();
  if (runId !== measureRunId || !props.open) return;

  const vw = window.innerWidth;
  const vh = window.innerHeight;

  if (!step.target) {
    // Centered welcome card: collapse spotlight cleanly
    spotTween?.kill();
    if (immediate) {
      spot.x = vw / 2;
      spot.y = vh / 2;
      spot.w = 0;
      spot.h = 0;
      spot.r = 20;
      spot.opacity = 0;
    } else {
      spotTween = gsap.to(spot, {
        x: vw / 2,
        y: vh / 2,
        w: 0,
        h: 0,
        r: 20,
        opacity: 0,
        duration: 0.36,
        ease: "power3.inOut",
      });
    }

    const pos = computeCardPosition(null, "center");
    cardTween?.kill();
    if (immediate) {
      cardPos.x = pos.x;
      cardPos.y = pos.y;
    } else {
      cardTween = gsap.to(cardPos, {
        x: pos.x,
        y: pos.y,
        duration: 0.4,
        ease: "power3.out",
      });
    }
    if (!immediate) animateStepContent();
    return;
  }

  const targetEl = document.querySelector(step.target) as HTMLElement | null;
  if (!targetEl) {
    // Fallback to centered card if element is unavailable
    const pos = computeCardPosition(null, "center");
    cardPos.x = pos.x;
    cardPos.y = pos.y;
    spot.opacity = 0;
    return;
  }

  // Smoothly scroll container if target is outside visible area
  const scroller = findScrollParent(targetEl);
  if (scroller) {
    const scRect = scroller.getBoundingClientRect();
    const elRect = targetEl.getBoundingClientRect();
    const outOfView = elRect.top < scRect.top + 24 || elRect.bottom > scRect.bottom - 24;
    if (outOfView) {
      const desiredScrollTop =
        scroller.scrollTop + (elRect.top - scRect.top) - (scRect.height - elRect.height) / 2;
      scrollTween?.kill();
      await new Promise<void>((resolve) => {
        scrollTween = gsap.to(scroller, {
          scrollTop: Math.max(0, desiredScrollTop),
          duration: 0.36,
          ease: "power2.out",
          onComplete: resolve,
        });
      });
      if (runId !== measureRunId || !props.open) return;
    }
  }

  const padding = step.padding ?? 8;
  const radius = step.radius ?? 14;
  const nextRect = getSpotlightRect(targetEl, padding, radius);

  // If transitioning out of welcome modal (w === 0), seed origin from target center for a clean bloom
  if (!immediate && spot.opacity < 0.05) {
    spot.x = nextRect.x + nextRect.w / 2;
    spot.y = nextRect.y + nextRect.h / 2;
    spot.w = 0;
    spot.h = 0;
    spot.r = radius;
  }

  spotTween?.kill();
  if (immediate) {
    spot.x = nextRect.x;
    spot.y = nextRect.y;
    spot.w = nextRect.w;
    spot.h = nextRect.h;
    spot.r = nextRect.r;
    spot.opacity = 1;
  } else {
    spotTween = gsap.to(spot, {
      x: nextRect.x,
      y: nextRect.y,
      w: nextRect.w,
      h: nextRect.h,
      r: nextRect.r,
      opacity: 1,
      duration: 0.44,
      ease: "power3.inOut",
    });
  }

  const pos = computeCardPosition(nextRect, step.placement ?? "auto");
  cardTween?.kill();
  if (immediate) {
    cardPos.x = pos.x;
    cardPos.y = pos.y;
  } else {
    cardTween = gsap.to(cardPos, {
      x: pos.x,
      y: pos.y,
      duration: 0.44,
      ease: "power3.out",
    });
  }

  if (!immediate) animateStepContent();
}

function goPrev() {
  if (stepIndex.value > 0) {
    stepIndex.value -= 1;
  }
}

function goNext() {
  if (isLast.value) {
    emit("finish");
  } else {
    stepIndex.value += 1;
  }
}

function jumpTo(idx: number) {
  if (idx >= 0 && idx < props.steps.length && idx !== stepIndex.value) {
    stepIndex.value = idx;
  }
}

function handleSkip() {
  emit("skip");
}

function onKeyDown(e: KeyboardEvent) {
  if (!props.open) return;
  if (e.key === "Escape") {
    e.preventDefault();
    handleSkip();
  } else if (e.key === "ArrowRight" || e.key === "Enter") {
    e.preventDefault();
    goNext();
  } else if (e.key === "ArrowLeft") {
    e.preventDefault();
    goPrev();
  }
}

function onResize() {
  if (props.open) {
    void syncCurrentStep(true);
  }
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      stepIndex.value = 0;
      rendered.value = true;
      window.addEventListener("keydown", onKeyDown, true);
      window.addEventListener("resize", onResize);

      await nextTick();
      await syncCurrentStep(true);

      if (backdropRef.value) {
        gsap.fromTo(
          backdropRef.value,
          { opacity: 0 },
          { opacity: 1, duration: 0.28, ease: "power2.out" }
        );
      }
      if (cardRef.value) {
        gsap.fromTo(
          cardRef.value,
          { opacity: 0, scale: 0.94 },
          { opacity: 1, scale: 1, duration: 0.34, ease: "back.out(1.4)", clearProps: "transform" }
        );
      }
    } else {
      window.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("resize", onResize);
      spotTween?.kill();
      cardTween?.kill();
      scrollTween?.kill();

      if (backdropRef.value) {
        gsap.to(backdropRef.value, {
          opacity: 0,
          duration: 0.22,
          ease: "power2.in",
          onComplete: () => {
            if (!props.open) rendered.value = false;
          },
        });
      } else {
        rendered.value = false;
      }
    }
  }
);

watch(stepIndex, () => {
  if (props.open) {
    void syncCurrentStep(false);
  }
});

onUnmounted(() => {
  window.removeEventListener("keydown", onKeyDown, true);
  window.removeEventListener("resize", onResize);
  spotTween?.kill();
  cardTween?.kill();
  scrollTween?.kill();
});
</script>

<template>
  <div v-if="rendered && activeStep" ref="backdropRef" class="tour-root" role="dialog" aria-modal="true">
    <!-- Fullscreen SVG Dim Scrim with Animated Rounded Spotlight Cutout -->
    <svg class="tour-mask-svg" aria-hidden="true">
      <defs>
        <mask id="snap-tour-spotlight-mask">
          <rect x="0" y="0" width="100%" height="100%" fill="white" />
          <rect
            :x="spot.x"
            :y="spot.y"
            :width="Math.max(0, spot.w)"
            :height="Math.max(0, spot.h)"
            :rx="spot.r"
            :ry="spot.r"
            fill="black"
            :fill-opacity="spot.opacity"
          />
        </mask>
      </defs>
      <rect
        x="0"
        y="0"
        width="100%"
        height="100%"
        class="tour-scrim-rect"
        mask="url(#snap-tour-spotlight-mask)"
      />
    </svg>

    <!-- Crisp Luminous Ring Hugging the Highlighted Area -->
    <div
      v-show="spot.opacity > 0.02 && spot.w > 2"
      class="tour-spotlight-ring"
      :style="{
        left: `${spot.x}px`,
        top: `${spot.y}px`,
        width: `${Math.max(0, spot.w)}px`,
        height: `${Math.max(0, spot.h)}px`,
        borderRadius: `${spot.r}px`,
        opacity: spot.opacity,
      }"
    />

    <!-- Floating Popover Guide Card -->
    <div
      ref="cardRef"
      class="tour-card"
      :class="{ welcome: isWelcome }"
      :style="{
        left: `${cardPos.x}px`,
        top: `${cardPos.y}px`,
      }"
    >
      <div class="tour-card-top">
        <div class="tour-badge-row">
          <span class="tour-badge">
            <AppIcon :name="activeStep.icon ?? 'compass'" :size="13" />
            <span>{{ t.tour.badge }}</span>
          </span>
          <span class="tour-step-count">
            {{ fmt(t.tour.stepCount, { cur: stepIndex + 1, total: steps.length }) }}
          </span>
        </div>

        <button class="tour-close-btn" :title="t.tour.skip" @click="handleSkip">
          <AppIcon name="x" :size="14" />
        </button>
      </div>

      <div ref="cardInnerRef" class="tour-card-body">
        <div v-if="isWelcome" class="welcome-hero">
          <img src="/app-icon.png" alt="SnapTranslate" class="welcome-logo" draggable="false" />
          <div v-if="activeStep.welcomePills?.length" class="welcome-pills">
            <span v-for="pill in activeStep.welcomePills" :key="pill" class="welcome-pill">
              <AppIcon name="check" :size="11" :stroke-width="2.4" />
              <span>{{ pill }}</span>
            </span>
          </div>
        </div>

        <h3 class="tour-title">{{ activeStep.title }}</h3>
        <p class="tour-desc">{{ activeStep.description }}</p>

        <div v-if="activeStep.shortcuts?.length" class="tour-shortcuts">
          <kbd v-for="hk in activeStep.shortcuts" :key="hk" class="tour-kbd">{{ hk }}</kbd>
        </div>
      </div>

      <div class="tour-card-footer">
        <div class="tour-dots" role="tablist">
          <button
            v-for="(s, idx) in steps"
            :key="s.id"
            class="tour-dot"
            :class="{ active: idx === stepIndex, visited: idx < stepIndex }"
            :title="`${idx + 1}. ${s.title}`"
            @click="jumpTo(idx)"
          />
        </div>

        <div class="tour-actions">
          <button v-if="!isFirst" class="tour-btn ghost" @click="goPrev">
            <AppIcon name="arrow-left" :size="13" />
            <span>{{ t.tour.prev }}</span>
          </button>
          <button v-else class="tour-btn ghost" @click="handleSkip">
            <span>{{ t.tour.skip }}</span>
          </button>

          <button class="tour-btn primary" @click="goNext">
            <span>{{ isLast ? t.tour.finish : t.tour.next }}</span>
            <AppIcon :name="isLast ? 'check' : 'arrow-right'" :size="13" />
          </button>
        </div>
      </div>

      <div class="tour-kbd-footer">
        <AppIcon name="keyboard" :size="12" />
        <span>{{ t.tour.kbdHint }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.tour-root {
  position: fixed;
  inset: 0;
  z-index: 1200;
  pointer-events: auto;
  user-select: none;
}

.tour-mask-svg {
  position: fixed;
  inset: 0;
  width: 100vw;
  height: 100vh;
  pointer-events: auto;
}

.tour-scrim-rect {
  fill: rgba(12, 13, 18, 0.56);
}

:global(.app-frame.dark) .tour-scrim-rect {
  fill: rgba(4, 5, 8, 0.72);
}

.tour-spotlight-ring {
  position: fixed;
  pointer-events: none;
  border: 2px solid var(--accent, #0f766e);
  box-shadow: 0 0 0 4px var(--accent-soft, rgba(15, 118, 110, 0.16)),
    0 12px 32px rgba(0, 0, 0, 0.24);
  animation: tourRingPulse 2.4s ease-in-out infinite;
}

@keyframes tourRingPulse {
  0%,
  100% {
    box-shadow: 0 0 0 3px var(--accent-soft, rgba(15, 118, 110, 0.18)),
      0 10px 28px rgba(0, 0, 0, 0.2);
  }
  50% {
    box-shadow: 0 0 0 7px var(--accent-soft, rgba(15, 118, 110, 0.08)),
      0 14px 36px rgba(0, 0, 0, 0.26);
  }
}

.tour-card {
  position: fixed;
  width: 384px;
  max-width: calc(100vw - 32px);
  background: var(--bg-card, #ffffff);
  color: var(--text-main, #18181b);
  border: 1px solid var(--border-strong, rgba(24, 24, 27, 0.16));
  border-radius: 16px;
  padding: 16px 18px 13px;
  box-shadow: 0 22px 60px rgba(0, 0, 0, 0.28), 0 4px 16px rgba(0, 0, 0, 0.12);
  z-index: 1205;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.tour-card.welcome {
  width: 440px;
  padding: 20px 22px 15px;
}

.tour-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.tour-badge-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.tour-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  background: var(--accent-soft, rgba(15, 118, 110, 0.1));
  color: var(--accent-text, #0f766e);
}

.tour-step-count {
  font-size: 11.5px;
  font-weight: 500;
  color: var(--text-muted, #9ca3af);
}

.tour-close-btn {
  width: 26px;
  height: 26px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--text-muted, #9ca3af);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.tour-close-btn:hover {
  background: var(--bg-subtle, #f2f2f4);
  color: var(--text-main, #18181b);
}

.tour-card-body {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.welcome-hero {
  display: flex;
  align-items: center;
  gap: 14px;
  margin-bottom: 4px;
}

.welcome-logo {
  width: 52px;
  height: 52px;
  border-radius: 14px;
  flex-shrink: 0;
  filter: drop-shadow(0 6px 14px rgba(0, 0, 0, 0.18));
}

.welcome-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.welcome-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: var(--bg-subtle, #f2f2f4);
  border: 1px solid var(--border, rgba(24, 24, 27, 0.08));
  color: var(--text-sub, #52525b);
}

.tour-title {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  letter-spacing: -0.01em;
  color: var(--text-main, #18181b);
}

.tour-desc {
  margin: 0;
  font-size: 13px;
  line-height: 1.65;
  color: var(--text-sub, #52525b);
}

.tour-shortcuts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 2px;
}

.tour-kbd {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 6px;
  font-size: 11.5px;
  font-weight: 600;
  font-family: ui-monospace, SFMono-Regular, Consolas, monospace;
  background: var(--bg-subtle, #f2f2f4);
  border: 1px solid var(--border-strong, rgba(24, 24, 27, 0.14));
  color: var(--text-main, #18181b);
}

.tour-card-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding-top: 4px;
}

.tour-dots {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tour-dot {
  width: 7px;
  height: 7px;
  padding: 0;
  border-radius: 999px;
  border: none;
  background: var(--border-strong, rgba(24, 24, 27, 0.18));
  cursor: pointer;
  transition: width 0.22s ease, background 0.2s ease, transform 0.15s ease;
}

.tour-dot:hover {
  transform: scale(1.2);
}

.tour-dot.visited {
  background: var(--accent, #0f766e);
  opacity: 0.45;
}

.tour-dot.active {
  width: 20px;
  background: var(--text-main, #18181b);
}

.tour-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.tour-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 32px;
  padding: 0 12px;
  border-radius: 9px;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.15s ease, border-color 0.15s ease, transform 0.12s ease;
}

.tour-btn.ghost {
  background: var(--bg-subtle, #f2f2f4);
  border: 1px solid var(--border, rgba(24, 24, 27, 0.08));
  color: var(--text-sub, #52525b);
}

.tour-btn.ghost:hover {
  background: var(--bg-hover, #e9e9ed);
  color: var(--text-main, #18181b);
}

.tour-btn.primary {
  background: var(--primary-bg);
  border: 1px solid var(--primary-border);
  color: var(--primary-fg);
  box-shadow: var(--primary-shadow);
}

.tour-btn.primary:hover {
  background: var(--primary-bg-hover);
}

.tour-kbd-footer {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding-top: 8px;
  border-top: 1px solid var(--divider, rgba(24, 24, 27, 0.06));
  font-size: 11px;
  color: var(--text-muted, #9ca3af);
}
</style>
