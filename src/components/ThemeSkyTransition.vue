<script setup lang="ts">
import gsap from "gsap";
import { nextTick, ref } from "vue";

const active = ref(false);
const mode = ref<"sunrise" | "sunset">("sunrise");

const backdropRef = ref<HTMLElement | null>(null);
const horizonGlowRef = ref<HTMLElement | null>(null);
const sunRef = ref<HTMLElement | null>(null);
const sunRaysRef = ref<SVGElement | null>(null);
const moonRef = ref<HTMLElement | null>(null);
const starsRef = ref<HTMLElement | null>(null);

let runningTl: gsap.core.Timeline | null = null;

/**
 * Plays a silky ~0.78s Sunrise (to light) or Sunset (to dark) sky transition with
 * zero abrupt end-frame snap (no backdrop-filter, gentle inertial drift into opacity 0).
 */
async function play(toDark: boolean, onSwitch: () => void) {
  if (runningTl) {
    runningTl.kill();
    runningTl = null;
  }

  mode.value = toDark ? "sunset" : "sunrise";
  active.value = true;
  await nextTick();

  const backdrop = backdropRef.value;
  const horizon = horizonGlowRef.value;
  const sun = sunRef.value;
  const rays = sunRaysRef.value;
  const moon = moonRef.value;
  const stars = starsRef.value;

  if (!backdrop || !horizon || !sun || !moon || !stars) {
    onSwitch();
    active.value = false;
    return;
  }

  let switched = false;
  const triggerSwitch = () => {
    if (!switched) {
      switched = true;
      onSwitch();
    }
  };

  const tl = gsap.timeline({
    onComplete: () => {
      triggerSwitch();
      active.value = false;
      runningTl = null;
    },
  });
  runningTl = tl;

  if (!toDark) {
    // 🌅 SUNRISE: silky dawn gradient swells, golden sun glides up smoothly, then dissolves with upward drift
    gsap.set(backdrop, { opacity: 0 });
    gsap.set(horizon, { opacity: 0, scaleY: 0.65 });
    gsap.set(sun, { x: -64, y: 118, scale: 0.72, opacity: 0 });
    gsap.set(moon, { opacity: 0 });
    gsap.set(stars, { opacity: 0 });

    tl.to(backdrop, { opacity: 1, duration: 0.28, ease: "sine.out" }, 0)
      .to(horizon, { opacity: 0.92, scaleY: 1.12, duration: 0.34, ease: "sine.out" }, 0.02)
      .to(
        sun,
        {
          x: 16,
          y: -26,
          scale: 1.08,
          opacity: 1,
          duration: 0.38,
          ease: "power2.out",
        },
        0.03
      )
      .fromTo(
        rays,
        { rotation: -30, transformOrigin: "50% 50%" },
        { rotation: 38, duration: 0.78, ease: "none" },
        0.02
      )
      .call(triggerSwitch, [], 0.28)
      // Long, silky dissolution tail with gentle upward drift so the exit never feels abrupt
      .to(
        sun,
        {
          x: 42,
          y: -58,
          scale: 1.18,
          opacity: 0,
          duration: 0.42,
          ease: "sine.inOut",
        },
        0.36
      )
      .to(
        [backdrop, horizon],
        {
          opacity: 0,
          duration: 0.46,
          ease: "sine.inOut",
        },
        0.32
      );
  } else {
    // 🌇 SUNSET: warm dusk rolls in, sun sinks smoothly below horizon, moon & stars rise then melt into night
    gsap.set(backdrop, { opacity: 0 });
    gsap.set(horizon, { opacity: 0, scaleY: 0.7 });
    gsap.set(sun, { x: -16, y: -32, scale: 1.04, opacity: 0.92 });
    gsap.set(moon, { x: 56, y: 34, scale: 0.72, rotation: -18, opacity: 0 });
    gsap.set(stars, { opacity: 0, y: 12 });

    tl.to(backdrop, { opacity: 1, duration: 0.28, ease: "sine.out" }, 0)
      .to(horizon, { opacity: 0.88, scaleY: 1.08, duration: 0.28, ease: "sine.out" }, 0.02)
      .to(
        sun,
        {
          x: -66,
          y: 124,
          scale: 0.74,
          opacity: 0,
          duration: 0.36,
          ease: "sine.in",
        },
        0.02
      )
      .call(triggerSwitch, [], 0.28)
      .to(
        moon,
        {
          x: 16,
          y: -22,
          scale: 1.04,
          rotation: 0,
          opacity: 1,
          duration: 0.32,
          ease: "power2.out",
        },
        0.2
      )
      .to(
        stars,
        {
          opacity: 0.92,
          y: 0,
          duration: 0.28,
          ease: "sine.out",
        },
        0.22
      )
      // Silky fade-out with gentle floating drift
      .to(
        moon,
        {
          y: -40,
          scale: 1.1,
          opacity: 0,
          duration: 0.4,
          ease: "sine.inOut",
        },
        0.42
      )
      .to(
        [backdrop, horizon, stars],
        {
          opacity: 0,
          duration: 0.44,
          ease: "sine.inOut",
        },
        0.38
      );
  }
}

defineExpose({ play });
</script>

