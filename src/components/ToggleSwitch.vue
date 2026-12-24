<script setup lang="ts">
import gsap from "gsap";
import { nextTick, onMounted, ref, watch } from "vue";

const props = defineProps<{
  modelValue: boolean;
}>();

const emit = defineEmits<{
  (e: "update:modelValue", value: boolean): void;
}>();

const knobRef = ref<HTMLElement | null>(null);

function animateKnob(checked: boolean, immediate = false) {
  const knob = knobRef.value;
  if (!knob) return;

  const targetX = checked ? 18 : 0;
  gsap.killTweensOf(knob);
  if (immediate) {
    gsap.set(knob, { x: targetX, scaleX: 1, scaleY: 1 });
    return;
  }

  const tl = gsap.timeline();
  tl.to(
    knob,
    {
      x: targetX,
      duration: 0.36,
      ease: "back.out(2.1)",
    },
    0
  )
    .to(
      knob,
      {
        scaleX: 1.32,
        scaleY: 0.86,
        duration: 0.1,
        ease: "power2.out",
      },
      0
    )
    .to(
      knob,
      {
        scaleX: 1,
        scaleY: 1,
        duration: 0.28,
        ease: "elastic.out(1.15, 0.55)",
      },
      0.09
    );
}

function toggle() {
  emit("update:modelValue", !props.modelValue);
}

watch(
  () => props.modelValue,
  (val) => {
    animateKnob(val, false);
  }
);

onMounted(() => {
  nextTick(() => animateKnob(props.modelValue, true));
});
</script>

<template>
  <button
    type="button"
    role="switch"
    :aria-checked="modelValue"
    class="toggle-switch"
    :class="{ checked: modelValue }"
    @click="toggle"
  >
    <span ref="knobRef" class="toggle-knob" />
  </button>
</template>

<style scoped>
.toggle-switch {
  position: relative;
  width: 40px;
  height: 22px;
  padding: 2px;
  border-radius: 999px;
  border: 1px solid var(--border-strong, rgba(24, 24, 27, 0.15));
  background: var(--bg-subtle, #e4e4e7);
  cursor: pointer;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  transition: background 0.22s ease, border-color 0.22s ease;
}

.toggle-switch.checked {
  background: var(--primary-bg, #18181b);
  border-color: var(--primary-border, #18181b);
}

.toggle-knob {
  width: 16px;
  height: 16px;
  border-radius: 999px;
  background: #ffffff;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.22);
  display: block;
  transform-origin: center center;
  will-change: transform;
}

.app-frame.dark .toggle-switch.checked .toggle-knob {
  background: #18181b;
}
</style>
