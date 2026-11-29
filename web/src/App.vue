<script setup lang="ts">
import { useRoute } from 'vue-router'
import AppShell from './components/AppShell.vue'
const route = useRoute()
</script>

<template>
  <router-view v-slot="{ Component }">
    <AppShell v-if="route.meta.layout === 'shell'">
      <component :is="Component" />
    </AppShell>
    <component v-else :is="Component" />
  </router-view>
</template>
