<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import MainStudio from "./views/MainStudio.vue";
import OverlayView from "./views/OverlayView.vue";
import PinView from "./views/PinView.vue";

const hash = ref(window.location.hash || "#/main");

function syncHash() {
  hash.value = window.location.hash || "#/main";
}

onMounted(() => {
  window.addEventListener("hashchange", syncHash);
});

onUnmounted(() => {
  window.removeEventListener("hashchange", syncHash);
});

const routeName = computed(() => {
  const cleaned = hash.value.replace(/^#/, "");
  const [path] = cleaned.split("?");
  if (path === "/overlay") return "overlay";
  if (path === "/pin") return "pin";
  return "main";
});

const pinId = computed(() => {
  const qIndex = hash.value.indexOf("?");
  if (qIndex < 0) return "";
  const params = new URLSearchParams(hash.value.slice(qIndex + 1));
  return params.get("id") ?? "";
});
</script>

<template>
  <OverlayView v-if="routeName === 'overlay'" />
  <PinView v-else-if="routeName === 'pin'" :pin-id="pinId" />
  <MainStudio v-else />
</template>
