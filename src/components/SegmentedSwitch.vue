<script setup lang="ts">
import gsap from "gsap";
import { nextTick, onMounted, onUnmounted, ref, watch } from "vue";

export interface SegmentOption {
  value: string;
  label: string;
  disabled?: boolean;
  title?: string;
}

const props = withDefaults(
  defineProps<{
    modelValue: string;
    options: SegmentOption[];
    size?: "sm" | "md";
    variant?: "surface" | "solid";
  }>(),
  {
    size: "md",
    variant: "surface",
  }
);

const emit = defineEmits<{
  (e: "update:modelValue", value: string): void;
  (e: "change", value: string): void;
}>();

const trackRef = ref<HTMLElement | null>(null);
const thumbRef = ref<HTMLElement | null>(null);
const btnMap = new Map<string, HTMLElement>();
let ro: ResizeObserver | null = null;

function setBtnRef(val: string, el: unknown) {
  if (el instanceof HTMLElement) {
    btnMap.set(val, el);
  } else {
    btnMap.delete(val);
  }
}

function moveThumb(immediate = false) {
  const thumb = thumbRef.value;
  const activeBtn = btnMap.get(props.modelValue);
  if (!thumb || !activeBtn) return;

  const targetX = activeBtn.offsetLeft;
  const targetW = activeBtn.offsetWidth;
  if (targetW <= 0) return;

  gsap.killTweensOf(thumb);
  if (immediate) {
    gsap.set(thumb, {
      x: targetX,
      width: targetW,
      opacity: 1,
      scaleX: 1,
      scaleY: 1,
    });
    return;
  }

  const tl = gsap.timeline();
  tl.to(
    thumb,
    {
      x: targetX,
      width: targetW,
      opacity: 1,
      duration: 0.42,
      ease: "elastic.out(1, 0.72)",
    },
    0
  )
    .to(
      thumb,
      {
        scaleX: 1.09,
        scaleY: 0.92,
        duration: 0.11,
        ease: "power2.out",
      },
      0
    )
    .to(
      thumb,
      {
        scaleX: 1,
        scaleY: 1,
        duration: 0.3,
        ease: "elastic.out(1.1, 0.55)",
      },
      0.1
    );
}

function selectOption(opt: SegmentOption) {
  if (opt.disabled) return;
  if (opt.value !== props.modelValue) {
    emit("update:modelValue", opt.value);
    emit("change", opt.value);
  } else {
    moveThumb(false);
  }
}

watch(
  () => props.modelValue,
  () => {
    nextTick(() => moveThumb(false));
  }
);

watch(
  () => props.options,
  () => {
    nextTick(() => moveThumb(true));
  },
  { deep: true }
);

onMounted(() => {
  nextTick(() => moveThumb(true));
  if (typeof ResizeObserver !== "undefined" && trackRef.value) {
    ro = new ResizeObserver(() => moveThumb(true));
    ro.observe(trackRef.value);
  }
});

onUnmounted(() => {
  ro?.disconnect();
});
</script>

<template>
  <div
    ref="trackRef"
    class="seg-switch"
    :class="[`size-${size}`, `variant-${variant}`]"
    role="tablist"
  >
    <span ref="thumbRef" class="seg-thumb" aria-hidden="true" />
    <button
      v-for="opt in options"
      :key="opt.value"
      :ref="(el) => setBtnRef(opt.value, el)"
      type="button"
      class="seg-item"
      :class="{ active: modelValue === opt.value }"
      :disabled="opt.disabled"
      :title="opt.title || opt.label"
      @click="selectOption(opt)"
    >
      {{ opt.label }}
    </button>
  </div>
</template>

<style scoped>
.seg-switch {
  position: relative;
  display: inline-flex;
  align-items: center;
  padding: 2.5px;
  border-radius: 9px;
  background: var(--bg-subtle, rgba(15, 23, 42, 0.06));
  border: 1px solid var(--divider, rgba(15, 23, 42, 0.07));
  user-select: none;
}

.seg-switch.size-sm {
  padding: 2px;
  border-radius: 7px;
}

.seg-thumb {
  position: absolute;
  top: 2.5px;
  bottom: 2.5px;
  left: 0;
  border-radius: 6.5px;
  pointer-events: none;
  opacity: 0;
  z-index: 0;
  transform-origin: center center;
  will-change: transform, width;
}

.seg-switch.size-sm .seg-thumb {
  top: 2px;
  bottom: 2px;
  border-radius: 5.5px;
}

.seg-switch.variant-surface .seg-thumb {
  background: var(--bg-card, #ffffff);
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.1), 0 1px 1px rgba(0, 0, 0, 0.04);
}

.seg-switch.variant-solid .seg-thumb {
  background: var(--primary-bg, linear-gradient(180deg, #2b2b30 0%, #18181b 100%));
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.18);
}

.seg-item {
  position: relative;
  z-index: 1;
  border: none;
  background: transparent;
  color: var(--text-sub, #52525b);
  font-size: 12px;
  font-weight: 500;
  height: 26px;
  padding: 0 11px;
  border-radius: 6.5px;
  cursor: pointer;
  white-space: nowrap;
  transition: color 0.18s ease;
}

.seg-switch.size-sm .seg-item {
  height: 22px;
  padding: 0 9px;
  font-size: 11.5px;
  border-radius: 5.5px;
}

.seg-item:hover:not(:disabled):not(.active) {
  color: var(--text-main, #18181b);
}

.seg-switch.variant-surface .seg-item.active {
  color: var(--text-main, #18181b);
  font-weight: 600;
}

.seg-switch.variant-solid .seg-item.active {
  color: var(--primary-fg, #ffffff);
  font-weight: 600;
}

.seg-item:disabled {
  opacity: 0.36;
  cursor: not-allowed;
}
</style>
