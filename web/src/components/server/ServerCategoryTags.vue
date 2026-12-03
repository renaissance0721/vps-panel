<script setup lang="ts">
import { computed } from 'vue'
import { NTag } from 'naive-ui'
import type { ServerCategory } from '../../types/server'
const props = withDefaults(defineProps<{ ids?: number[]; categories?: ServerCategory[]; limit?: number }>(), { ids: () => [], categories: () => [], limit: 2 })
const names = computed(() => props.categories.filter(c => props.ids.includes(c.id)).map(c => c.name))
</script>
<template>
  <span v-if="names.length" class="category-tags" :title="names.join('、')">
    <n-tag v-for="name in names.slice(0, limit)" :key="name" size="small">{{ name }}</n-tag>
    <n-tag v-if="names.length > limit" size="small">+{{ names.length - limit }}</n-tag>
  </span>
</template>
<style scoped>.category-tags { display: inline-flex; flex-wrap: wrap; gap: 4px; min-width: 0; max-width: 100%; } .category-tags :deep(.n-tag) { max-width: 130px; overflow: hidden; }</style>