<template>
  <div v-if="active" class="sky-overlay" :class="mode" aria-hidden="true">
    <div ref="backdropRef" class="sky-backdrop" />
    <div ref="horizonGlowRef" class="horizon-glow" />

    <!-- Stars Layer (for Sunset) -->
    <div ref="starsRef" class="stars-layer">
      <svg class="star s1" viewBox="0 0 24 24" fill="currentColor">
        <path d="M12 2l2.2 6.8L21 11l-6.8 2.2L12 20l-2.2-6.8L3 11l6.8-2.2z" />
      </svg>
      <svg class="star s2" viewBox="0 0 24 24" fill="currentColor">
        <path d="M12 2l2.2 6.8L21 11l-6.8 2.2L12 20l-2.2-6.8L3 11l6.8-2.2z" />
      </svg>
      <svg class="star s3" viewBox="0 0 24 24" fill="currentColor">
        <path d="M12 2l2.2 6.8L21 11l-6.8 2.2L12 20l-2.2-6.8L3 11l6.8-2.2z" />
      </svg>
      <svg class="star s4" viewBox="0 0 24 24" fill="currentColor">
        <path d="M12 2l2.2 6.8L21 11l-6.8 2.2L12 20l-2.2-6.8L3 11l6.8-2.2z" />
      </svg>
      <svg class="star s5" viewBox="0 0 24 24" fill="currentColor">
        <path d="M12 2l2.2 6.8L21 11l-6.8 2.2L12 20l-2.2-6.8L3 11l6.8-2.2z" />
      </svg>
    </div>

    <!-- Celestial Sun -->
    <div ref="sunRef" class="celestial-body sun-body">
      <svg width="112" height="112" viewBox="0 0 112 112" fill="none">
        <defs>
          <radialGradient id="sunCore" cx="50%" cy="50%" r="50%">
            <stop offset="0%" stop-color="#fffbeb" />
            <stop offset="52%" stop-color="#fcd34d" />
            <stop offset="100%" stop-color="#f97316" />
          </radialGradient>
        </defs>
        <g ref="sunRaysRef" stroke="#fde68a" stroke-width="3.2" stroke-linecap="round" opacity="0.88">
          <line x1="56" y1="8" x2="56" y2="20" />
          <line x1="56" y1="92" x2="56" y2="104" />
          <line x1="8" y1="56" x2="20" y2="56" />
          <line x1="92" y1="56" x2="104" y2="56" />
          <line x1="22" y1="22" x2="31" y2="31" />
          <line x1="81" y1="81" x2="90" y2="90" />
          <line x1="90" y1="22" x2="81" y2="31" />
          <line x1="31" y1="81" x2="22" y2="90" />
        </g>
        <circle cx="56" cy="56" r="27" fill="url(#sunCore)" />
      </svg>
    </div>

    <!-- Celestial Crescent Moon -->
    <div ref="moonRef" class="celestial-body moon-body">
      <svg width="96" height="96" viewBox="0 0 96 96" fill="none">
        <defs>
          <linearGradient id="moonGrad" x1="20%" y1="15%" x2="85%" y2="85%">
            <stop offset="0%" stop-color="#f8fafc" />
            <stop offset="100%" stop-color="#cbd5e1" />
          </linearGradient>
        </defs>
        <path
          d="M56 18c-16.6 0-30 13.4-30 30s13.4 30 30 30c9.6 0 18.2-4.5 23.7-11.6-3.1 1-6.5 1.6-10 1.6-17.1 0-31-13.9-31-31 0-7.4 2.6-14.2 7-19.6C59.8 17.8 57.9 18 56 18z"
          fill="url(#moonGrad)"
        />
      </svg>
    </div>
  </div>
</template>

<style scoped>
.sky-overlay {
  position: fixed;
  inset: 0;
  pointer-events: none;
  z-index: 90;
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
}

.sky-backdrop {
  position: absolute;
  inset: 0;
  will-change: opacity;
}

/* No backdrop-filter so fading out to opacity 0 has zero end-frame snap */
.sky-overlay.sunrise .sky-backdrop {
  background: linear-gradient(
    180deg,
    rgba(125, 211, 252, 0.3) 0%,
    rgba(253, 186, 116, 0.36) 56%,
    rgba(251, 146, 60, 0.42) 100%
  );
}

.sky-overlay.sunset .sky-backdrop {
  background: linear-gradient(
    180deg,
    rgba(15, 23, 42, 0.56) 0%,
    rgba(67, 56, 202, 0.38) 50%,
    rgba(234, 88, 12, 0.4) 100%
  );
}

.horizon-glow {
  position: absolute;
  left: -12%;
  right: -12%;
  bottom: -20%;
  height: 50%;
  border-radius: 50%;
  transform-origin: bottom center;
  will-change: transform, opacity;
}

.sky-overlay.sunrise .horizon-glow {
  background: radial-gradient(
    ellipse at 50% 75%,
    rgba(254, 240, 138, 0.68) 0%,
    rgba(251, 146, 60, 0.32) 48%,
    rgba(251, 146, 60, 0) 76%
  );
}

.sky-overlay.sunset .horizon-glow {
  background: radial-gradient(
    ellipse at 50% 78%,
    rgba(249, 115, 22, 0.56) 0%,
    rgba(168, 85, 247, 0.28) 48%,
    rgba(15, 23, 42, 0) 76%
  );
}

.celestial-body {
  position: absolute;
  will-change: transform, opacity;
}

.sun-body {
  filter: drop-shadow(0 0 26px rgba(251, 191, 36, 0.7));
}

.moon-body {
  filter: drop-shadow(0 0 22px rgba(226, 232, 240, 0.52));
}

.stars-layer {
  position: absolute;
  inset: 0;
  color: #f8fafc;
  will-change: transform, opacity;
}

.star {
  position: absolute;
  opacity: 0.85;
  filter: drop-shadow(0 0 6px rgba(248, 250, 252, 0.8));
}

.s1 { width: 14px; top: 20%; left: 32%; }
.s2 { width: 10px; top: 16%; left: 56%; }
.s3 { width: 16px; top: 28%; left: 66%; }
.s4 { width: 11px; top: 34%; left: 26%; }
.s5 { width: 12px; top: 22%; left: 74%; }
</style>
